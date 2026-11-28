// Package tracker is the flight-phase state machine behind landing and
// takeoff alerts. It is pure: no network, no clock, no files. Callers feed it
// observations and the current time, and it returns the events worth raising.
//
// Every field of State is exported and serialised, so a caller that runs in
// short-lived processes (an iOS background refresh, a cron job) can save the
// state between polls and lose nothing — including the debounce counter and
// the flags that stop an event firing twice.
package tracker

import (
	"fmt"
	"time"

	"flighttrack/internal/eta"
	"flighttrack/internal/notify"
	"flighttrack/internal/opensky"
)

// Phase is where a flight is, as far as the tracker believes.
type Phase string

const (
	Unknown Phase = "unknown"
	Ground  Phase = "ground"
	Air     Phase = "air"
	// Landed means the flight was believed to land — confirmed on the ground,
	// or inferred from losing contact low and close to the destination. It is
	// terminal: nothing more is reported for this flight until it is reset.
	Landed Phase = "landed"
)

// Event kinds raised by the tracker, on top of those notify already knows.
const (
	KindTracking        = "tracking"
	KindTakeoff         = "takeoff"
	KindLanding         = "landing"
	KindProbableLanding = "probable_landing"
	KindSignalLost      = "signal_lost"
)

// Config tunes the state machine. The zero value is not useful; start from
// DefaultConfig.
type Config struct {
	// Confirm is how many consecutive polls a phase change must hold before it
	// is believed. on_ground flickers during the ground roll.
	Confirm int
	// LostAfter is how long an airborne flight can go unseen before contact
	// is reported lost.
	LostAfter time.Duration
	// ProbableAfter is how long a flight last seen low and close to its
	// destination can go unseen before it is reported as probably landed.
	// Shorter than LostAfter on purpose: transponders are commonly lost on
	// final approach, and that is the case worth reporting quickly.
	ProbableAfter time.Duration
	// ProbableWithinNM and ProbableBelowFt define "low and close".
	ProbableWithinNM float64
	ProbableBelowFt  float64
	// Expire drops saved state older than this, so yesterday's rotation of
	// the same flight number cannot produce a false landing today.
	Expire time.Duration
}

// DefaultConfig matches the CLI defaults.
func DefaultConfig() Config {
	return Config{
		Confirm:          2,
		LostAfter:        25 * time.Minute,
		ProbableAfter:    10 * time.Minute,
		ProbableWithinNM: 20,
		ProbableBelowFt:  4000,
		Expire:           18 * time.Hour,
	}
}

// Fix is the last position the tracker saw, kept so a silent flight can still
// be judged against its destination.
type Fix struct {
	Lat        float64 `json:"lat"`
	Lon        float64 `json:"lon"`
	AltitudeFt float64 `json:"altitude_ft"`
	SpeedKts   float64 `json:"speed_kts"`
	ClimbFPM   float64 `json:"climb_fpm"`
	HasPos     bool    `json:"has_pos"`
}

// State is one tracked flight. It is safe to marshal as JSON.
type State struct {
	Flight   string    `json:"flight"`
	Phase    Phase     `json:"phase"`
	LastSeen time.Time `json:"last_seen"`
	Icao24   string    `json:"icao24,omitempty"`
	Callsign string    `json:"callsign,omitempty"`
	LastFix  Fix       `json:"last_fix"`

	// Destination, optional. Without one the probable-landing inference is
	// off and only a confirmed on-ground report counts as a landing.
	DestIATA string  `json:"dest_iata,omitempty"`
	DestLat  float64 `json:"dest_lat,omitempty"`
	DestLon  float64 `json:"dest_lon,omitempty"`

	PendingPhase Phase `json:"pending_phase,omitempty"`
	PendingCount int   `json:"pending_count,omitempty"`
	LostReported bool  `json:"lost_reported,omitempty"`

	// Updated is when the tracker last changed this state; used for expiry.
	Updated time.Time `json:"updated"`
}

// New starts tracking a flight. dest may be empty.
func New(flight string, destIATA string, destLat, destLon float64) *State {
	return &State{Flight: flight, Phase: Unknown, DestIATA: destIATA, DestLat: destLat, DestLon: destLon}
}

// HasDest reports whether a destination is set.
func (s *State) HasDest() bool { return s.DestIATA != "" }

// Expired reports whether the state is too old to trust.
func (s *State) Expired(cfg Config, now time.Time) bool {
	return cfg.Expire > 0 && !s.Updated.IsZero() && now.Sub(s.Updated) > cfg.Expire
}

// Reset forgets everything but the flight and its destination.
func (s *State) Reset() {
	*s = State{Flight: s.Flight, Phase: Unknown, DestIATA: s.DestIATA, DestLat: s.DestLat, DestLon: s.DestLon}
}

// Step folds one poll into the state. obs is nil when the flight was not in
// the feed. It returns the events to raise, usually none.
func Step(s *State, cfg Config, obs *opensky.Observation, now time.Time) []notify.Event {
	if cfg.Confirm < 1 {
		cfg.Confirm = 1
	}
	if s.Expired(cfg, now) {
		s.Reset()
	}
	if obs == nil {
		return silent(s, cfg, now)
	}
	if s.Phase == Landed {
		// A landed flight that reappears airborne is a new rotation (or a
		// go-around after a wrong inference); either way start over.
		if obs.OnGround {
			s.touch(obs, now)
			return nil
		}
		s.Reset()
	}

	s.touch(obs, now)
	s.LostReported = false

	next := Air
	if obs.OnGround {
		next = Ground
	}
	if !confirm(s, cfg, next) {
		return nil
	}
	prev := s.Phase
	s.Phase = next
	s.PendingPhase, s.PendingCount = "", 0

	e := baseEvent(s, now)
	e.Lat, e.Lon, e.AltitudeM, e.SpeedKts = obs.Lat, obs.Lon, obs.GeoAlt, obs.SpeedKts()
	stamp := now.Local().Format("15:04 MST")
	switch {
	case prev == Ground && next == Air:
		e.Kind = KindTakeoff
		e.Title = fmt.Sprintf("%s has taken off", s.Flight)
		e.Body = fmt.Sprintf("Airborne at %s. %s", stamp, obs.Describe())
	case prev == Air && next == Ground:
		s.Phase = Landed
		e.Kind = KindLanding
		e.Title = fmt.Sprintf("%s has landed", s.Flight)
		e.Body = fmt.Sprintf("On the ground at %s. %s", stamp, obs.Describe())
		if s.HasDest() && obs.HasPos {
			if d := eta.DistanceNM(obs.Lat, obs.Lon, s.DestLat, s.DestLon); d > 75 {
				e.Body += fmt.Sprintf(" Note: %.0f nm from %s, so this may be a diversion.", d, s.DestIATA)
			}
		}
	default:
		e.Kind = KindTracking
		e.Title = fmt.Sprintf("%s: now tracking", s.Flight)
		e.Body = fmt.Sprintf("Picked up %s, currently %s. %s", obs.Callsign, next, obs.Describe())
	}
	return []notify.Event{e}
}

// silent handles a poll where the flight was not in the feed.
func silent(s *State, cfg Config, now time.Time) []notify.Event {
	if s.Phase != Air || s.LastSeen.IsZero() {
		return nil
	}
	gone := now.Sub(s.LastSeen)

	if s.lowAndClose(cfg) && gone > cfg.ProbableAfter {
		s.Phase = Landed
		s.PendingPhase, s.PendingCount = "", 0
		s.Updated = now
		e := baseEvent(s, now)
		e.Kind = KindProbableLanding
		e.Title = fmt.Sprintf("%s has probably landed", s.Flight)
		e.Body = fmt.Sprintf("Last seen %s at %.0f ft, %.0f nm from %s, then lost from coverage. Most likely on the ground.",
			s.LastSeen.Local().Format("15:04 MST"), s.LastFix.AltitudeFt,
			eta.DistanceNM(s.LastFix.Lat, s.LastFix.Lon, s.DestLat, s.DestLon), s.DestIATA)
		return []notify.Event{e}
	}
	if !s.LostReported && gone > cfg.LostAfter {
		s.LostReported = true
		s.Updated = now
		e := baseEvent(s, now)
		e.Kind = KindSignalLost
		e.Title = fmt.Sprintf("%s: contact lost", s.Flight)
		e.Body = fmt.Sprintf("No ADS-B contact since %s. It may have landed, or flown out of receiver coverage.",
			s.LastSeen.Local().Format("15:04 MST"))
		return []notify.Event{e}
	}
	return nil
}

// lowAndClose reports whether the last fix puts the aircraft on approach.
func (s *State) lowAndClose(cfg Config) bool {
	if !s.HasDest() || !s.LastFix.HasPos {
		return false
	}
	d := eta.DistanceNM(s.LastFix.Lat, s.LastFix.Lon, s.DestLat, s.DestLon)
	return d <= cfg.ProbableWithinNM && s.LastFix.AltitudeFt <= cfg.ProbableBelowFt
}

func (s *State) touch(obs *opensky.Observation, now time.Time) {
	s.LastSeen = obs.Seen
	if s.LastSeen.IsZero() {
		s.LastSeen = now
	}
	s.Icao24 = obs.Icao24
	s.Callsign = obs.Callsign
	s.LastFix = Fix{
		Lat: obs.Lat, Lon: obs.Lon, AltitudeFt: obs.AltitudeFt(),
		SpeedKts: obs.SpeedKts(), ClimbFPM: obs.ClimbFPM(), HasPos: obs.HasPos,
	}
	s.Updated = now
}

// confirm applies the debounce and reports whether next has now held long
// enough to be believed.
func confirm(s *State, cfg Config, next Phase) bool {
	// The first sighting needs no debounce: there is no previous phase to
	// flicker against, and it only raises a "now tracking" event.
	if s.Phase == Unknown {
		return true
	}
	if next == s.Phase {
		s.PendingPhase, s.PendingCount = "", 0
		return false
	}
	if s.PendingPhase == next {
		s.PendingCount++
	} else {
		s.PendingPhase, s.PendingCount = next, 1
	}
	return s.PendingCount >= cfg.Confirm
}

func baseEvent(s *State, now time.Time) notify.Event {
	return notify.Event{Flight: s.Flight, Callsign: s.Callsign, Icao24: s.Icao24, Time: now}
}
