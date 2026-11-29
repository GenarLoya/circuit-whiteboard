// Package config loads service configuration from command-line flags, the
// process environment and an optional .env file, in that order of precedence.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// Environment variable names.
const (
	EnvAddr       = "CIRCUITWB_ADDR"
	EnvDataDir    = "CIRCUITWB_DATA_DIR"
	EnvPublicURL  = "CIRCUITWB_PUBLIC_URL"
	EnvLogLevel   = "CIRCUITWB_LOG_LEVEL"
	EnvTrustProxy = "CIRCUITWB_TRUST_PROXY"
)

// Defaults used when running the binary outside Docker. The Docker image
// overrides CIRCUITWB_ADDR, CIRCUITWB_DATA_DIR and CIRCUITWB_TRUST_PROXY.
const (
	DefaultAddr       = "127.0.0.1:8080"
	DefaultDataDir    = "./.data"
	DefaultLogLevel   = "info"
	DefaultTrustProxy = false
	DefaultEnvFile    = ".env"
)

// Config is the resolved service configuration.
type Config struct {
	Addr       string
	DataDir    string
	PublicURL  string // optional; no trailing slash
	LogLevel   slog.Level
	TrustProxy bool
	EnvFile    string
}

// Source abstracts the process environment so tests can supply their own.
type Source func(key string) (string, bool)

// Load resolves configuration from args (flags after the subcommand), the
// environment lookup and the .env file. It returns an error that names the
// offending variable or flag when a value is invalid.
func Load(args []string, lookupEnv Source) (Config, error) {
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	addr := fs.String("addr", "", "listen address (env "+EnvAddr+", default "+DefaultAddr+")")
	dataDir := fs.String("data", "", "data directory (env "+EnvDataDir+", default "+DefaultDataDir+")")
	publicURL := fs.String("public-url", "", "public base URL for share links (env "+EnvPublicURL+")")
	logLevel := fs.String("log-level", "", "debug|info|warn|error (env "+EnvLogLevel+", default "+DefaultLogLevel+")")
	trustProxy := fs.String("trust-proxy", "", "honor X-Forwarded-* headers (env "+EnvTrustProxy+")")
	envFile := fs.String("env-file", "", "path of the .env file (default "+DefaultEnvFile+")")
	if err := fs.Parse(args); err != nil {
		return Config{}, fmt.Errorf("flags: %w", err)
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

	cfg := Config{EnvFile: DefaultEnvFile}
	if set["env-file"] {
		cfg.EnvFile = *envFile
	}
	dotenv, err := ReadDotEnv(cfg.EnvFile)
	if err != nil {
		if !(errors.Is(err, os.ErrNotExist) && !set["env-file"]) {
			return Config{}, err
		}
		dotenv = map[string]string{}
	}

	resolve := func(flagName string, flagVal *string, envKey, def string) (string, string) {
		if set[flagName] {
			return *flagVal, "--" + flagName
		}
		if v, ok := lookupEnv(envKey); ok {
			return v, envKey
		}
		if v, ok := dotenv[envKey]; ok {
			return v, envKey + " (from " + cfg.EnvFile + ")"
		}
		return def, envKey
	}

	var src string
	cfg.Addr, src = resolve("addr", addr, EnvAddr, DefaultAddr)
	if _, port, err := net.SplitHostPort(cfg.Addr); err != nil || port == "" {
		return Config{}, fmt.Errorf("%s: invalid listen address %q (want host:port or :port)", src, cfg.Addr)
	}

	cfg.DataDir, src = resolve("data", dataDir, EnvDataDir, DefaultDataDir)
	if strings.TrimSpace(cfg.DataDir) == "" {
		return Config{}, fmt.Errorf("%s: data directory must not be empty", src)
	}

	cfg.PublicURL, src = resolve("public-url", publicURL, EnvPublicURL, "")
	if cfg.PublicURL != "" {
		u, err := url.Parse(cfg.PublicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return Config{}, fmt.Errorf("%s: invalid URL %q (want http(s)://host[:port][/path])", src, cfg.PublicURL)
		}
		cfg.PublicURL = strings.TrimRight(cfg.PublicURL, "/")
	}

	var lvl string
	lvl, src = resolve("log-level", logLevel, EnvLogLevel, DefaultLogLevel)
	if err := cfg.LogLevel.UnmarshalText([]byte(lvl)); err != nil {
		return Config{}, fmt.Errorf("%s: invalid log level %q (want debug, info, warn or error)", src, lvl)
	}

	var tp string
	tp, src = resolve("trust-proxy", trustProxy, EnvTrustProxy, strconv.FormatBool(DefaultTrustProxy))
	b, err := strconv.ParseBool(tp)
	if err != nil {
		return Config{}, fmt.Errorf("%s: invalid boolean %q", src, tp)
	}
	cfg.TrustProxy = b
	return cfg, nil
}
