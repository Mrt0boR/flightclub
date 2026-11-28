// Package flightcore is the API the iOS app sees, built with
//
//	gomobile bind -target ios,iossimulator -o build/Flightcore.xcframework ./mobile/flightcore
//
// It is a thin adapter over internal/session and friends and holds no flight
// logic of its own. Every exported signature uses only types gomobile can
// carry across to Swift: string, bool, int, int64, float64, []byte, pointers
// to structs declared here, and error (which Swift sees as `throws`). Lists
// are wrapper types with Len and Get, since slices of structs do not cross.
//
// All calls block on the network where noted. Swift must call them off the
// main actor, and can abort one in flight with Core.Cancel.
package flightcore

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"flighttrack/internal/history"
	"flighttrack/internal/notify"
	"flighttrack/internal/opensky"
	"flighttrack/internal/session"
)

// requestTimeout bounds one network call. iOS gives a background refresh
// about 30 seconds, so a filtered refresh must finish well inside that.
const requestTimeout = 25 * time.Second

// Core owns the OpenSky client and the saved history. Create one per app.
type Core struct {
	client   *opensky.Client
	histPath string

	mu     sync.Mutex
	cancel context.CancelFunc
	hist   *history.File
}

// NewCore opens the core. dataDir is where history is kept (the app's
// Application Support directory, or an App Group container if a widget needs
// it). Empty credentials mean anonymous OpenSky access.
func NewCore(dataDir, clientID, clientSecret string) (*Core, error) {
	if dataDir == "" {
		return nil, errors.New("dataDir is required")
	}
	path := filepath.Join(dataDir, "history.json")
	hist, err := history.Load(path)
	if err != nil {
		// An unreadable file is not fatal: start empty, as the terminal app does.
		hist = &history.File{}
	}
	return &Core{client: opensky.New(clientID, clientSecret), histPath: path, hist: hist}, nil
}

// SetCredentials replaces the OpenSky API client credentials.
func (c *Core) SetCredentials(clientID, clientSecret string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.client = opensky.New(clientID, clientSecret)
}

// Authenticated reports whether API credentials are in use.
func (c *Core) Authenticated() bool { return c.clientRef().Authenticated() }

// CreditsUsed is roughly what this process has spent today.
func (c *Core) CreditsUsed() int { return c.clientRef().CreditsUsed() }

// DailyCredits is the quota for the current credentials.
func (c *Core) DailyCredits() int { return c.clientRef().DailyCredits() }

// CreditsRemaining is what OpenSky last said is left, or -1 if unknown.
func (c *Core) CreditsRemaining() int {
	if n, ok := c.clientRef().Remaining(); ok {
		return n
	}
	return -1
}

// Cancel aborts the network call in flight, if any. Wire it to a background
// task's expiration handler.
func (c *Core) Cancel() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		c.cancel()
	}
}

func (c *Core) clientRef() *opensky.Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.client
}

func (c *Core) begin() (context.Context, func()) {
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	c.mu.Lock()
	c.cancel = cancel
	c.mu.Unlock()
	return ctx, func() {
		cancel()
		c.mu.Lock()
		c.cancel = nil
		c.mu.Unlock()
	}
}

// ------------------------------------------------------------------ flights

// Find looks a flight up by the number on the ticket. It downloads the whole
// OpenSky feed (tens of MB), so call it in the foreground only. It fails if
// the flight is not currently visible.
func (c *Core) Find(flight string) (*Flight, error) {
	s, err := session.New(strings.TrimSpace(flight), session.DefaultConfig())
	if err != nil {
		return nil, err
	}
	ctx, done := c.begin()
	defer done()
	snap, err := c.clientRef().Fetch(ctx)
	if err != nil {
		return nil, err
	}
	obs := s.Lookup(snap)
	if obs == nil {
		return nil, fmt.Errorf("%s is not currently visible: it may not be airborne yet, or it is outside ADS-B coverage", s.Flight)
	}
	f := &Flight{core: c, s: s}
	f.pending = s.Apply(obs, snap.Fetched, time.Now())
	return f, nil
}

// Restore rebuilds a flight from Flight.Save, e.g. at the start of a
// background refresh.
func (c *Core) Restore(saved string) (*Flight, error) {
	s, err := session.Restore([]byte(saved), session.DefaultConfig())
	if err != nil {
		return nil, err
	}
	return &Flight{core: c, s: s}, nil
}

// Flight is one tracked flight. Its methods are safe to call from any thread.
type Flight struct {
	core *Core

	mu      sync.Mutex
	s       *session.Session
	pending []notify.Event // raised by Find, handed out by the first Events call
}

// TakeEvents returns, and clears, events raised while finding the flight.
func (f *Flight) TakeEvents() *EventList {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := newEventList(f.pending)
	f.pending = nil
	return l
}

// SetOrigin sets the departure airport; an empty code clears it.
func (f *Flight) SetOrigin(code string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.s.SetOrigin(strings.ToUpper(strings.TrimSpace(code)))
}

// SetDest sets the arrival airport.
func (f *Flight) SetDest(code string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.s.SetDest(strings.ToUpper(strings.TrimSpace(code)))
}

// Refresh polls for this flight and returns the alerts to raise. Once the
// aircraft's transponder is known it asks for that aircraft only, which is
// small enough for a background refresh.
func (f *Flight) Refresh() (*EventList, error) {
	f.mu.Lock()
	icao := f.s.Icao24()
	f.mu.Unlock()

	ctx, done := f.core.begin()
	defer done()
	client := f.core.clientRef()
	var snap *opensky.Snapshot
	var err error
	if icao != "" {
		snap, err = client.FetchIcao(ctx, icao)
	} else {
		snap, err = client.Fetch(ctx)
	}
	if err != nil {
		return nil, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	obs := f.s.Lookup(snap)
	if obs == nil && icao != "" {
		// The transponder may now carry a different callsign (the next
		// rotation); only trust it while it still matches.
		for _, o := range snap.Aircraft {
			if o.Icao24 == icao {
				if id, ok := opensky.ParseCallsign(o.Callsign); ok && id == f.s.Flight {
					obs = o
				}
			}
		}
	}
	return newEventList(f.s.Apply(obs, snap.Fetched, time.Now())), nil
}

// Tick advances the clock without touching the network, raising the
// "arriving soon" alert when the countdown reaches it. Call it every second
// or so while the flight is on screen.
func (f *Flight) Tick() *EventList {
	f.mu.Lock()
	defer f.mu.Unlock()
	return newEventList(f.s.Tick(time.Now()))
}

// NextRefreshSec is how many seconds to wait before the next Refresh.
func (f *Flight) NextRefreshSec() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return int64(f.s.NextRefresh(time.Now()) / time.Second)
}

// SetProgressiveRefresh shortens the refresh interval close to arrival.
func (f *Flight) SetProgressiveRefresh(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.s.Config.Progressive = on
}

// Save serialises the flight for Core.Restore. It returns "" only if the
// session cannot be encoded, which would be a bug.
func (f *Flight) Save() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	buf, err := f.s.MarshalJSON()
	if err != nil {
		return ""
	}
	return string(buf)
}

// Status is everything a screen needs to draw the flight, as plain values.
func (f *Flight) Status() *Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return newStatus(f.s, time.Now())
}

// Remember saves the flight to the recent-searches list.
func (f *Flight) Remember() error {
	f.mu.Lock()
	entry := f.s.HistoryEntry(time.Now())
	f.mu.Unlock()
	return f.core.record(entry)
}
