package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/lancewilhelm/motogp-timing/internal/motogp"
	"github.com/lancewilhelm/motogp-timing/internal/server"
	"github.com/lancewilhelm/motogp-timing/internal/store"
	"github.com/lancewilhelm/motogp-timing/internal/syncer"
	"github.com/lancewilhelm/motogp-timing/internal/web"
)

var version = "dev"

func main() {
	cmd, args := "serve", os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = runServe(args)
	case "sync":
		err = runSync(args)
	case "reparse":
		err = runReparse(args)
	case "healthcheck":
		err = runHealthcheck(args)
	case "version":
		fmt.Println(version)
	case "help", "-h", "--help":
		usage()
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`motogp-timing: MotoGP lap and sector timing dashboard

Usage:
  motogp-timing [serve] [--bind 0.0.0.0:8787] [--data ./data]
  motogp-timing sync --year 2026 [--class MotoGP,Moto2] [--event VAL,POR] [--force] [--data ./data]
  motogp-timing reparse [--data ./data]
  motogp-timing healthcheck [--url http://127.0.0.1:8787/api/health]
  motogp-timing version

Environment variables:
  MOTOGP_TIMING_BIND               Bind address (default 0.0.0.0:8787)
  MOTOGP_TIMING_DATA_DIR           SQLite database and raw downloads (default ./data)
  MOTOGP_TIMING_AUTO_SYNC          Sync the current season on this interval, e.g. 12h (default off)
  MOTOGP_TIMING_AUTO_SYNC_CLASSES  Classes for the automatic sync (default MotoGP)
  MOTOGP_TIMING_LOG_LEVEL          debug, info, warn or error (default info)
`)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func logger() *slog.Logger {
	var level slog.Level
	level.UnmarshalText([]byte(envOr("MOTOGP_TIMING_LOG_LEVEL", "info")))
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func open(dataDir string, log *slog.Logger) (*store.Store, *syncer.Manager, *motogp.Client, error) {
	st, err := store.Open(dataDir)
	if err != nil {
		return nil, nil, nil, err
	}
	client := motogp.New()
	client.UserAgent = "motogp-timing/" + version
	return st, syncer.NewManager(st, client, dataDir, log), client, nil
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	bind := fs.String("bind", envOr("MOTOGP_TIMING_BIND", "0.0.0.0:8787"), "listen address")
	dataDir := fs.String("data", envOr("MOTOGP_TIMING_DATA_DIR", "./data"), "data directory")
	fs.Parse(args)
	log := logger()

	st, mgr, client, err := open(*dataDir, log)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go mgr.Run(ctx)
	go func() {
		if n, err := mgr.Reparse(ctx); err != nil {
			log.Warn("reparse", "err", err)
		} else if n > 0 {
			log.Info("reparsed saved PDFs with the current parser", "sessions", n)
		}
	}()
	if every := os.Getenv("MOTOGP_TIMING_AUTO_SYNC"); every != "" && every != "off" {
		d, err := time.ParseDuration(every)
		if err != nil || d < 10*time.Minute {
			return fmt.Errorf("MOTOGP_TIMING_AUTO_SYNC must be a duration of at least 10m, like 12h")
		}
		classes := splitList(envOr("MOTOGP_TIMING_AUTO_SYNC_CLASSES", "MotoGP"))
		log.Info("automatic sync on", "every", d, "classes", classes)
		go mgr.AutoSync(ctx, d, classes)
	}

	srv := &http.Server{
		Addr: *bind,
		Handler: (&server.Server{
			Store: st, Sync: mgr, Client: client, Static: web.Static(), Version: version, Log: log,
		}).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("listening", "addr", *bind, "data", *dataDir, "version", version)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shut)
}

func runSync(args []string) error {
	fs := flag.NewFlagSet("sync", flag.ExitOnError)
	year := fs.Int("year", time.Now().Year(), "season")
	classes := fs.String("class", "MotoGP", "comma-separated classes")
	events := fs.String("event", "", "comma-separated event codes (default: every finished event)")
	force := fs.Bool("force", false, "download sessions again even if stored")
	dataDir := fs.String("data", envOr("MOTOGP_TIMING_DATA_DIR", "./data"), "data directory")
	fs.Parse(args)
	log := logger()
	st, mgr, _, err := open(*dataDir, log)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go mgr.Run(ctx)
	job, err := mgr.Submit(syncer.Request{Year: *year, Classes: splitList(*classes), Events: splitList(*events), Force: *force})
	if err != nil {
		return err
	}
	printed := 0
	for {
		time.Sleep(500 * time.Millisecond)
		for _, j := range mgr.Jobs() {
			if j.ID != job.ID {
				continue
			}
			for ; printed < len(j.Log); printed++ {
				fmt.Println(j.Log[printed])
			}
			switch j.State {
			case syncer.Done:
				return nil
			case syncer.Failed:
				return errors.New(j.Error)
			case syncer.Cancelled:
				return context.Canceled
			}
		}
	}
}

func runReparse(args []string) error {
	fs := flag.NewFlagSet("reparse", flag.ExitOnError)
	dataDir := fs.String("data", envOr("MOTOGP_TIMING_DATA_DIR", "./data"), "data directory")
	fs.Parse(args)
	st, mgr, _, err := open(*dataDir, logger())
	if err != nil {
		return err
	}
	defer st.Close()
	if _, err := st.DB.Exec(`UPDATE sessions SET parser_version = 0`); err != nil {
		return err
	}
	n, err := mgr.Reparse(context.Background())
	fmt.Printf("reparsed %d sessions\n", n)
	return err
}

func runHealthcheck(args []string) error {
	fs := flag.NewFlagSet("healthcheck", flag.ExitOnError)
	port := "8787"
	if _, p, err := net.SplitHostPort(os.Getenv("MOTOGP_TIMING_BIND")); err == nil && p != "" {
		port = p
	}
	url := fs.String("url", "http://127.0.0.1:"+port+"/api/health", "health endpoint")
	fs.Parse(args)
	c := &http.Client{Timeout: 4 * time.Second}
	resp, err := c.Get(*url)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health check returned HTTP %d", resp.StatusCode)
	}
	return nil
}
