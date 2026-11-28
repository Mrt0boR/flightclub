package watch

// The `flighttrack watch` subcommand: argument handling and the polling loop.
// The state machine it drives lives in watcher.go.

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"flighttrack/internal/airports"
	"flighttrack/internal/notify"
	"flighttrack/internal/opensky"
	"flighttrack/internal/tracker"
)

// Run returns a process exit code rather than calling os.Exit, so main
// stays in charge of shutdown.
func Run(args []string) int {
	log.SetFlags(log.Ltime)

	flags := flag.NewFlagSet("watch", flag.ContinueOnError)
	flags.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: flighttrack watch -flights KL1234,BA117 [options]")
		fmt.Fprintln(os.Stderr, "\nFollows flights in the background and reports takeoffs and landings.")
		fmt.Fprintln(os.Stderr, "\nOptions:")
		flags.PrintDefaults()
	}
	var (
		flightList   = flags.String("flights", "", "comma-separated flight numbers, e.g. KL1234,BA117:LHR (required); :DEST enables probable-landing alerts")
		pollEvery    = flags.Duration("interval", 90*time.Second, "how often to poll OpenSky")
		notifierList = flags.String("notify", "console", "comma-separated: console, desktop, webhook, discord")
		webhookURL   = flags.String("webhook-url", os.Getenv("FLIGHTTRACK_WEBHOOK"), "https URL to POST events to")
		discordURL   = flags.String("discord-url", os.Getenv("FLIGHTTRACK_DISCORD"), "Discord channel webhook URL")
		confirmPolls = flags.Int("confirm", 2, "consecutive polls a state change must hold before it is reported")
		lostAfter    = flags.Duration("lost-after", 25*time.Minute, "report a loss of contact after this long with no data")
		stateFile    = flags.String("state-file", "flighttrack-watch-state.json", "where to persist flight phases across restarts")
		pollOnce     = flags.Bool("once", false, "poll once and exit")
	)
	if err := flags.Parse(args); err != nil {
		return 2
	}

	if strings.TrimSpace(*flightList) == "" {
		fmt.Fprintln(os.Stderr, "error: -flights is required, e.g. flighttrack watch -flights KL1234,BA117")
		flags.Usage()
		return 2
	}

	targets, err := parseTargets(*flightList)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}

	notifiers, err := buildNotifiers(*notifierList, *webhookURL, *discordURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}

	client := opensky.New(os.Getenv("OPENSKY_CLIENT_ID"), os.Getenv("OPENSKY_CLIENT_SECRET"))
	if !client.Authenticated() {
		log.Print("no OPENSKY_CLIENT_ID/OPENSKY_CLIENT_SECRET set: anonymous access allows about 100 polls a day")
		if *pollEvery < 15*time.Minute && !*pollOnce {
			log.Printf("warning: -interval %s exhausts the anonymous quota in roughly %s; register a free API client or use -interval 15m",
				*pollEvery, (100 * *pollEvery).Round(time.Minute))
		}
	}
	cfg := tracker.DefaultConfig()
	cfg.Confirm = max(*confirmPolls, 1)
	cfg.LostAfter = *lostAfter

	w := &watcher{
		client:    client,
		targets:   targets,
		states:    map[string]*tracker.State{},
		notifiers: notifiers,
		cfg:       cfg,
		stateFile: *stateFile,
	}
	names := make([]string, 0, len(targets))
	for _, t := range targets {
		var lat, lon float64
		if a, ok := airports.Lookup(t.dest); ok {
			lat, lon = a.Lat, a.Lon
		}
		w.states[t.id.String()] = tracker.New(t.id.String(), t.dest, lat, lon)
		name := t.id.String()
		if t.dest != "" {
			name += " -> " + t.dest
		}
		names = append(names, name)
	}
	w.load()

	log.Printf("watching %s every %s via %s",
		strings.Join(names, ", "), *pollEvery, strings.Join(notifiers.Names(), "+"))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	w.runOnce(ctx)
	if *pollOnce {
		return 0
	}

	ticker := time.NewTicker(*pollEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Print("shutting down")
			w.save()
			return 0
		case <-ticker.C:
			w.runOnce(ctx)
		}
	}
}

// runOnce polls once and reports where each tracked flight stands.
func (w *watcher) runOnce(ctx context.Context) {
	pollCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	if err := w.poll(pollCtx); err != nil {
		if ctx.Err() == nil {
			log.Printf("poll failed: %v", err)
		}
		return
	}
	for _, t := range w.targets {
		state := w.states[t.id.String()]
		if state == nil || state.LastSeen.IsZero() {
			log.Printf("%s: not currently visible", t.id)
			continue
		}
		log.Printf("%s: %s (callsign %s, last seen %s)", t.id, state.Phase, state.Callsign,
			state.LastSeen.Local().Format("15:04:05"))
	}
}

// parseTargets turns the -flights list into normalized, de-duplicated
// targets. Each entry is a flight number with an optional ":DEST" airport.
func parseTargets(flightList string) ([]target, error) {
	var targets []target
	seen := map[string]bool{}
	for _, entered := range strings.Split(flightList, ",") {
		entered = strings.TrimSpace(entered)
		if entered == "" {
			continue
		}
		flight, dest, _ := strings.Cut(entered, ":")
		id, err := opensky.ParseFlight(flight)
		if err != nil {
			return nil, err
		}
		dest = strings.ToUpper(strings.TrimSpace(dest))
		if dest != "" {
			if _, ok := airports.Lookup(dest); !ok {
				return nil, fmt.Errorf("unknown airport code %q for %s", dest, flight)
			}
		}
		if !seen[id.String()] {
			seen[id.String()] = true
			targets = append(targets, target{id: id, dest: dest})
		}
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("no valid flight numbers given")
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].id.String() < targets[j].id.String() })
	return targets, nil
}

// buildNotifiers turns the -notify list into a set of delivery targets.
func buildNotifiers(notifierList, webhookURL, discordURL string) (*notify.Set, error) {
	notifiers := notify.NewSet()
	for _, name := range strings.Split(notifierList, ",") {
		switch strings.TrimSpace(strings.ToLower(name)) {
		case "":
		case "console", "stdout":
			notifiers.Add(notify.Console{})
		case "desktop", "toast":
			toast := notify.Toast{}
			if !toast.Available() {
				return nil, fmt.Errorf("desktop notifications are Windows-only")
			}
			notifiers.Add(toast)
		case "webhook":
			hook, err := notify.NewWebhook(webhookURL)
			if err != nil {
				return nil, err
			}
			notifiers.Add(hook)
		case "discord":
			d, err := notify.NewDiscord(discordURL)
			if err != nil {
				return nil, err
			}
			notifiers.Add(d)
		default:
			return nil, fmt.Errorf("unknown notifier %q", strings.TrimSpace(name))
		}
	}
	if len(notifiers.Names()) == 0 {
		return nil, fmt.Errorf("no notifiers enabled")
	}
	return notifiers, nil
}
