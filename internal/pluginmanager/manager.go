package pluginmanager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/metadata"
	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

const (
	// SettingRepositories is the server_settings key holding the repository JSON array.
	SettingRepositories = "plugin_repositories"
	// SettingPluginConfigPrefix is the server_settings key prefix for a plugin's raw initialization config.
	SettingPluginConfigPrefix  = "plugin_config:"
	settingConfigUpdatedPrefix = "plugin_config_updated:"
	defaultMaxDownloadBytes    = 256 << 20
)

// Config configures one Manager.
type Config struct {
	Store      storage.Store
	Registry   *pluginregistry.Registry
	DataDir    string
	HTTPClient *http.Client
	Now        func() time.Time
	MaxBytes   int64
}

// Manager owns installed plugins, repositories, configuration and runtime
// subprocesses. It is safe for concurrent use.
type Manager struct {
	store      storage.Store
	registry   *pluginregistry.Registry
	pluginsDir string
	httpClient *http.Client
	now        func() time.Time
	maxBytes   int64

	mu        sync.RWMutex
	runtimes  map[string]*runtimePlugin
	listeners map[string][]func(context.Context)
	closed    bool
}

// New builds a Manager. Load must be called to start persisted plugins.
func New(cfg Config) *Manager {
	if cfg.Registry == nil {
		cfg.Registry = pluginregistry.New()
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = defaultMaxDownloadBytes
	}
	pluginsDir := ""
	if strings.TrimSpace(cfg.DataDir) != "" {
		pluginsDir = filepath.Join(cfg.DataDir, "plugins")
	}
	return &Manager{
		store:      cfg.Store,
		registry:   cfg.Registry,
		pluginsDir: pluginsDir,
		httpClient: cfg.HTTPClient,
		now:        cfg.Now,
		maxBytes:   cfg.MaxBytes,
		runtimes:   map[string]*runtimePlugin{},
		listeners:  map[string][]func(context.Context){},
	}
}

// Registry returns the shared registry the manager registers entries in.
func (m *Manager) Registry() *pluginregistry.Registry { return m.registry }

// Load registers and starts every persisted installed plugin. A plugin that
// fails to start is still registered with a failed status and can be
// restarted or disabled.
func (m *Manager) Load(ctx context.Context) error {
	if m == nil || m.store == nil {
		return errors.New("pluginmanager: store is required")
	}
	rows, err := m.store.ListInstalledPlugins(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		r := &runtimePlugin{manager: m, meta: row}
		if row.Enabled {
			_ = r.start(ctx, m.pluginConfigRaw(ctx, row.ID), false)
		}
		m.mu.Lock()
		m.runtimes[row.ID] = r
		m.mu.Unlock()
		m.register(r)
	}
	return nil
}

// Close stops every running installed plugin subprocess. It is idempotent.
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	rts := make([]*runtimePlugin, 0, len(m.runtimes))
	for _, r := range m.runtimes {
		rts = append(rts, r)
	}
	m.runtimes = map[string]*runtimePlugin{}
	m.mu.Unlock()
	var firstErr error
	for _, r := range rts {
		if err := r.stop(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (m *Manager) pluginsPath(parts ...string) string {
	all := append([]string{m.pluginsDir}, parts...)
	return filepath.Join(all...)
}

func (m *Manager) ensurePluginDir() error {
	if m.pluginsDir == "" {
		return errors.New("pluginmanager: data directory is not configured")
	}
	if err := os.MkdirAll(m.pluginsDir, 0o755); err != nil {
		return fmt.Errorf("pluginmanager: creating plugins directory: %w", err)
	}
	return nil
}

func (m *Manager) pluginConfigRaw(ctx context.Context, id string) json.RawMessage {
	if m == nil || m.store == nil {
		return json.RawMessage("{}")
	}
	raw, ok, err := m.PluginConfig(ctx, id)
	if err != nil || !ok || len(raw) == 0 {
		return json.RawMessage("{}")
	}
	return raw
}

func (m *Manager) register(r *runtimePlugin) {
	if m == nil || m.registry == nil || r == nil {
		return
	}
	meta := r.meta
	id := meta.ID
	m.registry.Register(pluginregistry.Entry{
		ID:           id,
		Kind:         "metadata",
		Name:         id,
		DisplayName:  meta.Name,
		Description:  meta.Description,
		Developer:    meta.Developer,
		Category:     meta.Category,
		Repository:   meta.Repository,
		ImageURL:     meta.ImageURL,
		Changelog:    meta.Changelog,
		CanUninstall: true,
		Configurable: false,
		Status:       func() pluginregistry.Status { return r.status() },
		Restart: func(ctx context.Context) error {
			return m.restartByID(ctx, id)
		},
		SetEnabled: func(ctx context.Context, enabled bool) error {
			return m.setEnabledByID(ctx, id, enabled)
		},
	})
}

func (m *Manager) runtimeByID(id string) *runtimePlugin {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.runtimes[id]
}

func (m *Manager) restartByID(ctx context.Context, id string) error {
	r := m.runtimeByID(id)
	if r == nil {
		if m.registry != nil {
			if _, ok := m.registry.Get(id); ok {
				return ErrBundled
			}
		}
		return ErrNotFound
	}
	return r.restart(ctx, m.pluginConfigRaw(ctx, id))
}

func (m *Manager) setEnabledByID(ctx context.Context, id string, enabled bool) error {
	r := m.runtimeByID(id)
	if r == nil {
		if m.registry != nil {
			if _, ok := m.registry.Get(id); ok {
				return ErrBundled
			}
		}
		return ErrNotFound
	}
	return r.setEnabled(ctx, enabled, m.pluginConfigRaw(ctx, id))
}

// MetadataProviderEntry is one enabled installed metadata plugin: its id,
// the library-facing provider name (the plugin's manifest name, falling
// back to the id) and the live provider handle.
type MetadataProviderEntry struct {
	ID       string
	Name     string
	Provider metadata.Provider
}

// ActiveMetadataProviderEntries returns the enabled installed providers in
// id order, with the provider name shown in the library setup dialog. A
// failed enabled provider is included so its error stays visible instead of
// turning into a silent miss (docs/18).
func (m *Manager) ActiveMetadataProviderEntries() []MetadataProviderEntry {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	ids := make([]string, 0, len(m.runtimes))
	for id := range m.runtimes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	rts := make([]*runtimePlugin, 0, len(ids))
	for _, id := range ids {
		rts = append(rts, m.runtimes[id])
	}
	m.mu.RUnlock()
	out := make([]MetadataProviderEntry, 0, len(rts))
	for _, r := range rts {
		meta, p := r.activeProviderEntry()
		if p == nil {
			continue
		}
		name := strings.TrimSpace(meta.Name)
		if name == "" {
			name = meta.ID
		}
		out = append(out, MetadataProviderEntry{ID: meta.ID, Name: name, Provider: p})
	}
	return out
}

// ActiveMetadataProviders returns the enabled installed providers in id order.
// A failed enabled provider is included so its error stays visible instead of
// turning into a silent miss (docs/18).
func (m *Manager) ActiveMetadataProviders() []metadata.Provider {
	entries := m.ActiveMetadataProviderEntries()
	out := make([]metadata.Provider, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Provider)
	}
	return out
}

// Installed returns the persisted installed row for id.
func (m *Manager) Installed(ctx context.Context, id string) (storage.InstalledPlugin, bool, error) {
	if m == nil || m.store == nil {
		return storage.InstalledPlugin{}, false, nil
	}
	return m.store.GetInstalledPlugin(ctx, id)
}

// removeDirInsidePlugins removes a directory only when it is inside the
// manager's plugins directory.
func (m *Manager) removeDirInsidePlugins(dir string) error {
	if m.pluginsDir == "" || dir == "" {
		return nil
	}
	cleanBase := filepath.Clean(m.pluginsDir)
	cleanDir := filepath.Clean(dir)
	if cleanDir == cleanBase || !strings.HasPrefix(cleanDir, cleanBase+string(os.PathSeparator)) {
		return fmt.Errorf("pluginmanager: refusing to remove path outside plugins directory: %s", dir)
	}
	return os.RemoveAll(cleanDir)
}

func copyLimited(dst io.Writer, src io.Reader, limit int64) (int64, error) {
	n, err := io.Copy(dst, io.LimitReader(src, limit+1))
	if err != nil {
		return n, err
	}
	if n > limit {
		return n, ErrTooLarge
	}
	return n, nil
}

func logPluginError(msg string, err error) {
	if err != nil {
		log.Printf("tinyfin: %s: %v", msg, err)
	}
}
