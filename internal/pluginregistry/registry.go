package pluginregistry

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

// ErrNotFound reports that no registered entry has the requested id.
var ErrNotFound = errors.New("plugin registry: not found")

// ErrNotRestartable reports that the entry has no restart callback.
var ErrNotRestartable = errors.New("plugin registry: entry is not restartable")

// ErrNotToggleable reports that the entry has no enable/disable callback.
var ErrNotToggleable = errors.New("plugin registry: entry is not toggleable")

// Status is the live state of one registry entry. It carries no secrets and
// no configuration values.
type Status struct {
	State       string // ready, failed, disabled
	Mode        string // subprocess, in-process, disabled
	Source      string // configured, built-in
	Executable  string
	Version     string
	Protocol    int
	Restarts    int
	LastError   string
	StartedAt   *time.Time
	InstalledAt *time.Time
}

// Entry is one registered plugin descriptor. Status and Restart are called
// by readers; Status may be nil for an entry that is always disabled.
type Entry struct {
	ID           string
	Kind         string
	Name         string
	DisplayName  string
	Description  string
	Developer    string
	Category     string
	Repository   string
	ImageURL     string
	Changelog    string
	CanUninstall bool
	Configurable bool
	Status       func() Status
	Restart      func(context.Context) error
	SetEnabled   func(context.Context, bool) error
}

// Snapshot is an Entry evaluated at one instant.
type Snapshot struct {
	ID           string
	Kind         string
	Name         string
	DisplayName  string
	Description  string
	Developer    string
	Category     string
	Repository   string
	ImageURL     string
	Changelog    string
	CanUninstall bool
	Configurable bool
	Status       Status
	Restartable  bool
	Toggleable   bool
}

// Registry holds the registered entries keyed by id.
type Registry struct {
	mu      sync.RWMutex
	entries map[string]Entry
}

// New returns an empty Registry.
func New() *Registry {
	return &Registry{entries: map[string]Entry{}}
}

// Register adds or replaces one entry by id.
func (r *Registry) Register(e Entry) {
	if r == nil || e.ID == "" {
		return
	}
	r.mu.Lock()
	if r.entries == nil {
		r.entries = map[string]Entry{}
	}
	r.entries[e.ID] = e
	r.mu.Unlock()
}

// Unregister removes one entry by id. Removing an absent id is a no-op.
func (r *Registry) Unregister(id string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	delete(r.entries, id)
	r.mu.Unlock()
}

// List returns every entry's current snapshot ordered by id.
func (r *Registry) List() []Snapshot {
	if r == nil {
		return []Snapshot{}
	}
	r.mu.RLock()
	ids := make([]string, 0, len(r.entries))
	entries := make([]Entry, 0, len(r.entries))
	for id, e := range r.entries {
		ids = append(ids, id)
		entries = append(entries, e)
	}
	r.mu.RUnlock()
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	out := make([]Snapshot, 0, len(entries))
	for _, e := range entries {
		out = append(out, snapshot(e))
	}
	return out
}

// Get returns one entry's current snapshot.
func (r *Registry) Get(id string) (Snapshot, bool) {
	if r == nil {
		return Snapshot{}, false
	}
	r.mu.RLock()
	e, ok := r.entries[id]
	r.mu.RUnlock()
	if !ok {
		return Snapshot{}, false
	}
	return snapshot(e), true
}

// Restart calls the entry's restart callback and returns the updated
// snapshot. A missing entry is ErrNotFound; an entry without a callback is
// ErrNotRestartable.
func (r *Registry) Restart(ctx context.Context, id string) (Snapshot, error) {
	if r == nil {
		return Snapshot{}, ErrNotFound
	}
	r.mu.RLock()
	e, ok := r.entries[id]
	r.mu.RUnlock()
	if !ok {
		return Snapshot{}, ErrNotFound
	}
	snap := snapshot(e)
	if e.Restart == nil || snap.Status.State == "disabled" {
		return snap, ErrNotRestartable
	}
	err := e.Restart(ctx)
	return snapshot(e), err
}

// SetEnabled calls the entry's toggle callback and returns the updated
// snapshot. A missing entry is ErrNotFound; an entry without a callback is
// ErrNotToggleable.
func (r *Registry) SetEnabled(ctx context.Context, id string, enabled bool) (Snapshot, error) {
	if r == nil {
		return Snapshot{}, ErrNotFound
	}
	r.mu.RLock()
	e, ok := r.entries[id]
	r.mu.RUnlock()
	if !ok {
		return Snapshot{}, ErrNotFound
	}
	if e.SetEnabled == nil {
		return snapshot(e), ErrNotToggleable
	}
	err := e.SetEnabled(ctx, enabled)
	return snapshot(e), err
}

func snapshot(e Entry) Snapshot {
	st := Status{State: "disabled"}
	if e.Status != nil {
		st = e.Status()
	}
	return Snapshot{
		ID: e.ID, Kind: e.Kind, Name: e.Name, DisplayName: e.DisplayName, Description: e.Description,
		Developer: e.Developer, Category: e.Category, Repository: e.Repository, ImageURL: e.ImageURL,
		Changelog: e.Changelog, CanUninstall: e.CanUninstall, Configurable: e.Configurable,
		Status: st, Restartable: e.Restart != nil && st.State != "disabled", Toggleable: e.SetEnabled != nil,
	}
}
