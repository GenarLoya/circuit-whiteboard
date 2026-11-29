package realtime

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"circuitwb/internal/model"
	"circuitwb/internal/workspace"
)

// Heartbeat is the interval of SSE comment pings (keeps proxies from timing out).
var Heartbeat = 20 * time.Second

// Workspaces is the subset of the workspace service the SSE handler needs.
type Workspaces interface {
	Get(ctx context.Context, id string) (*model.Snapshot, error)
	OperationsSince(ctx context.Context, id string, since int64, limit int) ([]model.Operation, error)
}

// Server serves the event stream and presence endpoints.
type Server struct {
	Hub      *Hub
	Presence *Presence
	WS       Workspaces
	Log      *slog.Logger
}

// Events handles GET /whiteboard/{uuid}/events.
//
// Resume point: the Last-Event-ID header (set automatically by EventSource on
// reconnect), else the "since" query parameter, else the current revision.
// Query "client" and "name" register the viewer in presence.
func (s *Server) Events(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("uuid")
	ctx := r.Context()
	snap, err := s.WS.Get(ctx, id)
	if err != nil {
		if workspace.IsNotFound(err) {
			http.Error(w, "workspace not found", http.StatusNotFound)
			return
		}
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	since := snap.Revision
	if v := r.Header.Get("Last-Event-ID"); v != "" {
		since, err = strconv.ParseInt(v, 10, 64)
	} else if v := r.URL.Query().Get("since"); v != "" {
		since, err = strconv.ParseInt(v, 10, 64)
	}
	if err != nil || since < 0 {
		http.Error(w, "invalid resume revision", http.StatusBadRequest)
		return
	}

	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{}) // long-lived: no write timeout
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// Subscribe before replaying so nothing committed in between is missed.
	sub := s.Hub.Subscribe(id)
	if sub == nil { // shutting down
		return
	}
	defer s.Hub.Unsubscribe(sub)

	client := strings.TrimSpace(r.URL.Query().Get("client"))
	if client != "" && len(client) <= 64 {
		s.Presence.JoinHuman(id, client, r.URL.Query().Get("name"))
		defer s.Presence.LeaveHuman(id, client)
	}

	send := func(event, data string, rev int64) error {
		var b strings.Builder
		if rev > 0 {
			fmt.Fprintf(&b, "id: %d\n", rev)
		}
		fmt.Fprintf(&b, "event: %s\n", event)
		for _, line := range strings.Split(data, "\n") {
			fmt.Fprintf(&b, "data: %s\n", line)
		}
		b.WriteString("\n")
		if _, err := w.Write([]byte(b.String())); err != nil {
			return err
		}
		return rc.Flush()
	}
	sendJSON := func(event string, v any, rev int64) error {
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return send(event, string(data), rev)
	}

	if _, err := w.Write([]byte("retry: 2000\n\n")); err != nil {
		return
	}
	if err := sendJSON("hello", map[string]any{"revision": snap.Revision, "resumeFrom": since}, 0); err != nil {
		return
	}

	last := since
	if since > snap.Revision {
		// client knows a future we do not (e.g. data reset): ask it to reload
		_ = send("resync", strconv.FormatInt(snap.Revision, 10), 0)
		last = snap.Revision
	} else if since < snap.Revision {
		ops, err := s.WS.OperationsSince(ctx, id, since, 0)
		if err != nil {
			_ = send("resync", strconv.FormatInt(snap.Revision, 10), 0)
			return
		}
		for i := range ops {
			if err := sendJSON(EventOp, &ops[i], ops[i].Revision); err != nil {
				return
			}
			last = ops[i].Revision
		}
		_ = send("revision", strconv.FormatInt(last, 10), 0)
	}
	if err := sendJSON(EventPresence, s.Presence.List(id), 0); err != nil {
		return
	}

	tick := time.NewTicker(Heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			if rc.Flush() != nil {
				return
			}
		case ev, ok := <-sub.C:
			if !ok {
				return // dropped (slow) or server shutting down: client reconnects
			}
			var err error
			switch ev.Kind {
			case EventOp:
				if ev.Op.Revision <= last {
					continue // already replayed
				}
				if err = sendJSON(EventOp, ev.Op, ev.Op.Revision); err == nil {
					last = ev.Op.Revision
					err = send("revision", strconv.FormatInt(last, 10), 0)
				}
			case EventPresence:
				err = sendJSON(EventPresence, ev.Participants, 0)
			case EventCursor:
				if ev.Cursor.ID == client {
					continue
				}
				err = sendJSON(EventCursor, ev.Cursor, 0)
			case EventDeleted:
				_ = send(EventDeleted, id, 0)
				return
			}
			if err != nil {
				return
			}
		}
	}
}

// PresenceUpdate handles POST /whiteboard/{uuid}/presence
// with ?client=<id> and body {"cursor": {"x":..,"y":..}, "selection": ["c..."]}.
func (s *Server) PresenceUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("uuid")
	var body CursorUpdate
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	body.ID = r.URL.Query().Get("client")
	if body.ID == "" {
		http.Error(w, "client query parameter required", http.StatusBadRequest)
		return
	}
	if len(body.Selection) > 100 {
		body.Selection = body.Selection[:100]
	}
	s.Presence.Cursor(id, body)
	w.WriteHeader(http.StatusNoContent)
}

// RunJanitor expires idle agents until ctx is done.
func (s *Server) RunJanitor(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Presence.Expire()
		}
	}
}
