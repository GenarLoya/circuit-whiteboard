// Package server wires every component into one HTTP handler and runs it
// with graceful shutdown.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"circuitwb/internal/api"
	"circuitwb/internal/config"
	"circuitwb/internal/db"
	"circuitwb/internal/library"
	"circuitwb/internal/realtime"
	"circuitwb/internal/workspace"
)

// Version is set at build time with -ldflags "-X circuitwb/internal/server.Version=...".
var Version = "dev"

// App holds the running service.
type App struct {
	Cfg      config.Config
	Log      *slog.Logger
	DB       *db.DB
	Lib      *library.Store
	WS       *workspace.Service
	Hub      *realtime.Hub
	Presence *realtime.Presence
	RT       *realtime.Server
	Mux      *http.ServeMux
}

// Mounter adds routes for an optional subsystem (web UI, MCP).
type Mounter func(app *App, mux *http.ServeMux)

// New opens the database and builds the application.
func New(ctx context.Context, cfg config.Config, log *slog.Logger, mounts ...Mounter) (*App, error) {
	d, err := db.Open(ctx, cfg.DataDir)
	if err != nil {
		return nil, err
	}
	lib, err := library.NewStore(ctx, d.DB)
	if err != nil {
		d.Close()
		return nil, err
	}
	hub := realtime.NewHub()
	svc := workspace.NewService(d.DB, lib, hub)
	lib.SetUsage(svc)
	pres := realtime.NewPresence(hub)
	app := &App{Cfg: cfg, Log: log, DB: d, Lib: lib, WS: svc, Hub: hub, Presence: pres,
		RT: &realtime.Server{Hub: hub, Presence: pres, WS: svc, Log: log}, Mux: http.NewServeMux()}

	mux := app.Mux
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := d.Ready(ctx); err != nil {
			http.Error(w, "database not ready", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ready\n"))
	})
	(&api.API{WS: svc, Lib: lib, BaseURL: app.BaseURL, OnAgentActivity: pres.TouchAgent}).Register(mux)
	mux.HandleFunc("GET /whiteboard/{uuid}/events", app.RT.Events)
	mux.HandleFunc("POST /whiteboard/{uuid}/presence", app.RT.PresenceUpdate)
	for _, m := range mounts {
		m(app, mux)
	}
	return app, nil
}

// BaseURL returns the public base URL for share links: the configured
// public URL, else derived from the request (honoring X-Forwarded-* when
// trusted).
func (a *App) BaseURL(r *http.Request) string {
	if a.Cfg.PublicURL != "" {
		return a.Cfg.PublicURL
	}
	if r == nil {
		return a.FallbackBaseURL()
	}
	scheme, host := "http", r.Host
	if r.TLS != nil {
		scheme = "https"
	}
	if a.Cfg.TrustProxy {
		if v := firstHeader(r, "X-Forwarded-Proto"); v == "http" || v == "https" {
			scheme = v
		}
		if v := firstHeader(r, "X-Forwarded-Host"); v != "" {
			host = v
		}
	}
	if host == "" {
		return a.FallbackBaseURL()
	}
	return scheme + "://" + host
}

// FallbackBaseURL is used when no request is available (e.g. MCP tool
// results): the public URL, else http://localhost:<port>.
func (a *App) FallbackBaseURL() string {
	if a.Cfg.PublicURL != "" {
		return a.Cfg.PublicURL
	}
	host, port, _ := net.SplitHostPort(a.Cfg.Addr)
	if host == "" || host == "0.0.0.0" || host == "::" || host == "127.0.0.1" {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func firstHeader(r *http.Request, k string) string {
	v, _, _ := strings.Cut(r.Header.Get(k), ",")
	return strings.TrimSpace(v)
}

// Handler returns the root handler with logging and panic recovery.
func (a *App) Handler() http.Handler {
	return a.logRequests(a.Mux)
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) WriteHeader(s int) { w.status = s; w.ResponseWriter.WriteHeader(s) }
func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (a *App) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		defer func() {
			if p := recover(); p != nil {
				a.Log.Error("panic", "err", fmt.Sprint(p), "stack", string(debug.Stack()), "path", r.URL.Path)
				if sw.status == 0 {
					http.Error(sw, "internal error", http.StatusInternalServerError)
				}
			}
			lvl := slog.LevelInfo
			if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" || strings.HasPrefix(r.URL.Path, "/static/") ||
				strings.HasSuffix(r.URL.Path, "/presence") {
				lvl = slog.LevelDebug
			}
			a.Log.Log(r.Context(), lvl, "request", "method", r.Method, "path", r.URL.Path, "status", sw.status,
				"bytes", sw.bytes, "duration_ms", float64(time.Since(start).Microseconds())/1000, "remote", r.RemoteAddr)
		}()
		next.ServeHTTP(sw, r)
	})
}

// Run serves until ctx is cancelled, then shuts down gracefully within 10s:
// stop accepting, close event streams, finish in-flight requests, close the DB.
func (a *App) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.Cfg.Addr)
	if err != nil {
		a.DB.Close()
		return err
	}
	srv := &http.Server{
		Handler:           a.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: event streams are long-lived; other handlers are short.
	}
	janitorCtx, stopJanitor := context.WithCancel(context.Background())
	go a.RT.RunJanitor(janitorCtx)
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	a.Log.Info("listening", "addr", ln.Addr().String(), "data_dir", a.Cfg.DataDir, "public_url", a.FallbackBaseURL(), "version", Version)

	select {
	case err = <-errc:
	case <-ctx.Done():
		a.Log.Info("shutting down")
		a.Hub.Close() // SSE handlers return so Shutdown does not wait on them
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err = srv.Shutdown(sctx)
		cancel()
	}
	stopJanitor()
	if cerr := a.DB.Close(); err == nil {
		err = cerr
	}
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}
