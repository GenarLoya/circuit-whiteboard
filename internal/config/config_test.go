package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func env(m map[string]string) Source {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func writeEnv(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDefaults(t *testing.T) {
	t.Chdir(t.TempDir()) // no .env here
	cfg, err := Load(nil, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != DefaultAddr || cfg.DataDir != "./.data" || cfg.PublicURL != "" ||
		cfg.LogLevel != slog.LevelInfo || cfg.TrustProxy {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestPrecedence(t *testing.T) {
	p := writeEnv(t, "CIRCUITWB_ADDR=127.0.0.1:9000\nCIRCUITWB_LOG_LEVEL=info\nCIRCUITWB_DATA_DIR=/from/dotenv\n")
	tests := []struct {
		name string
		args []string
		env  map[string]string
		want func(Config) bool
	}{
		{"value from .env", []string{"--env-file", p}, nil,
			func(c Config) bool { return c.Addr == "127.0.0.1:9000" && c.DataDir == "/from/dotenv" }},
		{"env overrides .env", []string{"--env-file", p}, map[string]string{EnvLogLevel: "debug"},
			func(c Config) bool { return c.LogLevel == slog.LevelDebug }},
		{"flag overrides env", []string{"--env-file", p, "--addr", ":7000"}, map[string]string{EnvAddr: ":9090"},
			func(c Config) bool { return c.Addr == ":7000" }},
		{"env custom port", []string{"--env-file", p}, map[string]string{EnvAddr: ":9090"},
			func(c Config) bool { return c.Addr == ":9090" }},
		{"public url trimmed", []string{"--env-file", p}, map[string]string{EnvPublicURL: "https://circuits.example.com/"},
			func(c Config) bool { return c.PublicURL == "https://circuits.example.com" }},
		{"trust proxy", []string{"--env-file", p}, map[string]string{EnvTrustProxy: "true"},
			func(c Config) bool { return c.TrustProxy }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Load(tc.args, env(tc.env))
			if err != nil {
				t.Fatal(err)
			}
			if !tc.want(cfg) {
				t.Fatalf("unexpected config %+v", cfg)
			}
		})
	}
}

func TestInvalid(t *testing.T) {
	t.Chdir(t.TempDir())
	tests := []struct {
		env     map[string]string
		args    []string
		mention string
	}{
		{map[string]string{EnvPublicURL: "not a url"}, nil, EnvPublicURL},
		{map[string]string{EnvAddr: "nonsense"}, nil, EnvAddr},
		{map[string]string{EnvLogLevel: "loud"}, nil, EnvLogLevel},
		{map[string]string{EnvTrustProxy: "maybe"}, nil, EnvTrustProxy},
		{nil, []string{"--public-url", "ftp://x"}, "--public-url"},
		{nil, []string{"--env-file", "/does/not/exist"}, "/does/not/exist"},
	}
	for _, tc := range tests {
		_, err := Load(tc.args, env(tc.env))
		if err == nil || !strings.Contains(err.Error(), tc.mention) {
			t.Errorf("want error mentioning %q, got %v", tc.mention, err)
		}
	}
}

func TestMissingDefaultDotEnvIsFine(t *testing.T) {
	t.Chdir(t.TempDir())
	if _, err := Load(nil, env(nil)); err != nil {
		t.Fatalf("missing .env should not fail: %v", err)
	}
}

func TestDotEnvSyntax(t *testing.T) {
	p := writeEnv(t, `# comment

export A=1
B = "two words"
C='single # not comment'
D=plain # trailing comment
E="line\nbreak"
`)
	m, err := ReadDotEnv(p)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"A": "1", "B": "two words", "C": "single # not comment", "D": "plain", "E": "line\nbreak"}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %q, want %q", k, m[k], v)
		}
	}
}

func TestDotEnvMalformed(t *testing.T) {
	p := writeEnv(t, "A=1\nthis is not valid\n")
	_, err := ReadDotEnv(p)
	if err == nil || !strings.Contains(err.Error(), p+":2") {
		t.Fatalf("want error naming file and line 2, got %v", err)
	}
	p = writeEnv(t, "A=\"unterminated\n")
	if _, err := ReadDotEnv(p); err == nil || !strings.Contains(err.Error(), ":1") {
		t.Fatalf("want unterminated error on line 1, got %v", err)
	}
	// Malformed default .env also fails Load.
	dir := t.TempDir()
	t.Chdir(dir)
	os.WriteFile(".env", []byte("oops\n"), 0o600)
	if _, err := Load(nil, env(nil)); err == nil || !strings.Contains(err.Error(), ".env:1") {
		t.Fatalf("want Load error naming .env:1, got %v", err)
	}
}
