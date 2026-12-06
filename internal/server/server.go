// Package server serves the dashboard and its JSON API.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lancewilhelm/motogp-timing/internal/motogp"
	"github.com/lancewilhelm/motogp-timing/internal/store"
	"github.com/lancewilhelm/motogp-timing/internal/syncer"
)

type Server struct {
	Store   *store.Store
	Sync    *syncer.Manager
	Client  *motogp.Client
	Static  fs.FS
	Version string
	Log     *slog.Logger

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	at   time.Time
	data any
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/library", s.library)
	mux.HandleFunc("GET /api/events/{year}/{code}/{class}", s.event)
	mux.HandleFunc("GET /api/seasons", s.seasons)
	mux.HandleFunc("GET /api/catalog/{year}", s.catalog)
	mux.HandleFunc("GET /api/sync", s.jobs)
	mux.HandleFunc("POST /api/sync", s.submit)
	mux.HandleFunc("POST /api/sync/{id}/cancel", s.cancel)
	mux.Handle("GET /", s.static())
	return s.logRequests(mux)
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/sync" && r.URL.Path != "/api/health" {
			s.Log.Debug("http", "method", r.Method, "path", r.URL.Path, "dur", time.Since(start))
		}
	})
}

func (s *Server) static() http.Handler {
	files := http.FileServerFS(s.Static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=300")
		}
		files.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DB.PingContext(r.Context()); err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": s.Version})
}

func (s *Server) library(w http.ResponseWriter, r *http.Request) {
	lib, err := s.Store.Library(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if lib == nil {
		lib = []store.LibraryEntry{}
	}
	writeJSON(w, http.StatusOK, lib)
}

func (s *Server) event(w http.ResponseWriter, r *http.Request) {
	year, err := strconv.Atoi(r.PathValue("year"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("bad year"))
		return
	}
	d, err := s.Store.EventData(r.Context(), year, strings.ToUpper(r.PathValue("code")), r.PathValue("class"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// remember caches upstream lookups so browsing the Sync page stays light on the API.
func (s *Server) remember(key string, ttl time.Duration, load func(context.Context) (any, error), ctx context.Context) (any, error) {
	s.mu.Lock()
	if s.cache == nil {
		s.cache = map[string]cached{}
	}
	c, ok := s.cache[key]
	s.mu.Unlock()
	if ok && time.Since(c.at) < ttl {
		return c.data, nil
	}
	v, err := load(ctx)
	if err != nil {
		if ok {
			return c.data, nil
		}
		return nil, err
	}
	s.mu.Lock()
	s.cache[key] = cached{time.Now(), v}
	s.mu.Unlock()
	return v, nil
}

func (s *Server) seasons(w http.ResponseWriter, r *http.Request) {
	v, err := s.remember("seasons", 12*time.Hour, func(ctx context.Context) (any, error) {
		ss, err := s.Client.Seasons(ctx)
		if err != nil {
			return nil, err
		}
		var years []int
		for _, x := range ss {
			years = append(years, x.Year)
		}
		slices.SortFunc(years, func(a, b int) int { return b - a })
		return years, nil
	}, r.Context())
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

type catalogEvent struct {
	Code     string                       `json:"code"`
	Name     string                       `json:"name"`
	Circuit  string                       `json:"circuit"`
	Country  string                       `json:"country"`
	Start    string                       `json:"start"`
	End      string                       `json:"end"`
	Finished bool                         `json:"finished"`
	Started  bool                         `json:"started"`
	Local    map[string]store.ClassStatus `json:"local"`
}

func (s *Server) catalog(w http.ResponseWriter, r *http.Request) {
	year, err := strconv.Atoi(r.PathValue("year"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("bad year"))
		return
	}
	v, err := s.remember("catalog/"+strconv.Itoa(year), 10*time.Minute, func(ctx context.Context) (any, error) {
		season, err := s.Client.Season(ctx, year)
		if err != nil {
			return nil, err
		}
		all, err := s.Client.Events(ctx, season.ID, false)
		if err != nil {
			return nil, err
		}
		finished, err := s.Client.Events(ctx, season.ID, true)
		if err != nil {
			return nil, err
		}
		done := map[string]bool{}
		for _, e := range finished {
			done[e.ID] = true
		}
		today := time.Now().UTC().Format("2006-01-02")
		out := make([]catalogEvent, 0, len(all))
		for _, e := range all {
			if e.Test {
				continue
			}
			out = append(out, catalogEvent{
				Code: e.ShortName, Name: store.TitleCase(e.Name), Circuit: e.Circuit.Name, Country: e.Country.Name,
				Start: e.DateStart, End: e.DateEnd, Finished: done[e.ID], Started: e.DateStart <= today,
			})
		}
		slices.SortFunc(out, func(a, b catalogEvent) int { return strings.Compare(a.Start, b.Start) })
		return out, nil
	}, r.Context())
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	local, err := s.Store.LocalStatus(r.Context(), year)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	events := slices.Clone(v.([]catalogEvent))
	for i := range events {
		events[i].Local = local[events[i].Code]
	}
	writeJSON(w, http.StatusOK, map[string]any{"year": year, "events": events})
}

func (s *Server) jobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"jobs": s.Sync.Jobs()})
}

func (s *Server) submit(w http.ResponseWriter, r *http.Request) {
	// Requiring a JSON body keeps plain cross-site form posts from starting syncs.
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		writeErr(w, http.StatusUnsupportedMediaType, errors.New("send application/json"))
		return
	}
	var req syncer.Request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	job, err := s.Sync.Submit(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// Local status changes as the job runs; drop the cached catalog so the page sees fresh upstream state too.
	s.mu.Lock()
	delete(s.cache, "catalog/"+strconv.Itoa(req.Year))
	s.mu.Unlock()
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) cancel(w http.ResponseWriter, r *http.Request) {
	if !s.Sync.Cancel(r.PathValue("id")) {
		writeErr(w, http.StatusNotFound, errors.New("no running or queued job with that id"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
