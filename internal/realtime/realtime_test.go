package realtime

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"circuitwb/internal/db"
	"circuitwb/internal/library"
	"circuitwb/internal/model"
	"circuitwb/internal/workspace"
)

type env struct {
	hub  *Hub
	pres *Presence
	svc  *workspace.Service
	ws   string
	srv  *httptest.Server
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	d, err := db.OpenFile(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	lib, err := library.NewStore(ctx, d.DB)
	if err != nil {
		t.Fatal(err)
	}
	hub := NewHub()
	svc := workspace.NewService(d.DB, lib, hub)
	ws, err := svc.Create(ctx, "RT", "")
	if err != nil {
		t.Fatal(err)
	}
	pres := NewPresence(hub)
	s := &Server{Hub: hub, Presence: pres, WS: svc}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /whiteboard/{uuid}/events", s.Events)
	mux.HandleFunc("POST /whiteboard/{uuid}/presence", s.PresenceUpdate)
	srv := httptest.NewServer(mux)
	t.Cleanup(func() { hub.Close(); srv.Close() })
	return &env{hub, pres, svc, ws.ID, srv}
}

func (e *env) add(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if _, err := e.svc.Apply(context.Background(), e.ws, model.Actor{Name: "claude", Kind: model.ActorAgent}, nil,
			[]workspace.Op{{Op: workspace.OpAddComponent, Type: "led"}}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHubOrder(t *testing.T) {
	e := setup(t)
	a, b := e.hub.Subscribe(e.ws), e.hub.Subscribe(e.ws)
	e.add(t, 5)
	for _, s := range []*Sub{a, b} {
		for want := int64(1); want <= 5; want++ {
			ev := <-s.C
			if ev.Kind != EventOp || ev.Op.Revision != want {
				t.Fatalf("got %+v, want revision %d", ev, want)
			}
		}
	}
}

func TestSlowSubscriberDropped(t *testing.T) {
	e := setup(t)
	s := e.hub.Subscribe(e.ws)
	e.add(t, SubscriberBuffer+1)
	n := 0
	for range s.C {
		n++
	}
	if n != SubscriberBuffer {
		t.Fatalf("received %d before drop, want %d", n, SubscriberBuffer)
	}
}

type sseEvent struct{ id, event, data string }

func readEvents(t *testing.T, sc *bufio.Scanner, n int, kinds ...string) []sseEvent {
	t.Helper()
	var out []sseEvent
	var cur sseEvent
	for len(out) < n && sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if cur.event != "" && (len(kinds) == 0 || contains(kinds, cur.event)) {
				out = append(out, cur)
			}
			cur = sseEvent{}
		case strings.HasPrefix(line, "id: "):
			cur.id = line[4:]
		case strings.HasPrefix(line, "event: "):
			cur.event = line[7:]
		case strings.HasPrefix(line, "data: "):
			cur.data += line[6:]
		}
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func TestResumeFromLastEventID(t *testing.T) {
	e := setup(t)
	e.add(t, 24)
	req, _ := http.NewRequest("GET", e.srv.URL+"/whiteboard/"+e.ws+"/events?client=tab1&name=ana", nil)
	req.Header.Set("Last-Event-ID", "20")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("headers: %v", resp.Header)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	evs := readEvents(t, sc, 4, EventOp)
	for i, ev := range evs {
		if ev.id != strconv.Itoa(21+i) {
			t.Fatalf("event %d id %s", i, ev.id)
		}
	}
	// live event after replay, no duplicates
	go e.svc.Apply(context.Background(), e.ws, model.Actor{Name: "claude", Kind: model.ActorAgent}, nil,
		[]workspace.Op{{Op: workspace.OpAddComponent, Type: "led"}})
	evs = readEvents(t, sc, 1, EventOp)
	var op model.Operation
	json.Unmarshal([]byte(evs[0].data), &op)
	if evs[0].id != "25" || op.Revision != 25 || op.Actor.Kind != model.ActorAgent || op.Changes[0].Component == nil {
		t.Fatalf("live event %+v", evs[0])
	}
}

func TestResyncWhenAhead(t *testing.T) {
	e := setup(t)
	e.add(t, 2)
	resp, err := http.Get(e.srv.URL + "/whiteboard/" + e.ws + "/events?since=99")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	evs := readEvents(t, bufio.NewScanner(resp.Body), 1, "resync")
	if len(evs) != 1 || evs[0].data != "2" {
		t.Fatalf("want resync to 2, got %+v", evs)
	}
}

func TestUnknownWorkspace(t *testing.T) {
	e := setup(t)
	resp, _ := http.Get(e.srv.URL + "/whiteboard/" + workspace.NewUUID() + "/events")
	if resp.StatusCode != 404 {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestPresence(t *testing.T) {
	e := setup(t)
	watch := e.hub.Subscribe(e.ws)
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/whiteboard/"+e.ws+"/events?client=tab1&name=ana", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	waitPresence(t, watch, func(ps []Participant) bool { return len(ps) == 1 && ps[0].Name == "ana" && ps[0].Kind == "human" })

	// agent presence with expiry
	now := time.Now()
	e.pres.now = func() time.Time { return now }
	e.pres.TouchAgent(e.ws, "claude-code")
	waitPresence(t, watch, func(ps []Participant) bool { return len(ps) == 2 && ps[1].Kind == "agent" })
	e.pres.now = func() time.Time { return now.Add(AgentPresenceTTL + time.Second) }
	e.pres.Expire()
	waitPresence(t, watch, func(ps []Participant) bool { return len(ps) == 1 })

	// cursor broadcast and throttle
	if !e.pres.Cursor(e.ws, CursorUpdate{ID: "tab1", Cursor: &model.Point{X: 1, Y: 2}}) {
		t.Fatal("first cursor update dropped")
	}
	if e.pres.Cursor(e.ws, CursorUpdate{ID: "tab1", Cursor: &model.Point{X: 3, Y: 4}}) {
		t.Fatal("second cursor update within 100ms should be throttled")
	}

	// leave on disconnect
	cancel()
	resp.Body.Close()
	waitPresence(t, watch, func(ps []Participant) bool { return len(ps) == 0 })
}

func waitPresence(t *testing.T, s *Sub, ok func([]Participant) bool) {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case ev := <-s.C:
			if ev.Kind == EventPresence && ok(ev.Participants) {
				return
			}
		case <-timeout:
			t.Fatal("presence condition not reached")
		}
	}
}
