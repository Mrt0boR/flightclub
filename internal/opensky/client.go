// Package opensky is a small client for the OpenSky Network live state API,
// plus the flight-number handling needed to match a passenger ticket against
// the callsign an aircraft actually transmits.
//
// OpenSky is free and open. Anonymous access allows roughly 400 credits a day
// and a full snapshot costs 4, so about 100 calls. A free account at
// https://opensky-network.org raises that to 4000 credits (~1000 calls).
package opensky

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	tokenURL  = "https://auth.opensky-network.org/auth/realms/opensky-network/protocol/openid-connect/token"
	statesURL = "https://opensky-network.org/api/states/all"

	// A full snapshot is tens of megabytes of JSON. The cap stops a malformed
	// or hostile response from growing without bound.
	maxResponseBytes = 128 << 20

	// CreditsPerSnapshot is what OpenSky charges for an unfiltered /states/all.
	CreditsPerSnapshot = 4
)

// Client talks to OpenSky. The zero value is not usable; call New.
type Client struct {
	http       *http.Client
	id, secret string

	// tokenMu guards the token and is held across the token request, so two
	// callers never fetch one each. mu guards the counters and is never held
	// across I/O, so a UI reading CreditsUsed cannot stall behind a request.
	tokenMu      sync.Mutex
	token        string
	tokenExpires time.Time

	mu        sync.Mutex
	credits   int // rough running total spent by this process
	remaining int // last X-Rate-Limit-Remaining seen, -1 if none
}

// New builds a client. Empty credentials mean anonymous access.
func New(clientID, clientSecret string) *Client {
	return &Client{
		http:      &http.Client{Timeout: 90 * time.Second},
		id:        strings.TrimSpace(clientID),
		secret:    strings.TrimSpace(clientSecret),
		remaining: -1,
	}
}

// Remaining reports the credits OpenSky says are left today, from the last
// response that carried an X-Rate-Limit-Remaining header. ok is false until
// one has been seen. Prefer it over CreditsUsed, which only counts this
// process.
func (c *Client) Remaining() (n int, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.remaining, c.remaining >= 0
}

// Authenticated reports whether credentials were supplied.
func (c *Client) Authenticated() bool { return c.id != "" && c.secret != "" }

// CreditsUsed reports roughly how many API credits this process has spent.
func (c *Client) CreditsUsed() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.credits
}

// DailyCredits is the quota that applies to this client.
func (c *Client) DailyCredits() int {
	if c.Authenticated() {
		return 4000
	}
	return 400
}

func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()
	if c.token != "" && time.Now().Before(c.tokenExpires) {
		return c.token, nil
	}
	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {c.id},
		"client_secret": {c.secret},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("token request: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		// The response body can echo the request; report the status only so a
		// secret never lands in a log or an on-screen error.
		return "", fmt.Errorf("OpenSky rejected the API credentials (%s)", resp.Status)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tok); err != nil {
		return "", fmt.Errorf("decode token: %w", err)
	}
	if tok.AccessToken == "" {
		return "", errors.New("token response contained no access_token")
	}
	ttl := time.Duration(tok.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	c.token = tok.AccessToken
	// Refresh a minute early so a request never races the expiry.
	c.tokenExpires = time.Now().Add(ttl - time.Minute)
	return c.token, nil
}

type statesResponse struct {
	Time   int64               `json:"time"`
	States [][]json.RawMessage `json:"states"`
}

// Fetch pulls one complete snapshot. OpenSky offers no server-side callsign
// filter, so the whole feed is retrieved and matched locally. It is large
// (tens of megabytes before compression); use it to find a flight, then
// FetchIcao to follow it.
func (c *Client) Fetch(ctx context.Context) (*Snapshot, error) {
	return c.get(ctx, statesURL, CreditsPerSnapshot)
}

// MaxIcaoPerRequest caps how many transponders one FetchIcao asks for, to
// keep the URL a sane length.
const MaxIcaoPerRequest = 100

// FetchIcao pulls only the given aircraft, by ICAO 24-bit transponder
// address (Observation.Icao24). The response is a few hundred bytes rather
// than the whole feed, which is what makes refreshing on a phone practical.
// OpenSky's documentation does not state the credit cost of this query, so
// it is counted as one and Remaining reports the real figure when the server
// sends it.
func (c *Client) FetchIcao(ctx context.Context, icao24s ...string) (*Snapshot, error) {
	q := url.Values{}
	for _, raw := range icao24s {
		hex := strings.ToLower(strings.TrimSpace(raw))
		if !validIcao(hex) {
			return nil, fmt.Errorf("%q is not an ICAO 24-bit address (expected 6 hex digits)", raw)
		}
		q.Add("icao24", hex)
	}
	switch n := len(q["icao24"]); {
	case n == 0:
		return nil, errors.New("FetchIcao needs at least one address")
	case n > MaxIcaoPerRequest:
		return nil, fmt.Errorf("FetchIcao takes at most %d addresses, got %d", MaxIcaoPerRequest, n)
	}
	return c.get(ctx, statesURL+"?"+q.Encode(), 1)
}

func validIcao(s string) bool {
	if len(s) != 6 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// get performs one states request and parses it into a snapshot.
func (c *Client) get(ctx context.Context, endpoint string, cost int) (*Snapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if c.Authenticated() {
		tok, err := c.accessToken(ctx)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach OpenSky: %w", err)
	}
	defer resp.Body.Close()

	c.mu.Lock()
	if v, err := strconv.Atoi(resp.Header.Get("X-Rate-Limit-Remaining")); err == nil && v >= 0 {
		c.remaining = v
	}
	// Only a served request costs credits; a refusal does not.
	if resp.StatusCode == http.StatusOK {
		c.credits += cost
	}
	c.mu.Unlock()

	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		msg := "OpenSky rate limit reached (HTTP 429): slow the refresh down, or add API credentials for a larger quota"
		if wait, err := strconv.Atoi(resp.Header.Get("X-Rate-Limit-Retry-After-Seconds")); err == nil && wait > 0 {
			msg += fmt.Sprintf(" (retry in %s)", (time.Duration(wait) * time.Second).Round(time.Minute))
		}
		return nil, errors.New(msg)
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("OpenSky refused the request (%s): check the API client ID and secret", resp.Status)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("OpenSky returned %s", resp.Status)
	}
	return parseStates(io.LimitReader(resp.Body, maxResponseBytes), time.Now())
}

// parseStates decodes a /states/all body into a snapshot.
func parseStates(r io.Reader, now time.Time) (*Snapshot, error) {
	var sr statesResponse
	if err := json.NewDecoder(r).Decode(&sr); err != nil {
		return nil, fmt.Errorf("could not read the OpenSky response: %w", err)
	}
	taken := time.Unix(sr.Time, 0).UTC()
	if sr.Time == 0 {
		taken = now.UTC()
	}
	snap := &Snapshot{
		Taken:    taken,
		Fetched:  now,
		Aircraft: make(map[FlightID]*Observation, len(sr.States)),
		Total:    len(sr.States),
	}
	for _, row := range sr.States {
		if len(row) < 12 {
			continue
		}
		callsign := strings.TrimSpace(rawString(row[1]))
		if callsign == "" {
			continue
		}
		id, ok := ParseCallsign(callsign)
		if !ok {
			continue
		}
		lon, lonOK := rawFloat(row[5])
		lat, latOK := rawFloat(row[6])
		baro, _ := rawFloat(row[7])
		geo := baro
		if len(row) > 13 {
			if g, ok := rawFloat(row[13]); ok {
				geo = g
			}
		}
		vel, _ := rawFloat(row[9])
		trk, _ := rawFloat(row[10])
		vr, _ := rawFloat(row[11])

		// Seen is when the aircraft was last heard from, not when the
		// snapshot was assembled: a position can be minutes old while still
		// listed, and treating it as fresh delays every lost-contact rule.
		seen := taken
		if lc, ok := rawFloat(row[4]); ok && lc > 0 {
			if t := time.Unix(int64(lc), 0).UTC(); t.Before(taken) {
				seen = t
			}
		}

		obs := &Observation{
			Icao24:   strings.TrimSpace(rawString(row[0])),
			Callsign: callsign,
			Country:  strings.TrimSpace(rawString(row[2])),
			Lat:      lat,
			Lon:      lon,
			BaroAlt:  baro,
			GeoAlt:   geo,
			OnGround: rawBool(row[8]),
			Velocity: vel,
			Track:    trk,
			VertRate: vr,
			HasPos:   lonOK && latOK,
			Seen:     seen,
		}
		// A flight number can appear twice: a positioning leg, or the previous
		// rotation still decaying out of the feed.
		if prev, dup := snap.Aircraft[id]; dup && !better(obs, prev) {
			continue
		}
		snap.Aircraft[id] = obs
	}
	return snap, nil
}

func rawString(r json.RawMessage) string {
	var s string
	if json.Unmarshal(r, &s) == nil {
		return s
	}
	return ""
}

func rawFloat(r json.RawMessage) (float64, bool) {
	var f float64
	if json.Unmarshal(r, &f) == nil {
		return f, true
	}
	return 0, false
}

func rawBool(r json.RawMessage) bool {
	var b bool
	if json.Unmarshal(r, &b) == nil {
		return b
	}
	return false
}
