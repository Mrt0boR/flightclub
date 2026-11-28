package flightcore

import (
	"time"

	"flighttrack/internal/airports"
	"flighttrack/internal/eta"
	"flighttrack/internal/notify"
	"flighttrack/internal/session"
	"flighttrack/internal/tracker"
)

// Status is a flight's current picture, flattened for Swift. Times are Unix
// seconds; zero means unknown.
type Status struct {
	Flight   string // as typed, e.g. "BA117"
	Callsign string // as transmitted, e.g. "BAW117"
	Icao24   string

	Found     bool   // a position has been received
	FromCache bool   // the position is from saved history, not live
	Phase     string // unknown | ground | air | landed
	Landed    bool
	Done      bool // landed near the destination: nothing left to poll for

	OnGround   bool
	HasPos     bool
	Lat, Lon   float64
	AltitudeFt float64
	SpeedKts   float64
	ClimbFPM   float64
	TrackDeg   float64
	SeenUnix   int64
	DataAgeSec int64

	OriginCode, OriginLabel string
	DestCode, DestLabel     string

	ETAValid     bool
	ETAQuality   string // fair | rough | unavailable
	ETAReason    string
	ArrivalUnix  int64
	CountdownSec int64 // negative once overdue
	Countdown    string
	DistanceNM   float64
	BearingDeg   float64
	Compass      string

	HasProgress   bool
	Progress      float64 // 0 to 1
	ProgressRoute bool    // origin to destination; false means since tracking began
	FlownNM       float64
	TotalNM       float64
}

func newStatus(s *session.Session, now time.Time) *Status {
	st := &Status{
		Flight: s.Typed, Phase: string(s.Track.Phase), Landed: s.Landed(), Done: s.Done(),
		FromCache: s.FromCache, Icao24: s.Icao24(),
		OriginCode: s.Origin.IATA, DestCode: s.Dest.IATA,
	}
	if s.Origin.IATA != "" {
		st.OriginLabel = s.Origin.Label()
	}
	if s.Dest.IATA != "" {
		st.DestLabel = s.Dest.Label()
	}
	if o := s.Obs; o != nil {
		st.Found, st.Callsign, st.OnGround, st.HasPos = true, o.Callsign, o.OnGround, o.HasPos
		st.Lat, st.Lon, st.TrackDeg = o.Lat, o.Lon, o.Track
		st.AltitudeFt, st.SpeedKts, st.ClimbFPM = o.AltitudeFt(), o.SpeedKts(), o.ClimbFPM()
		st.SeenUnix = unix(o.Seen)
		if !s.Fetched.IsZero() {
			st.DataAgeSec = int64(now.Sub(s.Fetched) / time.Second)
		}
	} else {
		st.Callsign = s.Track.Callsign
	}

	e := s.Estimate
	st.ETAValid, st.ETAQuality, st.ETAReason = e.Valid, e.Quality.String(), e.Reason
	st.DistanceNM, st.BearingDeg = e.DistanceNM, e.BearingDeg
	if e.DistanceNM > 0 {
		st.Compass = eta.Compass(e.BearingDeg)
	}
	if e.Valid {
		left := e.Countdown(now)
		st.ArrivalUnix, st.CountdownSec, st.Countdown = unix(e.ArrivalUTC), int64(left/time.Second), eta.FormatDuration(left)
	}
	if p, ok := s.Progress(); ok {
		st.HasProgress, st.Progress, st.ProgressRoute = true, p.Fraction, p.Route
		st.FlownNM, st.TotalNM = p.FlownNM, p.TotalNM
	}
	return st
}

// Event is one alert worth showing as a notification.
type Event struct {
	Kind     string // tracking | takeoff | landing | probable_landing | signal_lost | arriving
	Flight   string
	Callsign string
	Title    string
	Body     string
	TimeUnix int64
}

// IsLanding reports whether the event means the flight is down, confirmed or
// inferred. Handy for cancelling a scheduled "should have landed" reminder.
func (e *Event) IsLanding() bool {
	return e.Kind == tracker.KindLanding || e.Kind == tracker.KindProbableLanding
}

// EventList is a list of events (gomobile cannot carry a slice of structs).
type EventList struct{ items []*Event }

func (l *EventList) Len() int { return len(l.items) }

// Get returns the i'th event, or nil when out of range.
func (l *EventList) Get(i int) *Event {
	if i < 0 || i >= len(l.items) {
		return nil
	}
	return l.items[i]
}

func newEventList(evs []notify.Event) *EventList {
	l := &EventList{}
	for _, e := range evs {
		l.items = append(l.items, &Event{
			Kind: e.Kind, Flight: e.Flight, Callsign: e.Callsign,
			Title: e.Title, Body: e.Body, TimeUnix: unix(e.Time),
		})
	}
	return l
}

// Airport is one entry from the embedded airport table.
type Airport struct {
	IATA, ICAO, Name, City, Country, Label string
	Lat, Lon                               float64
}

func newAirport(a airports.Airport) *Airport {
	return &Airport{IATA: a.IATA, ICAO: a.ICAO, Name: a.Name, City: a.City,
		Country: a.Country, Label: a.Label(), Lat: a.Lat, Lon: a.Lon}
}

// AirportList is a list of airports.
type AirportList struct{ items []*Airport }

func (l *AirportList) Len() int { return len(l.items) }

// Get returns the i'th airport, or nil when out of range.
func (l *AirportList) Get(i int) *Airport {
	if i < 0 || i >= len(l.items) {
		return nil
	}
	return l.items[i]
}

func unix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}
