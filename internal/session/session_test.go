package session

import (
	"strings"
	"testing"
	"time"

	"flighttrack/internal/airports"
	"flighttrack/internal/history"
	"flighttrack/internal/opensky"
	"flighttrack/internal/tracker"
)

var t0 = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

func obsAt(lat, lon, altFt, kts float64, onGround bool, seen time.Time) *opensky.Observation {
	return &opensky.Observation{
		Icao24: "400abc", Callsign: "BAW117", Lat: lat, Lon: lon,
		GeoAlt: altFt / 3.28084, Velocity: kts / 1.94384, OnGround: onGround,
		HasPos: true, Seen: seen,
	}
}

func newLHR(t *testing.T) *Session {
	t.Helper()
	s, err := New("BA117", DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetDest("LHR"); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestApplyRaisesTrackingThenLanding(t *testing.T) {
	s := newLHR(t)
	lhr, _ := airports.Lookup("LHR")

	evs := s.Apply(obsAt(51.0, -6.0, 35000, 450, false, t0), t0, t0) // ~210 nm out
	if len(evs) != 1 || evs[0].Kind != tracker.KindTracking {
		t.Fatalf("first fix: got %v", evs)
	}
	if !s.Estimate.Valid {
		t.Fatalf("estimate not valid: %s", s.Estimate.Reason)
	}

	later := t0.Add(20 * time.Minute)
	evs = s.Apply(obsAt(lhr.Lat, lhr.Lon, 0, 15, true, later), later, later)
	if len(evs) != 1 || evs[0].Kind != tracker.KindLanding {
		t.Fatalf("landing: got %v", evs)
	}
	if !s.Landed() || !s.Done() {
		t.Fatalf("landed=%v done=%v, want both true", s.Landed(), s.Done())
	}
}

func TestArrivingAlertFiresOnceFromTheClock(t *testing.T) {
	s := newLHR(t)
	// ~125 nm out at 300 kts: about 25 minutes, outside the 15-minute window.
	if evs := s.Apply(obsAt(51.47, -3.85, 20000, 300, false, t0), t0, t0); len(evs) != 1 {
		t.Fatalf("first fix: got %v, want only the tracking event", evs)
	}
	if evs := s.Tick(t0.Add(5 * time.Minute)); len(evs) != 0 {
		t.Fatalf("alert too early: %v", evs)
	}
	// No new data: the countdown alone crosses the threshold.
	if evs := s.Tick(t0.Add(12 * time.Minute)); len(evs) != 1 || evs[0].Kind != KindArriving {
		t.Fatalf("got %v, want one arriving alert", evs)
	}
	if evs := s.Tick(t0.Add(13 * time.Minute)); len(evs) != 0 {
		t.Fatalf("arriving alert repeated: %v", evs)
	}
}

func TestArrivingAlertNotRaisedAfterLanding(t *testing.T) {
	s := newLHR(t)
	lhr, _ := airports.Lookup("LHR")
	s.Apply(obsAt(51.47, -0.30, 1500, 160, false, t0), t0, t0)
	s.arrivalAlerted = false

	t1 := t0.Add(2 * time.Minute)
	s.Apply(obsAt(lhr.Lat, lhr.Lon, 0, 20, true, t1), t1, t1)
	if evs := s.Tick(t1.Add(time.Second)); len(evs) != 0 {
		t.Fatalf("arriving alert after landing: %v", evs)
	}
}

func TestDivertedLandingIsNotDone(t *testing.T) {
	s := newLHR(t)
	man, _ := airports.Lookup("MAN")
	s.Apply(obsAt(53.0, -2.0, 20000, 350, false, t0), t0, t0)
	t1 := t0.Add(20 * time.Minute)
	evs := s.Apply(obsAt(man.Lat, man.Lon, 0, 20, true, t1), t1, t1)
	if len(evs) != 1 || evs[0].Kind != tracker.KindLanding {
		t.Fatalf("got %v", evs)
	}
	if !strings.Contains(evs[0].Body, "diversion") {
		t.Fatalf("body does not flag a diversion: %q", evs[0].Body)
	}
	if s.Done() {
		t.Fatal("Done() true for a landing 130 nm from the destination; polling should continue")
	}
}

func TestSetDestResetsSinceTrackingBaseline(t *testing.T) {
	s := newLHR(t)
	s.Apply(obsAt(51.0, -3.0, 30000, 450, false, t0), t0, t0)
	if s.StartNM == 0 {
		t.Fatal("StartNM not set on first fix")
	}
	before := s.StartNM
	if err := s.SetDest("MAN"); err != nil {
		t.Fatal(err)
	}
	if s.StartNM == before || s.StartNM == 0 {
		t.Fatalf("StartNM = %.0f after changing destination, want a fresh baseline (was %.0f)", s.StartNM, before)
	}
}

func TestProgressFallsBackToSinceTracking(t *testing.T) {
	s := newLHR(t)
	s.Apply(obsAt(51.0, -5.0, 35000, 450, false, t0), t0, t0)
	t1 := t0.Add(10 * time.Minute)
	s.Apply(obsAt(51.2, -2.5, 35000, 450, false, t1), t1, t1)

	p, ok := s.Progress()
	if !ok || p.Route {
		t.Fatalf("progress = %+v ok=%v, want since-tracking progress", p, ok)
	}
	if p.Fraction <= 0 || p.Fraction >= 1 {
		t.Fatalf("fraction %.2f out of range", p.Fraction)
	}

	_ = s.SetOrigin("JFK")
	p, ok = s.Progress()
	if !ok || !p.Route {
		t.Fatalf("with an origin, want route progress, got %+v", p)
	}
}

func TestProgressiveRefresh(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Progressive = true
	s, _ := New("BA117", cfg)
	_ = s.SetDest("LHR")

	s.Apply(obsAt(50.0, -20.0, 38000, 480, false, t0), t0, t0) // hours out
	if got := s.NextRefresh(t0); got != cfg.Refresh {
		t.Fatalf("far out: %s, want %s", got, cfg.Refresh)
	}
	s.Apply(obsAt(51.47, -2.05, 12000, 300, false, t0), t0, t0) // ~12 min
	if got := s.NextRefresh(t0); got != 3*time.Minute {
		t.Fatalf("close in: %s, want 3m", got)
	}
	s.Apply(obsAt(51.47, -0.9, 3000, 180, false, t0), t0, t0) // ~6 min
	if got := s.NextRefresh(t0); got != time.Minute {
		t.Fatalf("final approach: %s, want 1m", got)
	}
}

func TestResumeOpensOnCacheWithoutEvents(t *testing.T) {
	e := history.Entry{Flight: "BA117", FlightID: "BAW117", Dest: "LHR", LastUsed: t0}
	e.SetObservation(obsAt(51.0, -3.0, 30000, 450, false, t0), t0)

	s, err := Resume(e, DefaultConfig(), t0.Add(5*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !s.FromCache || s.Obs == nil || !s.Estimate.Valid {
		t.Fatalf("resume did not open on cache: fromCache=%v obs=%v valid=%v", s.FromCache, s.Obs != nil, s.Estimate.Valid)
	}
	if got := s.HistoryEntry(t0).Position; got != nil {
		t.Fatal("cached position written back as if it were fresh")
	}
}
