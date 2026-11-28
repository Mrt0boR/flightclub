// Package session is one tracked flight: what the user asked for, what the
// network last said about it, and everything derived from that — the arrival
// estimate, route progress, the alerts worth raising, and when to look again.
//
// It is the engine every front end drives. It has no network, no clock and no
// UI: callers fetch observations (opensky), pass in the time, and render what
// comes back. That keeps the terminal app and the iOS app identical in
// behaviour and makes every rule here testable.
package session

import (
	"fmt"
	"time"

	"flighttrack/internal/airports"
	"flighttrack/internal/eta"
	"flighttrack/internal/history"
	"flighttrack/internal/notify"
	"flighttrack/internal/opensky"
	"flighttrack/internal/tracker"
)

// KindArriving is the one-off "arriving soon" alert.
const KindArriving = "arriving"

// Config tunes a session.
type Config struct {
	Tracker tracker.Config
	// ArrivingAlertAt is how long before the estimated arrival the "arriving
	// soon" alert fires. Zero turns it off.
	ArrivingAlertAt time.Duration
	// Refresh is the normal interval between polls.
	Refresh time.Duration
	// MinRefresh is the floor for any interval, progressive or not.
	MinRefresh time.Duration
	// Progressive shortens the interval close to arrival, when the data that
	// matters (the landing) is about to happen. It costs credits.
	Progressive bool
}

// DefaultConfig matches the dashboard's long-standing defaults. Interactive
// use confirms phase changes on a single poll: the dashboard refreshes every
// few minutes, and waiting for a second poll would delay a landing alert by a
// whole interval.
func DefaultConfig() Config {
	tc := tracker.DefaultConfig()
	tc.Confirm = 1
	return Config{
		Tracker:         tc,
		ArrivingAlertAt: 15 * time.Minute,
		Refresh:         5 * time.Minute,
		MinRefresh:      time.Minute,
	}
}

// Session is one tracked flight. It is not safe for concurrent use; front
// ends own one and serialise access to it.
type Session struct {
	Config Config

	Flight opensky.FlightID
	Typed  string // as the user entered it, for display
	Origin airports.Airport
	Dest   airports.Airport

	Obs       *opensky.Observation // nil until found, or when lost
	Fetched   time.Time            // when Obs was received
	FromCache bool                 // Obs came from saved history, not the network
	Estimate  eta.Estimate
	Track     *tracker.State

	// StartNM is the distance to the destination at first fix, used for a
	// progress bar when no origin is known.
	StartNM float64

	arrivalAlerted bool
	// sawOutside records that the countdown has been seen outside the
	// arriving-soon window. The alert only fires on crossing into it, so
	// starting to track a flight that is already minutes out (or reopening
	// one) does not raise an alert about something the user is looking at.
	sawOutside bool
}

// New starts a session for a flight number as typed on a ticket.
func New(typed string, cfg Config) (*Session, error) {
	id, err := opensky.ParseFlight(typed)
	if err != nil {
		return nil, err
	}
	s := &Session{Config: cfg, Flight: id, Typed: typed}
	s.Track = tracker.New(id.String(), "", 0, 0)
	return s, nil
}

// Resume rebuilds a session from a saved history entry, opening on its cached
// position. It raises no events: the cached position is old news.
func Resume(e history.Entry, cfg Config, now time.Time) (*Session, error) {
	s, err := New(e.Flight, cfg)
	if err != nil {
		return nil, err
	}
	if e.Origin != "" {
		_ = s.SetOrigin(e.Origin)
	}
	if e.Dest != "" {
		_ = s.SetDest(e.Dest)
	}
	if obs := e.Observation(); obs != nil && e.Usable(now) {
		s.Obs, s.Fetched, s.FromCache = obs, e.Position.Fetched, true
		s.recompute()
	}
	return s, nil
}

// SetOrigin sets the departure airport by code. An empty code clears it.
func (s *Session) SetOrigin(code string) error {
	if code == "" {
		s.Origin = airports.Airport{}
		s.recompute()
		return nil
	}
	a, ok := airports.Lookup(code)
	if !ok {
		return fmt.Errorf("unknown airport code %q", code)
	}
	s.Origin = a
	s.recompute()
	return nil
}

// SetDest sets the arrival airport by code. Changing it resets the
// since-tracking baseline, which was measured against the old destination.
func (s *Session) SetDest(code string) error {
	a, ok := airports.Lookup(code)
	if !ok {
		return fmt.Errorf("unknown airport code %q", code)
	}
	s.Dest = a
	s.StartNM = 0
	s.Track.DestIATA, s.Track.DestLat, s.Track.DestLon = a.IATA, a.Lat, a.Lon
	s.recompute()
	return nil
}

// Apply folds a poll into the session. obs is nil when the flight was not in
// the feed. It returns the alerts to raise.
func (s *Session) Apply(obs *opensky.Observation, fetched, now time.Time) []notify.Event {
	events := tracker.Step(s.Track, s.Config.Tracker, obs, now)
	if obs != nil {
		s.Obs, s.Fetched, s.FromCache = obs, fetched, false
	}
	s.recompute()
	for _, e := range events {
		if e.Kind == tracker.KindLanding || e.Kind == tracker.KindProbableLanding {
			s.arrivalAlerted = true // no point warning about an arrival now
		}
	}
	return append(events, s.Tick(now)...)
}

// Tick is called on every clock tick between polls. It raises the "arriving
// soon" alert once, from the running countdown.
func (s *Session) Tick(now time.Time) []notify.Event {
	if s.arrivalAlerted || s.Config.ArrivingAlertAt <= 0 || !s.Estimate.Valid || s.Obs == nil || s.Obs.OnGround {
		return nil
	}
	left := s.Estimate.Countdown(now)
	if left > s.Config.ArrivingAlertAt {
		s.sawOutside = true
		return nil
	}
	if left <= 0 || !s.sawOutside {
		return nil
	}
	s.arrivalAlerted = true
	return []notify.Event{{
		Kind: KindArriving, Flight: s.Flight.String(), Callsign: s.callsign(), Time: now,
		Title: fmt.Sprintf("%s is arriving soon", s.Flight),
		Body: fmt.Sprintf("Estimated arrival at %s in about %s (%s GMT).",
			s.Dest.IATA, eta.FormatDuration(left), s.Estimate.ArrivalUTC.Format("15:04")),
	}}
}

// Landed reports whether the flight is believed to be down.
func (s *Session) Landed() bool { return s.Track.Phase == tracker.Landed }

// Done reports whether there is nothing left worth polling for: the flight
// has landed, and (if a destination is known) somewhere near it. A landing
// far from the destination is suspect, so polling carries on to let the next
// snapshot correct it.
func (s *Session) Done() bool {
	if !s.Landed() {
		return false
	}
	if s.Dest.IATA == "" || s.Obs == nil || !s.Obs.HasPos {
		return true
	}
	return eta.DistanceNM(s.Obs.Lat, s.Obs.Lon, s.Dest.Lat, s.Dest.Lon) < 75
}

// NextRefresh says how long to wait before the next poll. With Progressive
// on, it tightens as the countdown runs down, since the landing is the moment
// the data is for. It never returns less than MinRefresh.
func (s *Session) NextRefresh(now time.Time) time.Duration {
	d := s.Config.Refresh
	if s.Config.Progressive && s.Estimate.Valid && !s.Landed() {
		switch left := s.Estimate.Countdown(now); {
		case left < 10*time.Minute:
			d = min(d, time.Minute)
		case left < 30*time.Minute:
			d = min(d, 3*time.Minute)
		}
	}
	return max(d, s.Config.MinRefresh)
}

// Progress is what a progress bar should show.
type Progress struct {
	Fraction float64 // 0 to 1
	Route    bool    // true: origin to destination; false: since tracking began
	FlownNM  float64
	TotalNM  float64
}

// Progress reports route progress, falling back to progress since the first
// fix when no origin is known. ok is false when there is nothing to show.
func (s *Session) Progress() (p Progress, ok bool) {
	e := s.Estimate
	if e.HasProgress {
		return Progress{Fraction: e.Progress, Route: true, FlownNM: e.TotalNM - e.DistanceNM, TotalNM: e.TotalNM}, true
	}
	if s.StartNM <= 0 || s.Obs == nil || !s.Obs.HasPos || s.Dest.IATA == "" {
		return Progress{}, false
	}
	flown := s.StartNM - e.DistanceNM
	frac := flown / s.StartNM
	frac = max(0, min(1, frac))
	return Progress{Fraction: frac, FlownNM: max(0, flown), TotalNM: s.StartNM}, true
}

// HistoryEntry is the session as a saved search.
func (s *Session) HistoryEntry(now time.Time) history.Entry {
	e := history.Entry{
		Flight: s.Typed, FlightID: s.Flight.String(),
		Origin: s.Origin.IATA, Dest: s.Dest.IATA, LastUsed: now,
	}
	if s.Obs != nil && !s.FromCache {
		e.SetObservation(s.Obs, s.Fetched)
	}
	return e
}

// recompute refreshes everything derived from the observation and route.
func (s *Session) recompute() {
	if s.Obs == nil || s.Dest.IATA == "" {
		s.Estimate = eta.Estimate{Origin: s.Origin, Destination: s.Dest}
		return
	}
	s.Estimate = eta.Compute(s.Obs, s.Origin, s.Dest, s.Fetched)
	if s.StartNM <= 0 && s.Obs.HasPos {
		s.StartNM = s.Estimate.DistanceNM
	}
}

func (s *Session) callsign() string {
	if s.Obs != nil {
		return s.Obs.Callsign
	}
	return ""
}
