// Package syncer downloads timing data from the MotoGP results API and stores it.
package syncer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lancewilhelm/motogp-timing/internal/analysis"
	"github.com/lancewilhelm/motogp-timing/internal/motogp"
	"github.com/lancewilhelm/motogp-timing/internal/store"
)

// Request asks for a season's events in one or more classes.
type Request struct {
	Year    int      `json:"year"`
	Classes []string `json:"classes"`
	// Events are short codes (VAL). Empty means every finished event of the season.
	Events []string `json:"events"`
	// Force downloads sessions again even when they are already stored.
	Force bool `json:"force"`
}

type State string

const (
	Queued    State = "queued"
	Running   State = "running"
	Done      State = "done"
	Failed    State = "failed"
	Cancelled State = "cancelled"
)

// Job is one sync run. Read it through Manager.Jobs, which returns copies.
type Job struct {
	ID       string    `json:"id"`
	Request  Request   `json:"request"`
	State    State     `json:"state"`
	Created  time.Time `json:"created"`
	Finished time.Time `json:"finished,omitzero"`
	Total    int       `json:"total"`
	Done     int       `json:"done"`
	Synced   int       `json:"synced"`
	Skipped  int       `json:"skipped"`
	Errors   int       `json:"errors"`
	Current  string    `json:"current"`
	Log      []string  `json:"log"`
	Error    string    `json:"error,omitempty"`

	cancel context.CancelFunc
}

type Manager struct {
	Store   *store.Store
	Client  *motogp.Client
	DataDir string
	Log     *slog.Logger

	mu    sync.Mutex
	jobs  []*Job
	queue chan *Job
	seq   int
}

func NewManager(st *store.Store, c *motogp.Client, dataDir string, log *slog.Logger) *Manager {
	return &Manager{Store: st, Client: c, DataDir: dataDir, Log: log, queue: make(chan *Job, 32)}
}

// Run processes queued jobs one at a time until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-m.queue:
			m.run(ctx, j)
		}
	}
}

func normalizeClasses(in []string) []string {
	var out []string
	for _, c := range in {
		c = motogp.CleanClass(c)
		if c != "" && !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, c) }) {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		out = []string{"MotoGP"}
	}
	return out
}

// Submit queues a sync. An identical queued or running request is returned instead of a duplicate.
func (m *Manager) Submit(req Request) (Job, error) {
	if req.Year < 1949 || req.Year > time.Now().Year()+1 {
		return Job{}, fmt.Errorf("year %d is out of range", req.Year)
	}
	req.Classes = normalizeClasses(req.Classes)
	for i, e := range req.Events {
		req.Events[i] = strings.ToUpper(strings.TrimSpace(e))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := fmt.Sprint(req)
	for _, j := range m.jobs {
		if (j.State == Queued || j.State == Running) && fmt.Sprint(j.Request) == key {
			return j.snapshot(), nil
		}
	}
	m.seq++
	j := &Job{ID: strconv.Itoa(m.seq), Request: req, State: Queued, Created: time.Now()}
	select {
	case m.queue <- j:
	default:
		return Job{}, errors.New("too many queued syncs; try again shortly")
	}
	m.jobs = append(m.jobs, j)
	if len(m.jobs) > 20 {
		m.jobs = m.jobs[len(m.jobs)-20:]
	}
	return j.snapshot(), nil
}

func (m *Manager) Cancel(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.ID != id {
			continue
		}
		switch j.State {
		case Queued:
			j.State, j.Finished = Cancelled, time.Now()
			return true
		case Running:
			if j.cancel != nil {
				j.cancel()
			}
			return true
		}
	}
	return false
}

// Jobs returns copies of recent jobs, newest first.
func (m *Manager) Jobs() []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Job, 0, len(m.jobs))
	for i := len(m.jobs) - 1; i >= 0; i-- {
		out = append(out, m.jobs[i].snapshot())
	}
	return out
}

func (j *Job) snapshot() Job {
	c := *j
	c.Log = slices.Clone(j.Log)
	c.cancel = nil
	return c
}

func (m *Manager) update(j *Job, f func(*Job)) {
	m.mu.Lock()
	f(j)
	m.mu.Unlock()
}

func (m *Manager) logf(j *Job, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	m.Log.Info("sync", "job", j.ID, "msg", msg)
	m.update(j, func(j *Job) {
		j.Log = append(j.Log, time.Now().Format("15:04:05")+"  "+msg)
		if len(j.Log) > 300 {
			j.Log = j.Log[len(j.Log)-300:]
		}
	})
}

type task struct {
	event   motogp.Event
	class   string
	session motogp.Session
}

func (m *Manager) run(parent context.Context, j *Job) {
	m.mu.Lock()
	if j.State != Queued {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	j.State, j.cancel = Running, cancel
	m.mu.Unlock()

	err := m.execute(ctx, j)
	m.update(j, func(j *Job) {
		j.Finished = time.Now()
		j.Current = ""
		switch {
		case errors.Is(err, context.Canceled):
			j.State = Cancelled
		case err != nil:
			j.State, j.Error = Failed, err.Error()
		default:
			j.State = Done
		}
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		m.logf(j, "Failed: %v", err)
	} else {
		m.logf(j, "Finished: %d synced, %d already up to date, %d errors", j.Synced, j.Skipped, j.Errors)
	}
}

func (m *Manager) execute(ctx context.Context, j *Job) error {
	req := j.Request
	m.update(j, func(j *Job) { j.Current = fmt.Sprintf("Listing %d events", req.Year) })
	season, err := m.Client.Season(ctx, req.Year)
	if err != nil {
		return err
	}
	// Named events may still be in progress, so list every event; otherwise only finished ones.
	events, err := m.Client.Events(ctx, season.ID, len(req.Events) == 0)
	if err != nil {
		return err
	}
	var picked []motogp.Event
	for _, e := range events {
		if e.Test {
			continue
		}
		if len(req.Events) > 0 && !slices.Contains(req.Events, strings.ToUpper(e.ShortName)) {
			continue
		}
		picked = append(picked, e)
	}
	if len(picked) == 0 {
		if len(req.Events) == 0 {
			m.logf(j, "No finished events in %d yet", req.Year)
			return nil
		}
		return errors.New("no matching events")
	}
	slices.SortFunc(picked, func(a, b motogp.Event) int { return strings.Compare(a.DateStart, b.DateStart) })

	// Plan every session first so progress has a real total.
	var tasks []task
	for _, e := range picked {
		m.update(j, func(j *Job) { j.Current = "Listing sessions for " + e.ShortName })
		if err := m.Store.UpsertEvent(ctx, store.Event{
			ID: e.ID, Year: req.Year, Code: e.ShortName, Name: e.Name, SponsoredName: e.SponsoredName,
			Circuit: e.Circuit.Name, Place: e.Circuit.Place, Country: e.Country.Name, DateStart: e.DateStart, DateEnd: e.DateEnd,
		}); err != nil {
			return err
		}
		cats, err := m.Client.Categories(ctx, e.ID)
		if err != nil {
			return err
		}
		for _, class := range req.Classes {
			var cat *motogp.Category
			for i := range cats {
				if strings.EqualFold(motogp.CleanClass(cats[i].Name), class) {
					cat = &cats[i]
				}
			}
			if cat == nil {
				m.logf(j, "%s: no %s class at this event", e.ShortName, class)
				continue
			}
			sessions, err := m.Client.Sessions(ctx, e.ID, cat.ID)
			if err != nil {
				return err
			}
			slices.SortFunc(sessions, func(a, b motogp.Session) int { return strings.Compare(a.Date, b.Date) })
			for _, s := range sessions {
				if s.Status != "FINISHED" {
					continue
				}
				tasks = append(tasks, task{event: e, class: motogp.CleanClass(cat.Name), session: s})
			}
		}
	}
	m.update(j, func(j *Job) { j.Total = len(tasks) })
	m.logf(j, "%d finished sessions across %d events", len(tasks), len(picked))

	for _, t := range tasks {
		if err := ctx.Err(); err != nil {
			return err
		}
		label := fmt.Sprintf("%d %s %s %s", req.Year, t.event.ShortName, t.class, t.session.Key())
		m.update(j, func(j *Job) { j.Current = label })
		synced, err := m.syncSession(ctx, req, t)
		switch {
		case errors.Is(err, context.Canceled):
			return err
		case err != nil:
			m.logf(j, "%s: %v", label, err)
			m.update(j, func(j *Job) { j.Errors++ })
		case synced != "":
			m.logf(j, "%s: %s", label, synced)
			m.update(j, func(j *Job) { j.Synced++ })
		default:
			m.update(j, func(j *Job) { j.Skipped++ })
		}
		m.update(j, func(j *Job) { j.Done++ })
	}
	return nil
}

// RawDir is where a session's original downloads are kept.
func (m *Manager) RawDir(year int, code, class, key string) string {
	return filepath.Join(m.DataDir, "raw", strconv.Itoa(year), code, strings.ToLower(class), key)
}

// syncSession stores one session. It returns a short summary when something was
// downloaded, or "" when the stored copy was already complete.
func (m *Manager) syncSession(ctx context.Context, req Request, t task) (string, error) {
	s := t.session
	pdfURL := s.AnalysisURL()
	st, err := m.Store.SessionState(ctx, s.ID)
	if err != nil {
		return "", err
	}
	if !req.Force && st.Synced && (st.HasAnalysis || pdfURL == "") {
		return "", nil
	}
	dir := m.RawDir(req.Year, t.event.ShortName, t.class, s.Key())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	cls, raw, err := m.Client.Classification(ctx, s.ID)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "classification.json"), raw, 0o644); err != nil {
		return "", err
	}
	results := convertResults(cls)

	var laps []analysis.Lap
	if pdfURL != "" {
		body, err := m.Client.Get(ctx, pdfURL)
		if err != nil {
			return "", fmt.Errorf("download Analysis PDF: %w", err)
		}
		pdfPath := filepath.Join(dir, "analysis.pdf")
		if err := os.WriteFile(pdfPath, body, 0o644); err != nil {
			return "", err
		}
		if laps, err = analysis.ParseFile(pdfPath); err != nil {
			return "", fmt.Errorf("parse Analysis PDF: %w", err)
		}
	}
	var mismatches []string
	if pdfURL != "" {
		mismatches = CheckLaps(results, laps)
	}
	meta := store.Session{
		ID: s.ID, EventID: t.event.ID, Class: t.class, Key: s.Key(), Type: s.Type, Number: s.Number,
		Date: s.Date, Status: s.Status, Condition: s.Condition, AnalysisURL: pdfURL,
		HasAnalysis: pdfURL != "", Mismatches: mismatches,
	}
	if err := m.Store.SaveSession(ctx, meta, results, laps); err != nil {
		return "", err
	}
	summary := fmt.Sprintf("%d riders, %d laps", len(results), len(laps))
	if pdfURL == "" {
		summary += " (no Analysis PDF yet; will retry next sync)"
	}
	if len(mismatches) > 0 {
		summary += "; lap count differs for " + strings.Join(mismatches, ", ")
	}
	return summary, nil
}

func convertResults(c motogp.Classification) []store.Result {
	var out []store.Result
	for _, r := range c.Classification {
		res := store.Result{
			RiderNumber: r.Rider.Number, RiderName: r.Rider.FullName, Country: r.Rider.Country.ISO,
			Team: r.Team.Name, Constructor: r.Constructor.Name, Position: r.Position, Status: r.Status,
			TotalLaps: r.TotalLaps, Time: r.Time, GapFirst: r.Gap.First, Points: r.Points,
		}
		if r.BestLap != nil {
			res.BestLap = r.BestLap.Time
		}
		out = append(out, res)
	}
	return out
}

// CheckLaps compares parsed lap counts with the official classification and
// returns the riders that differ. Riders listed with zero laps are skipped,
// because the API reports 0 for some warm-up sessions. Call it only when an
// Analysis PDF was parsed.
func CheckLaps(results []store.Result, laps []analysis.Lap) []string {
	counts := map[int]int{}
	for _, l := range laps {
		counts[l.RiderNumber]++
	}
	var bad []string
	for _, r := range results {
		if r.TotalLaps != nil && *r.TotalLaps > 0 && counts[r.RiderNumber] != *r.TotalLaps {
			bad = append(bad, r.RiderName)
		}
	}
	return bad
}

// Reparse re-reads saved PDFs for sessions parsed by an older parser version.
func (m *Manager) Reparse(ctx context.Context) (int, error) {
	refs, err := m.Store.StaleSessions(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range refs {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		pdfPath := filepath.Join(m.RawDir(r.Year, r.Code, r.Class, r.Key), "analysis.pdf")
		laps, err := analysis.ParseFile(pdfPath)
		if err != nil {
			m.Log.Warn("reparse", "session", r.ID, "err", err)
			continue
		}
		results, err := m.Store.Results(ctx, r.ID)
		if err != nil {
			return n, err
		}
		if err := m.Store.ReplaceLaps(ctx, r.ID, laps, CheckLaps(results, laps)); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// AutoSync syncs the current season every interval.
func (m *Manager) AutoSync(ctx context.Context, every time.Duration, classes []string) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		// The API flags next season as current months before it starts, so use the calendar year.
		if _, err := m.Submit(Request{Year: time.Now().Year(), Classes: classes}); err != nil {
			m.Log.Warn("auto sync", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
