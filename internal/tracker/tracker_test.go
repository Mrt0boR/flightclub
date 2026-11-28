package tracker

import (
	"encoding/json"
	"testing"
	"time"

	"flighttrack/internal/opensky"
)

// LHR, for destination-relative tests.
const lhrLat, lhrLon = 51.4706, -0.461941

var t0 = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

func at(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }

func air(min int, lat, lon, altFt float64) *opensky.Observation {
	return &opensky.Observation{
		Icao24: "400abc", Callsign: "BAW117", Lat: lat, Lon: lon,
		GeoAlt: altFt / 3.28084, Velocity: 230, HasPos: true, Seen: at(min),
	}
}

func ground(min int, lat, lon float64) *opensky.Observation {
	return &opensky.Observation{
		Icao24: "400abc", Callsign: "BAW117", Lat: lat, Lon: lon,
		OnGround: true, Velocity: 10, HasPos: true, Seen: at(min),
	}
}

type step struct {
	min  int
	obs  *opensky.Observation
	want string // event kind expected on this step, "" for none
}

func run(t *testing.T, s *State, cfg Config, steps []step) {
	t.Helper()
	for i, st := range steps {
		evs := Step(s, cfg, st.obs, at(st.min))
		got := ""
		if len(evs) > 1 {
			t.Fatalf("step %d: got %d events, want at most 1", i, len(evs))
		}
		if len(evs) == 1 {
			got = evs[0].Kind
		}
		if got != st.want {
			t.Fatalf("step %d (t+%dm): got event %q, want %q (phase %s)", i, st.min, got, st.want, s.Phase)
		}
	}
}

func TestTakeoffAndLandingAreDebounced(t *testing.T) {
	s := New("BA117", "LHR", lhrLat, lhrLon)
	run(t, s, DefaultConfig(), []step{
		{0, ground(0, 40.64, -73.78), KindTracking},
		{2, air(2, 40.7, -73.7, 3000), ""},          // first air poll: pending
		{4, air(4, 40.8, -73.5, 9000), KindTakeoff}, // held for 2 polls
		{6, air(6, 41.0, -73.0, 20000), ""},
		{400, ground(400, lhrLat, lhrLon), ""}, // pending
		{402, ground(402, lhrLat, lhrLon), KindLanding},
		{404, ground(404, lhrLat, lhrLon), ""}, // landed is terminal
	})
	if s.Phase != Landed {
		t.Fatalf("phase = %s, want landed", s.Phase)
	}
}

func TestGroundFlickerDoesNotLand(t *testing.T) {
	s := New("BA117", "LHR", lhrLat, lhrLon)
	run(t, s, DefaultConfig(), []step{
		{0, air(0, 50, -5, 35000), KindTracking},
		{2, ground(2, 50, -5), ""}, // one bad on_ground report
		{4, air(4, 50.1, -4.9, 35000), ""},
		{6, ground(6, 50.2, -4.8), ""},
		{8, air(8, 50.3, -4.7, 35000), ""},
	})
	if s.Phase != Air {
		t.Fatalf("phase = %s, want air", s.Phase)
	}
}

func TestProbableLandingWhenLostOnApproach(t *testing.T) {
	s := New("BA117", "LHR", lhrLat, lhrLon)
	run(t, s, DefaultConfig(), []step{
		{0, air(0, 51.47, -0.30, 2000), KindTracking}, // ~6 nm out, 2000 ft
		{5, nil, ""},
		{11, nil, KindProbableLanding}, // >10 min silent, low and close
		{40, nil, ""},                  // no signal_lost afterwards
	})
	if s.Phase != Landed {
		t.Fatalf("phase = %s, want landed", s.Phase)
	}
}

func TestLostInCruiseIsNotALanding(t *testing.T) {
	s := New("BA117", "LHR", lhrLat, lhrLon)
	run(t, s, DefaultConfig(), []step{
		{0, air(0, 55, -30, 38000), KindTracking}, // mid-Atlantic
		{15, nil, ""},
		{26, nil, KindSignalLost},
		{60, nil, ""}, // reported once
	})
}

func TestNoDestinationMeansNoInference(t *testing.T) {
	s := New("BA117", "", 0, 0)
	run(t, s, DefaultConfig(), []step{
		{0, air(0, 51.47, -0.30, 2000), KindTracking},
		{11, nil, ""},
		{26, nil, KindSignalLost},
	})
}

func TestStateSurvivesJSONRoundTrip(t *testing.T) {
	cfg := DefaultConfig()
	s := New("BA117", "LHR", lhrLat, lhrLon)
	Step(s, cfg, air(0, 50, -5, 35000), at(0))
	Step(s, cfg, ground(400, lhrLat, lhrLon), at(400)) // pending 1 of 2

	// Simulate a fresh process between polls, as on iOS.
	buf, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var restored State
	if err := json.Unmarshal(buf, &restored); err != nil {
		t.Fatal(err)
	}
	evs := Step(&restored, cfg, ground(402, lhrLat, lhrLon), at(402))
	if len(evs) != 1 || evs[0].Kind != KindLanding {
		t.Fatalf("after restore got %v, want a landing: debounce state was lost", evs)
	}
}

func TestLostReportedSurvivesRestart(t *testing.T) {
	cfg := DefaultConfig()
	s := New("BA117", "", 0, 0)
	Step(s, cfg, air(0, 55, -30, 38000), at(0))
	if evs := Step(s, cfg, nil, at(26)); len(evs) != 1 {
		t.Fatalf("want signal_lost, got %v", evs)
	}
	buf, _ := json.Marshal(s)
	var restored State
	_ = json.Unmarshal(buf, &restored)
	if evs := Step(&restored, cfg, nil, at(30)); len(evs) != 0 {
		t.Fatalf("signal_lost fired again after restart: %v", evs)
	}
}

func TestStaleStateExpires(t *testing.T) {
	cfg := DefaultConfig()
	s := New("BA117", "LHR", lhrLat, lhrLon)
	Step(s, cfg, air(0, 50, -5, 35000), at(0))
	// Next day, same flight number, first seen at the gate.
	next := 24 * 60
	evs := Step(s, cfg, ground(next, 40.64, -73.78), at(next))
	if len(evs) != 1 || evs[0].Kind != KindTracking {
		t.Fatalf("got %v, want a fresh tracking event rather than a false landing", evs)
	}
}

func TestLandingFarFromDestinationFlagsDiversion(t *testing.T) {
	cfg := DefaultConfig()
	s := New("BA117", "LHR", lhrLat, lhrLon)
	Step(s, cfg, air(0, 53.0, -2.0, 30000), at(0))
	Step(s, cfg, ground(30, 53.35, -2.27), at(30)) // Manchester
	evs := Step(s, cfg, ground(32, 53.35, -2.27), at(32))
	if len(evs) != 1 || evs[0].Kind != KindLanding {
		t.Fatalf("got %v, want landing", evs)
	}
	if want := "diversion"; !contains(evs[0].Body, want) {
		t.Fatalf("body %q does not mention %q", evs[0].Body, want)
	}
}

func TestNewRotationAfterLanding(t *testing.T) {
	cfg := DefaultConfig()
	s := New("BA117", "LHR", lhrLat, lhrLon)
	run(t, s, cfg, []step{
		{0, air(0, 51.47, -0.30, 2000), KindTracking},
		{11, nil, KindProbableLanding},
		{60, air(60, 51.6, -0.8, 5000), KindTracking}, // airborne again: start over
	})
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
