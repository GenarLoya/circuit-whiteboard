package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"circuitwb/internal/config"
)

func TestBaseURL(t *testing.T) {
	req := func(host string, hdr map[string]string) *http.Request {
		r := httptest.NewRequest("GET", "http://"+host+"/", nil)
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		return r
	}
	fwd := map[string]string{"X-Forwarded-Host": "circuits.example.com", "X-Forwarded-Proto": "https"}
	cases := []struct {
		name string
		cfg  config.Config
		r    *http.Request
		want string
	}{
		{"public url wins", config.Config{PublicURL: "https://pub.example.com", TrustProxy: true}, req("localhost:8080", fwd), "https://pub.example.com"},
		{"trusted proxy headers", config.Config{TrustProxy: true}, req("circuitwb:8080", fwd), "https://circuits.example.com"},
		{"untrusted proxy headers ignored", config.Config{}, req("localhost:8080", fwd), "http://localhost:8080"},
		{"plain host", config.Config{}, req("192.168.1.20:8080", nil), "http://192.168.1.20:8080"},
	}
	for _, tc := range cases {
		a := &App{Cfg: tc.cfg}
		if got := a.BaseURL(tc.r); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
	a := &App{Cfg: config.Config{Addr: ":8080"}}
	if got := a.FallbackBaseURL(); got != "http://localhost:8080" {
		t.Errorf("fallback %q", got)
	}
}
