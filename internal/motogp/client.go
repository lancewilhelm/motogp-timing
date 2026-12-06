// Package motogp is a small client for the public MotoGP results API
// (api.motogp.pulselive.com). It needs no key.
package motogp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const DefaultBaseURL = "https://api.motogp.pulselive.com/motogp/v1/results"

type Client struct {
	BaseURL   string
	HTTP      *http.Client
	UserAgent string
	// Delay is waited before every request, to stay polite to the upstream API.
	Delay time.Duration
}

func New() *Client {
	return &Client{
		BaseURL:   DefaultBaseURL,
		HTTP:      &http.Client{Timeout: 60 * time.Second},
		UserAgent: "motogp-timing/1.0",
		Delay:     200 * time.Millisecond,
	}
}

type Season struct {
	ID      string `json:"id"`
	Year    int    `json:"year"`
	Current bool   `json:"current"`
}

type Circuit struct {
	Name   string `json:"name"`
	Place  string `json:"place"`
	Nation string `json:"nation"`
}

type Country struct {
	ISO  string `json:"iso"`
	Name string `json:"name"`
}

type Event struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	SponsoredName string  `json:"sponsored_name"`
	ShortName     string  `json:"short_name"`
	DateStart     string  `json:"date_start"`
	DateEnd       string  `json:"date_end"`
	Test          bool    `json:"test"`
	Status        string  `json:"status"`
	Circuit       Circuit `json:"circuit"`
	Country       Country `json:"country"`
}

type Category struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type FileRef struct {
	URL string `json:"url"`
}

type Session struct {
	ID        string             `json:"id"`
	Type      string             `json:"type"`
	Number    *int               `json:"number"`
	Date      string             `json:"date"`
	Status    string             `json:"status"`
	Condition map[string]string  `json:"condition"`
	Files     map[string]FileRef `json:"session_files"`
}

// Key is the short session name used throughout the app: FP1, PR, Q2, SPR, RAC, ...
func (s Session) Key() string {
	if s.Number != nil {
		return fmt.Sprintf("%s%d", s.Type, *s.Number)
	}
	return s.Type
}

func (s Session) AnalysisURL() string { return s.Files["analysis"].URL }

type Classification struct {
	Classification []ClassifiedRider `json:"classification"`
}

type ClassifiedRider struct {
	Position *int `json:"position"`
	Rider    struct {
		FullName string  `json:"full_name"`
		Number   int     `json:"number"`
		Country  Country `json:"country"`
	} `json:"rider"`
	Team struct {
		Name string `json:"name"`
	} `json:"team"`
	Constructor struct {
		Name string `json:"name"`
	} `json:"constructor"`
	Status       string  `json:"status"`
	TotalLaps    *int    `json:"total_laps"`
	Time         string  `json:"time"`
	Points       float64 `json:"points"`
	AverageSpeed float64 `json:"average_speed"`
	Gap          struct {
		First string `json:"first"`
		Lap   string `json:"lap"`
	} `json:"gap"`
	BestLap *struct {
		Number int    `json:"number"`
		Time   string `json:"time"`
	} `json:"best_lap"`
}

// CleanClass turns "MotoGP™" into "MotoGP".
func CleanClass(name string) string {
	return strings.TrimSpace(strings.ReplaceAll(name, "™", ""))
}

// Get fetches url and returns the body. Non-2xx responses are errors.
func (c *Client) Get(ctx context.Context, rawURL string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		wait := c.Delay + time.Duration(attempt)*2*time.Second
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", c.UserAgent)
		resp, err := c.HTTP.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			lastErr = fmt.Errorf("GET %s: HTTP %d", rawURL, resp.StatusCode)
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("GET %s: HTTP %d", rawURL, resp.StatusCode)
		}
		return body, nil
	}
	return nil, lastErr
}

func (c *Client) getJSON(ctx context.Context, path string, q url.Values, v any) ([]byte, error) {
	u := c.BaseURL + "/" + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	body, err := c.Get(ctx, u)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	return body, nil
}

func (c *Client) Seasons(ctx context.Context) ([]Season, error) {
	var out []Season
	_, err := c.getJSON(ctx, "seasons", nil, &out)
	return out, err
}

func (c *Client) Season(ctx context.Context, year int) (Season, error) {
	seasons, err := c.Seasons(ctx)
	if err != nil {
		return Season{}, err
	}
	for _, s := range seasons {
		if s.Year == year {
			return s, nil
		}
	}
	return Season{}, fmt.Errorf("season %d not found", year)
}

// Events lists a season's events. finishedOnly limits it to events that have ended.
func (c *Client) Events(ctx context.Context, seasonID string, finishedOnly bool) ([]Event, error) {
	q := url.Values{"seasonUuid": {seasonID}}
	if finishedOnly {
		q.Set("isFinished", "true")
	}
	var out []Event
	_, err := c.getJSON(ctx, "events", q, &out)
	return out, err
}

func (c *Client) Categories(ctx context.Context, eventID string) ([]Category, error) {
	var out []Category
	_, err := c.getJSON(ctx, "categories", url.Values{"eventUuid": {eventID}}, &out)
	return out, err
}

func (c *Client) Sessions(ctx context.Context, eventID, categoryID string) ([]Session, error) {
	var out []Session
	_, err := c.getJSON(ctx, "sessions", url.Values{"eventUuid": {eventID}, "categoryUuid": {categoryID}}, &out)
	return out, err
}

// Classification returns the parsed classification and the raw JSON body.
func (c *Client) Classification(ctx context.Context, sessionID string) (Classification, []byte, error) {
	var out Classification
	raw, err := c.getJSON(ctx, "session/"+url.PathEscape(sessionID)+"/classification", url.Values{"test": {"false"}}, &out)
	return out, raw, err
}
