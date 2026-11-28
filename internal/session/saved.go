package session

import (
	"encoding/json"
	"fmt"

	"flighttrack/internal/history"
	"flighttrack/internal/opensky"
	"flighttrack/internal/tracker"
)

// saved is the on-disk form of a session. Front ends that run in short-lived
// processes (an iOS background refresh) save after every poll and restore
// before the next, so nothing — not the debounce, not the one-off alerts —
// depends on the process staying alive.
type saved struct {
	Version        int               `json:"version"`
	Typed          string            `json:"typed"`
	Origin         string            `json:"origin,omitempty"`
	Dest           string            `json:"dest,omitempty"`
	Position       *history.Position `json:"position,omitempty"`
	FromCache      bool              `json:"from_cache,omitempty"`
	StartNM        float64           `json:"start_nm,omitempty"`
	ArrivalAlerted bool              `json:"arrival_alerted,omitempty"`
	SawOutside     bool              `json:"saw_outside,omitempty"`
	Track          *tracker.State    `json:"track"`
}

const savedVersion = 1

// MarshalJSON saves the session.
func (s *Session) MarshalJSON() ([]byte, error) {
	v := saved{
		Version: savedVersion, Typed: s.Typed,
		Origin: s.Origin.IATA, Dest: s.Dest.IATA,
		FromCache: s.FromCache, StartNM: s.StartNM,
		ArrivalAlerted: s.arrivalAlerted, SawOutside: s.sawOutside, Track: s.Track,
	}
	if s.Obs != nil {
		var e history.Entry
		e.SetObservation(s.Obs, s.Fetched)
		v.Position = e.Position
	}
	return json.Marshal(v)
}

// Restore rebuilds a session saved with json.Marshal.
func Restore(data []byte, cfg Config) (*Session, error) {
	var v saved
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, fmt.Errorf("saved flight is unreadable: %w", err)
	}
	if v.Version != savedVersion {
		return nil, fmt.Errorf("saved flight has version %d, want %d", v.Version, savedVersion)
	}
	s, err := New(v.Typed, cfg)
	if err != nil {
		return nil, err
	}
	if v.Origin != "" {
		if err := s.SetOrigin(v.Origin); err != nil {
			return nil, err
		}
	}
	if v.Dest != "" {
		if err := s.SetDest(v.Dest); err != nil {
			return nil, err
		}
	}
	if v.Track != nil {
		s.Track = v.Track
	}
	if v.Position != nil {
		e := history.Entry{Position: v.Position}
		s.Obs, s.Fetched = e.Observation(), v.Position.Fetched
	}
	s.FromCache, s.StartNM, s.arrivalAlerted, s.sawOutside = v.FromCache, v.StartNM, v.ArrivalAlerted, v.SawOutside
	s.recompute()
	return s, nil
}

// Icao24 is the transponder address once the flight has been found, which
// lets a refresh ask for just this aircraft. Empty until then.
func (s *Session) Icao24() string {
	if s.Obs != nil && s.Obs.Icao24 != "" {
		return s.Obs.Icao24
	}
	return s.Track.Icao24
}

// Lookup finds this session's flight in a snapshot.
func (s *Session) Lookup(snap *opensky.Snapshot) *opensky.Observation {
	obs, _ := snap.Lookup(s.Flight)
	return obs
}

// compile-time check that Session round-trips through encoding/json.
var _ json.Marshaler = (*Session)(nil)
