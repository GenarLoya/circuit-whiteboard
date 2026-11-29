package library

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed builtin/*.json
var builtinFS embed.FS

// Errors returned by the store. Use errors.Is.
var (
	ErrNotFound = errors.New("component type not found")
	ErrReadOnly = errors.New("built-in component types are read-only")
	ErrExists   = errors.New("component type id already exists")
	ErrInUse    = errors.New("component type is in use")
)

// InUseError details why a type cannot be deleted or changed.
type InUseError struct {
	TypeID  string   `json:"type"`
	Message string   `json:"message"`
	Items   []string `json:"items"` // workspaces or wires
}

func (e *InUseError) Error() string {
	return fmt.Sprintf("%s: %s: %s", e.TypeID, e.Message, strings.Join(e.Items, ", "))
}
func (e *InUseError) Unwrap() error { return ErrInUse }

// Usage reports how a component type is used by workspaces. The workspace
// service implements it.
type Usage interface {
	// WorkspacesUsingType returns "name (id)" of workspaces with instances of the type.
	WorkspacesUsingType(ctx context.Context, typeID string) ([]string, error)
	// WiresOnPins returns descriptions of wires attached to the given pins of instances of the type.
	WiresOnPins(ctx context.Context, typeID string, pins []string) ([]string, error)
}

// Store holds built-in and custom component types.
type Store struct {
	db      *sql.DB
	usage   Usage
	mu      sync.RWMutex
	builtin map[string]*ComponentType
	custom  map[string]*ComponentType
}

// LoadBuiltins parses and validates the embedded catalog.
func LoadBuiltins() (map[string]*ComponentType, error) {
	out := map[string]*ComponentType{}
	err := fs.WalkDir(builtinFS, "builtin", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := builtinFS.ReadFile(path)
		if err != nil {
			return err
		}
		var t ComponentType
		if err := json.Unmarshal(b, &t); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if err := t.Validate(); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		t.Builtin = true
		if _, dup := out[t.ID]; dup {
			return fmt.Errorf("%s: duplicate id %q", path, t.ID)
		}
		out[t.ID] = &t
		return nil
	})
	return out, err
}

// NewStore loads built-ins and the custom types persisted in db.
func NewStore(ctx context.Context, db *sql.DB) (*Store, error) {
	b, err := LoadBuiltins()
	if err != nil {
		return nil, fmt.Errorf("built-in library: %w", err)
	}
	s := &Store{db: db, builtin: b, custom: map[string]*ComponentType{}}
	rows, err := db.QueryContext(ctx, `SELECT definition FROM component_types`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var t ComponentType
		if err := json.Unmarshal([]byte(raw), &t); err != nil {
			return nil, fmt.Errorf("stored component type: %w", err)
		}
		t.Builtin = false
		s.custom[t.ID] = &t
	}
	return s, rows.Err()
}

// SetUsage wires in the usage checker (set after the workspace service exists).
func (s *Store) SetUsage(u Usage) { s.usage = u }

// Get returns a copy-safe pointer to the type (callers must not mutate it).
func (s *Store) Get(id string) (*ComponentType, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if t, ok := s.builtin[id]; ok {
		return t, true
	}
	t, ok := s.custom[id]
	return t, ok
}

// List returns all types sorted by category then name.
func (s *Store) List() []*ComponentType { return s.Search("") }

// Search filters by a case-insensitive query over name, id, category and tags.
// Every whitespace-separated term must match.
func (s *Store) Search(q string) []*ComponentType {
	terms := strings.Fields(strings.ToLower(q))
	s.mu.RLock()
	var out []*ComponentType
	for _, m := range []map[string]*ComponentType{s.builtin, s.custom} {
		for _, t := range m {
			if matches(t, terms) {
				out = append(out, t)
			}
		}
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func matches(t *ComponentType, terms []string) bool {
	hay := strings.ToLower(t.Name + " " + t.ID + " " + t.Category + " " + strings.Join(t.Tags, " "))
	for _, term := range terms {
		if !strings.Contains(hay, term) {
			return false
		}
	}
	return true
}

// Suggest returns up to n type ids closest to q (for "did you mean" errors).
func (s *Store) Suggest(q string, n int) []string {
	q = strings.ToLower(q)
	type cand struct {
		id string
		d  int
	}
	var cs []cand
	for _, t := range s.List() {
		best := levenshtein(q, t.ID)
		for _, alt := range append([]string{strings.ToLower(t.Name)}, t.Tags...) {
			if d := levenshtein(q, strings.ToLower(alt)); d < best {
				best = d
			}
			if strings.Contains(strings.ToLower(alt), q) || strings.Contains(q, strings.ToLower(alt)) {
				best = min(best, 1)
			}
		}
		cs = append(cs, cand{t.ID, best})
	}
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].d < cs[j].d })
	var out []string
	for i := 0; i < len(cs) && len(out) < n; i++ {
		out = append(out, cs[i].id)
	}
	return out
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

// Create validates and stores a new custom type.
func (s *Store) Create(ctx context.Context, t ComponentType) (*ComponentType, error) {
	t.Builtin = false
	if err := t.Validate(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.builtin[t.ID]; ok {
		return nil, fmt.Errorf("%w: %q is a built-in type", ErrExists, t.ID)
	}
	if _, ok := s.custom[t.ID]; ok {
		return nil, fmt.Errorf("%w: %q", ErrExists, t.ID)
	}
	if err := s.persist(ctx, &t, true); err != nil {
		return nil, err
	}
	s.custom[t.ID] = &t
	return &t, nil
}

// Update replaces a custom type. Removing a pin that has wires attached in
// any workspace is rejected.
func (s *Store) Update(ctx context.Context, id string, t ComponentType) (*ComponentType, error) {
	t.ID = id
	t.Builtin = false
	if err := t.Validate(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.builtin[id]; ok {
		return nil, ErrReadOnly
	}
	old, ok := s.custom[id]
	if !ok {
		return nil, ErrNotFound
	}
	var removed []string
	for _, p := range old.Pins {
		if _, still := t.Pin(p.ID); !still {
			removed = append(removed, p.ID)
		}
	}
	if len(removed) > 0 && s.usage != nil {
		wires, err := s.usage.WiresOnPins(ctx, id, removed)
		if err != nil {
			return nil, err
		}
		if len(wires) > 0 {
			return nil, &InUseError{TypeID: id, Message: "removed pins have wires attached", Items: wires}
		}
	}
	if err := s.persist(ctx, &t, false); err != nil {
		return nil, err
	}
	s.custom[id] = &t
	return &t, nil
}

// Delete removes a custom type that no workspace uses.
func (s *Store) Delete(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.builtin[id]; ok {
		return ErrReadOnly
	}
	if _, ok := s.custom[id]; !ok {
		return ErrNotFound
	}
	if s.usage != nil {
		ws, err := s.usage.WorkspacesUsingType(ctx, id)
		if err != nil {
			return err
		}
		if len(ws) > 0 {
			return &InUseError{TypeID: id, Message: "used by workspaces", Items: ws}
		}
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM component_types WHERE id = ?`, id); err != nil {
		return err
	}
	delete(s.custom, id)
	return nil
}

// Export returns the JSON document for a type.
func (s *Store) Export(id string) ([]byte, error) {
	t, ok := s.Get(id)
	if !ok {
		return nil, ErrNotFound
	}
	c := *t
	c.Builtin = false
	return json.MarshalIndent(c, "", "  ")
}

// Import parses a JSON definition and stores it as a custom type. With
// overwrite, an existing custom type of the same id is replaced; built-ins
// are never replaced.
func (s *Store) Import(ctx context.Context, data []byte, overwrite bool) (*ComponentType, error) {
	var t ComponentType
	dec := json.NewDecoder(strings.NewReader(string(data)))
	if err := dec.Decode(&t); err != nil {
		return nil, &ValidationError{Field: "json", Message: err.Error()}
	}
	if _, builtin := s.builtinHas(t.ID); builtin {
		return nil, fmt.Errorf("%w: %q is a built-in type and cannot be overwritten", ErrExists, t.ID)
	}
	if _, ok := s.Get(t.ID); ok {
		if !overwrite {
			return nil, fmt.Errorf("%w: %q (import with overwrite to replace it)", ErrExists, t.ID)
		}
		return s.Update(ctx, t.ID, t)
	}
	return s.Create(ctx, t)
}

func (s *Store) builtinHas(id string) (*ComponentType, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.builtin[id]
	return t, ok
}

func (s *Store) persist(ctx context.Context, t *ComponentType, insert bool) error {
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if insert {
		_, err = s.db.ExecContext(ctx, `INSERT INTO component_types (id, definition, created_at, updated_at) VALUES (?, ?, ?, ?)`, t.ID, string(b), now, now)
	} else {
		_, err = s.db.ExecContext(ctx, `UPDATE component_types SET definition = ?, updated_at = ? WHERE id = ?`, string(b), now, t.ID)
	}
	return err
}
