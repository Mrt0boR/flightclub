package flightcore

import (
	"fmt"
	"strings"
	"time"

	"flighttrack/internal/airports"
	"flighttrack/internal/history"
	"flighttrack/internal/notify"
	"flighttrack/internal/session"
)

// ----------------------------------------------------------------- airports

// SearchAirports matches airports by code, name or city, best first.
func SearchAirports(query string, limit int) *AirportList {
	l := &AirportList{}
	for _, a := range airports.Search(query, limit) {
		l.items = append(l.items, newAirport(a))
	}
	return l
}

// LookupAirport finds one airport by IATA or ICAO code.
func LookupAirport(code string) (*Airport, error) {
	a, ok := airports.Lookup(code)
	if !ok {
		return nil, fmt.Errorf("unknown airport code %q", code)
	}
	return newAirport(a), nil
}

// NormalizeFlight turns a ticket flight number into the transmitted callsign,
// e.g. "BA117" -> "BAW117", or fails with a readable reason. Useful for
// validating input before spending credits on Find.
func NormalizeFlight(flight string) (string, error) {
	s, err := session.New(flight, session.DefaultConfig())
	if err != nil {
		return "", err
	}
	return s.Flight.String(), nil
}

// ------------------------------------------------------------------ history

// Recent is one saved search.
type Recent struct {
	Flight      string
	Origin      string
	Dest        string
	Label       string
	LastUsed    int64 // Unix seconds
	HasCache    bool
	CacheAge    int64  // seconds, valid when HasCache
	Freshness   string // fresh | aging | stale, for colouring
	CacheUsable bool   // fresh enough to open without a network call
}

// RecentList is a list of saved searches, most recent first.
type RecentList struct{ items []*Recent }

func (l *RecentList) Len() int { return len(l.items) }

// Get returns the i'th entry, or nil when out of range.
func (l *RecentList) Get(i int) *Recent {
	if i < 0 || i >= len(l.items) {
		return nil
	}
	return l.items[i]
}

// Recents lists the saved searches.
func (c *Core) Recents() *RecentList {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	l := &RecentList{}
	for _, e := range c.hist.Entries {
		r := &Recent{Flight: e.Flight, Origin: e.Origin, Dest: e.Dest, Label: e.Label(),
			LastUsed: unix(e.LastUsed), CacheUsable: e.Usable(now)}
		if age, ok := e.Age(now); ok {
			r.HasCache, r.CacheAge, r.Freshness = true, int64(age/time.Second), history.Rate(age).String()
		}
		l.items = append(l.items, r)
	}
	return l
}

// OpenRecent reopens a saved search. When its cached position is still fresh
// it opens on that with no network call; Refresh then brings it up to date.
func (c *Core) OpenRecent(i int) (*Flight, error) {
	c.mu.Lock()
	if i < 0 || i >= len(c.hist.Entries) {
		c.mu.Unlock()
		return nil, fmt.Errorf("no saved search at %d", i)
	}
	e := c.hist.Entries[i]
	c.mu.Unlock()

	s, err := session.Resume(e, session.DefaultConfig(), time.Now())
	if err != nil {
		return nil, err
	}
	if s.Obs != nil {
		return &Flight{core: c, s: s}, nil
	}
	f, err := c.Find(e.Flight)
	if err != nil {
		return nil, err
	}
	_ = f.SetOrigin(s.Origin.IATA)
	if s.Dest.IATA != "" {
		_ = f.SetDest(s.Dest.IATA)
	}
	return f, nil
}

// ClearRecents deletes the saved searches.
func (c *Core) ClearRecents() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hist = &history.File{}
	return history.Clear(c.histPath)
}

func (c *Core) record(e history.Entry) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hist.Record(e)
	return c.hist.Save(c.histPath)
}

// ------------------------------------------------------------------ discord

// ValidateDiscordWebhook checks a pasted webhook URL without sending anything.
func ValidateDiscordWebhook(url string) error {
	_, err := notify.NewDiscord(strings.TrimSpace(url))
	return err
}

// SendDiscord posts an alert to a Discord channel webhook. Pass the fields of
// an Event, or anything else for a test message.
func SendDiscord(url, kind, title, body string) error {
	d, err := notify.NewDiscord(strings.TrimSpace(url))
	if err != nil {
		return err
	}
	return d.Notify(notify.Event{Kind: kind, Title: title, Body: body, Time: time.Now()})
}
