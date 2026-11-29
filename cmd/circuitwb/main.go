// Command circuitwb is the circuit whiteboard service.
//
//	circuitwb serve        run the web UI, REST API, SSE and MCP server
//	circuitwb mcp-stdio    MCP over stdio, proxied to a running server
//	circuitwb healthcheck  exit 0 if the local server is ready (Docker HEALTHCHECK)
//	circuitwb version
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"circuitwb/internal/config"
	"circuitwb/internal/mcpserver"
	"circuitwb/internal/server"
	"circuitwb/internal/web"
)

const usage = `usage: circuitwb <command> [flags]

commands:
  serve        run the whiteboard server (web UI, REST API, live updates, MCP at /mcp)
  mcp-stdio    run an MCP server on stdin/stdout that proxies to a running server
               (--server http://localhost:8080)
  healthcheck  check that the local server is ready; exit status 0 or 1
  version      print the version

serve flags (each also settable by env var or .env, flags win):
  --addr        CIRCUITWB_ADDR        listen address (default 127.0.0.1:8080)
  --data        CIRCUITWB_DATA_DIR    data directory (default ./.data)
  --public-url  CIRCUITWB_PUBLIC_URL  public base URL for share links
  --log-level   CIRCUITWB_LOG_LEVEL   debug|info|warn|error (default info)
  --trust-proxy CIRCUITWB_TRUST_PROXY honor X-Forwarded-* headers (default false)
  --env-file    path of the .env file (default .env)
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "serve":
		err = serve(args)
	case "mcp-stdio":
		err = mcpserver.RunStdio(context.Background(), args)
	case "healthcheck":
		err = healthcheck(args)
	case "version", "--version":
		fmt.Println(server.Version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "circuitwb:", err)
		os.Exit(1)
	}
}

func serve(args []string) error {
	cfg, err := config.Load(args, nil)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	app, err := server.New(ctx, cfg, log, web.Mount, mcpserver.Mount)
	if err != nil {
		return err
	}
	return app.Run(ctx)
}

// healthcheck requests /readyz on the configured listen address.
func healthcheck(args []string) error {
	cfg, err := config.Load(args, nil)
	if err != nil {
		return err
	}
	host, port, _ := net.SplitHostPort(cfg.Addr)
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + net.JoinHostPort(host, port) + "/readyz")
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("not ready: %s", resp.Status)
	}
	return nil
}
