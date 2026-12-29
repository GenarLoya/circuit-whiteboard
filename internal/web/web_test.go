package web

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"circuitwb/internal/config"
	"circuitwb/internal/server"
)

func newApp(t *testing.T) *server.App {
	t.Helper()
	app, err := server.New(context.Background(), config.Config{DataDir: t.TempDir()}, slog.New(slog.NewTextHandler(io.Discard, nil)), Mount)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.DB.Close() })
	return app
}

// Editing a custom type in the form must not lose its footprint.
func TestFormKeepsFootprint(t *testing.T) {
	app := newApp(t)
	builtin, _ := app.Lib.Get("resistor")
	def := *builtin
	def.ID = "my-resistor"
	raw, _ := json.Marshal(def)
	if _, err := app.Lib.Import(context.Background(), raw, false); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	app.Mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/components/my-resistor/edit", nil))
	m := regexp.MustCompile(`name="footprint" value="([^"]*)"`).FindStringSubmatch(rec.Body.String())
	if rec.Code != 200 || m == nil || m[1] == "" {
		t.Fatalf("form (%d) has no footprint field", rec.Code)
	}
	form := url.Values{"editing": {def.ID}, "id": {def.ID}, "name": {"Renamed"}, "category": {"passive"}, "prefix": {"R"},
		"footprint": {html.UnescapeString(m[1])}, "pin_id": {"1", "2"}, "pin_side": {"l", "r"}, "pin_role": {"passive", "passive"}}
	r := httptest.NewRequest(http.MethodPost, "/components/save", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	app.Mux.ServeHTTP(rec, r)
	got, _ := app.Lib.Get(def.ID)
	if got.Name != "Renamed" {
		t.Fatalf("not saved: %s", rec.Body)
	}
	if !reflect.DeepEqual(got.Footprint, def.Footprint) {
		t.Fatalf("footprint = %+v, want %+v", got.Footprint, def.Footprint)
	}
}
