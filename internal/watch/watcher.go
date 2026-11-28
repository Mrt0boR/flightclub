package watch

// The polling engine behind watch mode. It keeps one tracker.State per
// flight, feeds each poll through the shared state machine, and persists the
// result so a restart loses nothing. The command-line side lives in watch.go.

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"time"

	"flighttrack/internal/notify"
	"flighttrack/internal/opensky"
	"flighttrack/internal/tracker"
)

// target is one flight to watch, with an optional destination that enables
// the probable-landing inference.
type target struct {
	id   opensky.FlightID
	dest string // IATA, may be empty
}

type watcher struct {
	client    *opensky.Client
	targets   []target
	states    map[string]*tracker.State
	notifiers *notify.Set
	cfg       tracker.Config
	stateFile string
}

// ------------------------------------------------------------------ storage

func (w *watcher) load() {
	if w.stateFile == "" {
		return
	}
	buf, err := os.ReadFile(w.stateFile)
	if err != nil {
		return // first run
	}
	var saved map[string]*tracker.State
	if err := json.Unmarshal(buf, &saved); err != nil {
		log.Printf("warning: ignoring unreadable state file %s: %v", w.stateFile, err)
		return
	}
	for key, st := range saved {
		cur, ok := w.states[key]
		if !ok || st == nil {
			continue
		}
		// The destination comes from the command line, which may have changed.
		st.DestIATA, st.DestLat, st.DestLon = cur.DestIATA, cur.DestLat, cur.DestLon
		if st.Phase == "" {
			st.Phase = tracker.Unknown
		}
		w.states[key] = st
	}
}

func (w *watcher) save() {
	if w.stateFile == "" {
		return
	}
	buf, err := json.MarshalIndent(w.states, "", "  ")
	if err != nil {
		return
	}
	tmpPath := w.stateFile + ".tmp"
	if err := os.WriteFile(tmpPath, buf, 0o600); err != nil {
		log.Printf("warning: cannot write state file: %v", err)
		return
	}
	if err := os.Rename(tmpPath, w.stateFile); err != nil {
		log.Printf("warning: cannot replace state file: %v", err)
	}
}

// ------------------------------------------------------------------ polling

func (w *watcher) fire(event notify.Event) {
	for _, err := range w.notifiers.Notify(event) {
		log.Printf("notify: %v", err)
	}
}

func (w *watcher) poll(ctx context.Context) error {
	snapshot, err := w.client.Fetch(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, t := range w.targets {
		obs, _ := snapshot.Lookup(t.id)
		for _, e := range tracker.Step(w.states[t.id.String()], w.cfg, obs, now) {
			w.fire(e)
		}
	}
	w.save()
	return nil
}
