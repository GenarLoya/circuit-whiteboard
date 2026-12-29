// Package api implements the JSON REST API under /api/v1.
package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"circuitwb/internal/breadboard"
	"circuitwb/internal/circuit"
	"circuitwb/internal/library"
	"circuitwb/internal/model"
	"circuitwb/internal/workspace"
)

// API serves /api/v1.
type API struct {
	WS  *workspace.Service
	Lib *library.Store
	// BaseURL returns the public base URL (no trailing slash) for share links.
	BaseURL func(r *http.Request) string
	// OnAgentActivity is called when a write is made by an agent actor.
	OnAgentActivity func(workspaceID, name string)
}

// Register adds the routes to mux.
func (a *API) Register(mux *http.ServeMux) {
	p := "/api/v1"
	mux.HandleFunc("GET "+p+"/workspaces", a.listWorkspaces)
	mux.HandleFunc("POST "+p+"/workspaces", a.createWorkspace)
	mux.HandleFunc("GET "+p+"/workspaces/{id}", a.getWorkspace)
	mux.HandleFunc("PATCH "+p+"/workspaces/{id}", a.renameWorkspace)
	mux.HandleFunc("DELETE "+p+"/workspaces/{id}", a.deleteWorkspace)
	mux.HandleFunc("POST "+p+"/workspaces/{id}/components", a.single(workspace.OpAddComponent, ""))
	mux.HandleFunc("PATCH "+p+"/workspaces/{id}/components/{cid}", a.single(workspace.OpUpdateComponent, "cid"))
	mux.HandleFunc("DELETE "+p+"/workspaces/{id}/components/{cid}", a.single(workspace.OpRemoveComponent, "cid"))
	mux.HandleFunc("POST "+p+"/workspaces/{id}/wires", a.single(workspace.OpAddWire, ""))
	mux.HandleFunc("PATCH "+p+"/workspaces/{id}/wires/{wid}", a.single(workspace.OpUpdateWire, "wid"))
	mux.HandleFunc("DELETE "+p+"/workspaces/{id}/wires/{wid}", a.single(workspace.OpRemoveWire, "wid"))
	mux.HandleFunc("POST "+p+"/workspaces/{id}/operations", a.batch)
	mux.HandleFunc("GET "+p+"/workspaces/{id}/operations", a.history)
	mux.HandleFunc("GET "+p+"/workspaces/{id}/netlist", a.netlist)
	mux.HandleFunc("GET "+p+"/workspaces/{id}/wiring-guide", a.guide)
	mux.HandleFunc("GET "+p+"/workspaces/{id}/checks", a.checks)

	mux.HandleFunc("GET "+p+"/workspaces/{id}/breadboard", a.breadboard)
	mux.HandleFunc("GET "+p+"/workspaces/{id}/breadboard/preview", a.previewPlacement)
	mux.HandleFunc("GET "+p+"/workspaces/{id}/cut-list", a.cutList)
	mux.HandleFunc("GET "+p+"/breadboards", a.boardKinds)

	mux.HandleFunc("GET "+p+"/library", a.listLibrary)
	mux.HandleFunc("POST "+p+"/library", a.createType)
	mux.HandleFunc("POST "+p+"/library/import", a.importType)
	mux.HandleFunc("GET "+p+"/library/{type}", a.getType)
	mux.HandleFunc("PUT "+p+"/library/{type}", a.updateType)
	mux.HandleFunc("DELETE "+p+"/library/{type}", a.deleteType)
	mux.HandleFunc("GET "+p+"/library/{type}/export", a.exportType)
	mux.HandleFunc(p+"/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "not_found", "no such API endpoint: "+r.Method+" "+r.URL.Path, nil)
	})
}

// ActorFromRequest reads X-Actor-Name / X-Actor-Kind (default anonymous human).
func ActorFromRequest(r *http.Request) model.Actor {
	return model.Actor{Name: r.Header.Get("X-Actor-Name"), Kind: strings.ToLower(r.Header.Get("X-Actor-Kind"))}.Normalize()
}

// ---- responses ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}

type errBody struct {
	Error any `json:"error"`
}

func writeErr(w http.ResponseWriter, status int, code, msg string, extra map[string]any) {
	e := map[string]any{"code": code, "message": msg}
	for k, v := range extra {
		e[k] = v
	}
	writeJSON(w, status, errBody{e})
}

// StatusOf maps domain errors to HTTP statuses.
func StatusOf(code string) int {
	switch code {
	case workspace.CodeNotFound:
		return http.StatusNotFound
	case workspace.CodeBadRequest:
		return http.StatusBadRequest
	case workspace.CodeRevisionConflict, workspace.CodeInUse, "already_exists":
		return http.StatusConflict
	case "read_only":
		return http.StatusForbidden
	default:
		return http.StatusUnprocessableEntity
	}
}

// WriteError writes any error from the domain packages.
func WriteError(w http.ResponseWriter, err error) {
	var we *workspace.Error
	var ve *library.ValidationError
	var iu *library.InUseError
	switch {
	case errors.As(err, &we):
		writeJSON(w, StatusOf(we.Code), errBody{we})
	case errors.As(err, &ve):
		writeErr(w, http.StatusUnprocessableEntity, workspace.CodeValidation, ve.Error(), map[string]any{"field": ve.Field})
	case errors.As(err, &iu):
		writeErr(w, http.StatusConflict, workspace.CodeInUse, iu.Error(), map[string]any{"items": iu.Items})
	case errors.Is(err, library.ErrNotFound):
		writeErr(w, http.StatusNotFound, workspace.CodeNotFound, err.Error(), nil)
	case errors.Is(err, library.ErrReadOnly):
		writeErr(w, http.StatusForbidden, "read_only", err.Error(), nil)
	case errors.Is(err, library.ErrExists):
		writeErr(w, http.StatusConflict, "already_exists", err.Error(), nil)
	default:
		writeErr(w, http.StatusInternalServerError, "internal", "internal error", nil)
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		msg := "invalid JSON body: " + err.Error()
		if errors.Is(err, io.EOF) {
			msg = "request body is empty"
		}
		writeErr(w, http.StatusBadRequest, workspace.CodeBadRequest, msg, nil)
		return false
	}
	return true
}

// ---- workspaces ----

type workspaceDoc struct {
	*model.Snapshot
	ShareLink string `json:"shareLink"`
}

type summaryDoc struct {
	workspace.Summary
	ShareLink string `json:"shareLink"`
}

func (a *API) link(r *http.Request, id string) string { return a.BaseURL(r) + "/whiteboard/" + id }

func (a *API) listWorkspaces(w http.ResponseWriter, r *http.Request) {
	list, err := a.WS.List(r.Context())
	if err != nil {
		WriteError(w, err)
		return
	}
	out := make([]summaryDoc, len(list))
	for i, s := range list {
		out[i] = summaryDoc{s, a.link(r, s.ID)}
	}
	writeJSON(w, http.StatusOK, map[string]any{"workspaces": out})
}

func (a *API) createWorkspace(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if !decode(w, r, &body) {
		return
	}
	ws, err := a.WS.Create(r.Context(), body.Name, body.Description)
	if err != nil {
		WriteError(w, err)
		return
	}
	snap, err := a.WS.Get(r.Context(), ws.ID)
	if err != nil {
		WriteError(w, err)
		return
	}
	w.Header().Set("Location", "/api/v1/workspaces/"+ws.ID)
	writeJSON(w, http.StatusCreated, workspaceDoc{snap, a.link(r, ws.ID)})
}

func (a *API) getWorkspace(w http.ResponseWriter, r *http.Request) {
	snap, err := a.WS.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, workspaceDoc{snap, a.link(r, snap.ID)})
}

func (a *API) renameWorkspace(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
	}
	if !decode(w, r, &body) {
		return
	}
	a.apply(w, r, nil, []workspace.Op{{Op: workspace.OpRenameWorkspace, Name: body.Name, Description: body.Description}}, http.StatusOK)
}

func (a *API) deleteWorkspace(w http.ResponseWriter, r *http.Request) {
	if err := a.WS.Delete(r.Context(), r.PathValue("id")); err != nil {
		WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- writes ----

func baseRevision(r *http.Request) (*int64, error) {
	v := r.Header.Get("X-Base-Revision")
	if v == "" {
		return nil, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return nil, errors.New("X-Base-Revision must be a non-negative integer")
	}
	return &n, nil
}

// writeResult is the response of every successful write.
type writeResult struct {
	Revision  int64             `json:"revision"`
	Component *model.Instance   `json:"component,omitempty"`
	Wire      *model.Wire       `json:"wire,omitempty"`
	Workspace *model.Workspace  `json:"workspace,omitempty"`
	Operation *model.Operation  `json:"operation"`
	Refs      map[string]string `json:"refs,omitempty"`
	Notices   []string          `json:"notices,omitempty"`
}

func (a *API) single(opName, idParam string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var op workspace.Op
		if r.Method != http.MethodDelete {
			if !decode(w, r, &op) {
				return
			}
		}
		op.Op = opName
		if idParam != "" {
			op.ID = r.PathValue(idParam)
		}
		base, err := baseRevision(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, workspace.CodeBadRequest, err.Error(), nil)
			return
		}
		status := http.StatusOK
		if r.Method == http.MethodPost {
			status = http.StatusCreated
		}
		a.apply(w, r, base, []workspace.Op{op}, status)
	}
}

func (a *API) batch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BaseRevision *int64         `json:"baseRevision"`
		Operations   []workspace.Op `json:"operations"`
	}
	if !decode(w, r, &body) {
		return
	}
	a.apply(w, r, body.BaseRevision, body.Operations, http.StatusOK)
}

func (a *API) apply(w http.ResponseWriter, r *http.Request, base *int64, ops []workspace.Op, status int) {
	actor := ActorFromRequest(r)
	id := r.PathValue("id")
	res, err := a.WS.Apply(r.Context(), id, actor, base, ops)
	if err != nil {
		WriteError(w, err)
		return
	}
	if actor.Kind == model.ActorAgent && a.OnAgentActivity != nil {
		a.OnAgentActivity(id, actor.Name)
	}
	out := writeResult{Revision: res.Revision, Operation: res.Operation, Refs: res.Refs, Notices: res.Notices}
	if len(ops) == 1 && len(res.Operation.Changes) > 0 {
		// the primary entity is the one the op named (cascaded wire deletes follow it)
		for _, c := range res.Operation.Changes {
			if c.Entity != model.EntityInstance && c.Entity != model.EntityWire && c.Entity != model.EntityWorkspace {
				continue // breadboard changes cascaded from the part
			}
			if (ops[0].Op == workspace.OpAddWire || ops[0].Op == workspace.OpUpdateWire || ops[0].Op == workspace.OpRemoveWire) != (c.Entity == model.EntityWire) {
				continue
			}
			out.Component, out.Wire, out.Workspace = c.Component, c.Wire, c.Workspace
			break
		}
	}
	writeJSON(w, status, out)
}

func (a *API) history(w http.ResponseWriter, r *http.Request) {
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	ops, err := a.WS.OperationsSince(r.Context(), r.PathValue("id"), since, limit)
	if err != nil {
		WriteError(w, err)
		return
	}
	if ops == nil {
		ops = []model.Operation{}
	}
	type opDoc struct {
		model.Operation
		Summary string `json:"summary"`
	}
	out := make([]opDoc, len(ops))
	for i, op := range ops {
		out[i] = opDoc{op, op.Summary()}
	}
	writeJSON(w, http.StatusOK, map[string]any{"operations": out})
}

// ---- derived ----

func (a *API) snapshot(w http.ResponseWriter, r *http.Request) (*model.Snapshot, bool) {
	snap, err := a.WS.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		WriteError(w, err)
		return nil, false
	}
	return snap, true
}

func wantsText(r *http.Request) bool { return r.URL.Query().Get("format") == "text" }

func writeText(w http.ResponseWriter, s string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, s)
}

func (a *API) netlist(w http.ResponseWriter, r *http.Request) {
	snap, ok := a.snapshot(w, r)
	if !ok {
		return
	}
	nl := circuit.Build(snap, a.Lib)
	if wantsText(r) {
		writeText(w, nl.Text())
		return
	}
	writeJSON(w, http.StatusOK, nl)
}

func (a *API) guide(w http.ResponseWriter, r *http.Request) {
	snap, ok := a.snapshot(w, r)
	if !ok {
		return
	}
	steps := circuit.Guide(snap, a.Lib)
	if wantsText(r) {
		writeText(w, circuit.GuideText(steps))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revision": snap.Revision, "steps": steps})
}

func (a *API) checks(w http.ResponseWriter, r *http.Request) {
	snap, ok := a.snapshot(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revision": snap.Revision, "warnings": circuit.Check(snap, a.Lib)})
}

// ---- breadboard ----

func (a *API) breadboard(w http.ResponseWriter, r *http.Request) {
	v, err := a.WS.Breadboard(r.Context(), r.PathValue("id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	if wantsText(r) {
		writeText(w, v.Text())
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (a *API) cutList(w http.ResponseWriter, r *http.Request) {
	v, err := a.WS.Breadboard(r.Context(), r.PathValue("id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	cl := v.CutList()
	switch r.URL.Query().Get("format") {
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="cut-list.csv"`)
		io.WriteString(w, cl.CSV())
	case "text":
		writeText(w, cl.Text())
	default:
		writeJSON(w, http.StatusOK, cl)
	}
}

// previewPlacement tells which holes a part would use, without placing it.
func (a *API) previewPlacement(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	op := workspace.Op{Op: workspace.OpPlacePart, ID: q.Get("component"), Type: q.Get("type"), Mode: q.Get("mode"), At: q.Get("at"), At2: q.Get("at2")}
	for name, dst := range map[string]**float64{"x": &op.X, "y": &op.Y, "x2": &op.X2, "y2": &op.Y2} {
		if s := q.Get(name); s != "" {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil {
				writeErr(w, http.StatusBadRequest, "bad_request", name+" must be a number", nil)
				return
			}
			*dst = &v
		}
	}
	if s := q.Get("rotation"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "bad_request", "rotation must be a number", nil)
			return
		}
		op.Rotation = &v
	}
	p, err := a.WS.PreviewPlacement(r.Context(), r.PathValue("id"), op)
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (a *API) boardKinds(w http.ResponseWriter, r *http.Request) {
	out := []*breadboard.Template{}
	for _, k := range breadboard.Kinds {
		t, _ := breadboard.TemplateFor(k)
		out = append(out, t)
	}
	writeJSON(w, http.StatusOK, map[string]any{"pitchMm": breadboard.PitchMM, "boards": out})
}

// ---- library ----

func (a *API) listLibrary(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"components": a.Lib.Search(r.URL.Query().Get("q"))})
}

func (a *API) getType(w http.ResponseWriter, r *http.Request) {
	t, ok := a.Lib.Get(r.PathValue("type"))
	if !ok {
		WriteError(w, library.ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (a *API) createType(w http.ResponseWriter, r *http.Request) {
	var t library.ComponentType
	if !decode(w, r, &t) {
		return
	}
	out, err := a.Lib.Create(r.Context(), t)
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (a *API) updateType(w http.ResponseWriter, r *http.Request) {
	var t library.ComponentType
	if !decode(w, r, &t) {
		return
	}
	out, err := a.Lib.Update(r.Context(), r.PathValue("type"), t)
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) deleteType(w http.ResponseWriter, r *http.Request) {
	if err := a.Lib.Delete(r.Context(), r.PathValue("type")); err != nil {
		WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) exportType(w http.ResponseWriter, r *http.Request) {
	b, err := a.Lib.Export(r.PathValue("type"))
	if err != nil {
		WriteError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="`+r.PathValue("type")+`.json"`)
	w.Write(b)
}

func (a *API) importType(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, workspace.CodeBadRequest, "body too large or unreadable", nil)
		return
	}
	overwrite, _ := strconv.ParseBool(r.URL.Query().Get("overwrite"))
	t, err := a.Lib.Import(r.Context(), b, overwrite)
	if err != nil {
		WriteError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, t)
}
