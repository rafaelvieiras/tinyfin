package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/metadata"
	"github.com/rafaelvieiras/tinyfin/internal/metadata/pluginhost"
	"github.com/rafaelvieiras/tinyfin/internal/pluginmanager"
	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// openMetadataProvider builds the provider selected by cfg (docs/18). It
// returns the startup error alongside the Failed provider so a restart can
// report the failure while the server keeps running.
func openMetadataProvider(ctx context.Context, cfg Config) (metadata.Provider, io.Closer, error) {
	if cfg.MetadataPluginPath != "" {
		p, err := pluginhost.Open(ctx, pluginhost.Options{
			Path:   cfg.MetadataPluginPath,
			Args:   cfg.MetadataPluginArgs,
			Config: json.RawMessage(cfg.MetadataPluginConfig),
		})
		if err != nil {
			log.Printf("tinyfin: starting metadata plugin %s: %v", cfg.MetadataPluginPath, err)
			return pluginhost.Failed(err), nil, err
		}
		return p, p, nil
	}
	if cfg.TMDBAPIKey != "" {
		return metadata.NewTMDBProvider(cfg.TMDBAPIKey), nil, nil
	}
	return metadata.NoopProvider{}, nil, nil
}

// newMetadataProvider is the startup selector kept as a small helper for
// tests and callers that only need one provider and its closer.
func newMetadataProvider(cfg Config) (metadata.Provider, io.Closer) {
	provider, closer, _ := openMetadataProvider(context.Background(), cfg)
	return provider, closer
}

type metadataConfig struct {
	apiKey  string
	baseURL string
	raw     json.RawMessage
	hasKey  bool
}

func parseMetadataConfig(raw, fallbackKey string) metadataConfig {
	out := metadataConfig{raw: json.RawMessage("{}")}
	trimmed := strings.TrimSpace(raw)
	if trimmed != "" {
		var c struct {
			APIKey  string `json:"api_key"`
			BaseURL string `json:"base_url"`
		}
		if json.Unmarshal([]byte(trimmed), &c) == nil {
			out.apiKey = strings.TrimSpace(c.APIKey)
			out.baseURL = strings.TrimSpace(c.BaseURL)
		}
		out.raw = json.RawMessage(trimmed)
	}
	if out.apiKey == "" && strings.TrimSpace(fallbackKey) != "" {
		out.apiKey = strings.TrimSpace(fallbackKey)
		b, _ := json.Marshal(map[string]string{"api_key": out.apiKey})
		out.raw = b
	}
	out.hasKey = out.apiKey != ""
	return out
}

// metadataProviderManager owns the provider the scanner holds so a plugin
// restart or a configuration change can replace it at runtime without
// rebuilding the server (docs/19, docs/21).
type metadataProviderManager struct {
	cfg       Config
	store     storage.Store
	pluginMgr *pluginmanager.Manager

	restartMu sync.Mutex
	mu        sync.RWMutex
	provider  metadata.Provider
	closer    io.Closer
	mode      string
	source    string
	exec      string
	closed    bool
	restarts  int
}

func newMetadataProviderManager(cfg Config) *metadataProviderManager {
	return newMetadataProviderManagerWithStore(cfg, nil, nil)
}

func newMetadataProviderManagerWithStore(cfg Config, store storage.Store, pm *pluginmanager.Manager) *metadataProviderManager {
	m := &metadataProviderManager{cfg: cfg, store: store, pluginMgr: pm}
	if err := m.reload(context.Background(), false); err != nil {
		log.Printf("tinyfin: starting metadata provider: %v", err)
	}
	return m
}

func (m *metadataProviderManager) currentConfig(ctx context.Context) metadataConfig {
	fallbackRaw := m.cfg.MetadataPluginConfig
	if m.pluginMgr != nil {
		raw, has := m.pluginMgr.EffectiveTMDBConfig(ctx, fallbackRaw)
		if has {
			return parseMetadataConfig(string(raw), "")
		}
	}
	return parseMetadataConfig(fallbackRaw, m.cfg.TMDBAPIKey)
}

func (m *metadataProviderManager) buildProvider(ctx context.Context) (metadata.Provider, io.Closer, string, string, string, error) {
	c := m.currentConfig(ctx)
	if !c.hasKey {
		return metadata.NoopProvider{}, nil, "disabled", "built-in", "", nil
	}
	if m.cfg.MetadataPluginPath != "" {
		source := "configured"
		if m.cfg.MetadataPluginBundled {
			source = "bundled"
		}
		p, err := pluginhost.Open(ctx, pluginhost.Options{
			Path:   m.cfg.MetadataPluginPath,
			Args:   m.cfg.MetadataPluginArgs,
			Config: c.raw,
		})
		if err != nil {
			log.Printf("tinyfin: starting metadata plugin %s: %v", m.cfg.MetadataPluginPath, err)
			return pluginhost.Failed(err), nil, "subprocess", source, m.cfg.MetadataPluginPath, err
		}
		return p, p, "subprocess", source, m.cfg.MetadataPluginPath, nil
	}
	return metadata.NewTMDBProviderWithBaseURL(c.apiKey, c.baseURL), nil, "in-process", "built-in", "", nil
}

func (m *metadataProviderManager) reload(ctx context.Context, countRestart bool) error {
	m.restartMu.Lock()
	defer m.restartMu.Unlock()
	m.mu.RLock()
	closed := m.closed
	oldCloser := m.closer
	m.mu.RUnlock()
	if closed {
		return errors.New("metadata provider manager is closed")
	}
	provider, closer, mode, source, exec, err := m.buildProvider(ctx)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		if closer != nil {
			_ = closer.Close()
		}
		return errors.New("metadata provider manager is closed")
	}
	m.provider = provider
	m.closer = closer
	m.mode = mode
	m.source = source
	m.exec = exec
	if err == nil && countRestart {
		m.restarts++
	}
	m.mu.Unlock()
	if oldCloser != nil {
		_ = oldCloser.Close()
	}
	return err
}

// Reload reopens the provider with the current stored/flag configuration
// without counting it as a manual restart.
func (m *metadataProviderManager) Reload(ctx context.Context) error {
	return m.reload(ctx, false)
}

// namedMetadataProvider is one provider available to scans, with the name
// the library setup dialog displays and stores in LibraryOptions.TypeOptions.
type namedMetadataProvider struct {
	ID       string
	Name     string
	Provider metadata.Provider
}

// NamedProviders returns the provider catalog in default priority order:
// enabled installed metadata plugins in id order, then the bundled/in-process
// TMDB provider. The TMDB entry is kept even while disabled by a missing key
// so it remains selectable in the library setup dialog. Provider descriptors
// carry no configuration values or secrets.
func (m *metadataProviderManager) NamedProviders() []namedMetadataProvider {
	if m == nil {
		return nil
	}
	var out []namedMetadataProvider
	seen := map[string]bool{}
	if m.pluginMgr != nil {
		for _, entry := range m.pluginMgr.ActiveMetadataProviderEntries() {
			if entry.Provider == nil {
				continue
			}
			name := strings.TrimSpace(entry.Name)
			if name == "" {
				name = entry.ID
			}
			if seen[name] {
				name = entry.ID
			}
			seen[name] = true
			out = append(out, namedMetadataProvider{ID: entry.ID, Name: name, Provider: entry.Provider})
		}
	}
	m.mu.RLock()
	p := m.provider
	m.mu.RUnlock()
	if p != nil {
		name := "TheMovieDb"
		if seen[name] {
			name = "tmdb"
		}
		seen[name] = true
		out = append(out, namedMetadataProvider{ID: "tmdb", Name: name, Provider: p})
	}
	return out
}

func (m *metadataProviderManager) Lookup(ctx context.Context, q metadata.Query) (metadata.Result, error) {
	if m.pluginMgr != nil {
		for _, p := range m.pluginMgr.ActiveMetadataProviders() {
			res, err := p.Lookup(ctx, q)
			if err == nil {
				return res, nil
			}
			if !errors.Is(err, metadata.ErrNotFound) {
				return metadata.Result{}, err
			}
		}
	}
	m.mu.RLock()
	p := m.provider
	m.mu.RUnlock()
	if p == nil {
		return metadata.Result{}, metadata.ErrNotFound
	}
	return p.Lookup(ctx, q)
}

// Selection reports the startup/current selection without exposing any
// configuration values.
func (m *metadataProviderManager) Selection() (mode, source, executable string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.mode, m.source, m.exec
}

func (m *metadataProviderManager) Status() pluginhost.Status {
	m.mu.RLock()
	p := m.provider
	restarts := m.restarts
	m.mu.RUnlock()
	var st pluginhost.Status
	if sp, ok := p.(interface{ Status() pluginhost.Status }); ok {
		st = sp.Status()
	} else {
		st = pluginhost.Status{Running: true}
	}
	st.Restarts = restarts
	return st
}

// Restart opens a new provider with the same configuration and swaps it in.
// A failure still installs the Failed provider, so the registry reports the
// error and a later restart can try again.
func (m *metadataProviderManager) Restart(ctx context.Context) error {
	return m.reload(ctx, true)
}

func (m *metadataProviderManager) Close() error {
	m.restartMu.Lock()
	defer m.restartMu.Unlock()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	closer := m.closer
	m.closer = nil
	m.mu.Unlock()
	if closer != nil {
		return closer.Close()
	}
	return nil
}

// registerMetadataPlugin puts the TMDB slot into the shared registry so the
// native API and plugins page read its live state. Configuration values
// (including API keys) never enter the registry.
func (s *Server) registerMetadataPlugin(cfg Config, mgr *metadataProviderManager) {
	if s.plugins == nil {
		return
	}
	entry := pluginregistry.Entry{
		ID:           "tmdb",
		Kind:         "metadata",
		Name:         "tmdb",
		DisplayName:  "TMDB",
		Description:  "Fetch movie, series and episode metadata and artwork from TMDB.",
		Developer:    "Tinyfin",
		Category:     "MoviesAndShows",
		Repository:   "Bundled",
		CanUninstall: false,
		Configurable: true,
		Status: func() pluginregistry.Status {
			mode, source, executable := mgr.Selection()
			if mode == "disabled" {
				return pluginregistry.Status{Mode: "disabled", Source: "built-in", State: "disabled"}
			}
			if mode == "in-process" {
				return pluginregistry.Status{Mode: "in-process", Source: "built-in", State: "ready"}
			}
			ps := mgr.Status()
			st := pluginregistry.Status{
				Mode:       mode,
				Source:     source,
				Executable: executable,
				Version:    ps.Info.Version,
				Protocol:   ps.Info.Protocol,
				Restarts:   ps.Restarts,
				LastError:  ps.LastError,
			}
			if !ps.StartedAt.IsZero() {
				started := ps.StartedAt.UTC()
				st.StartedAt = &started
			}
			if ps.Running {
				st.State = "ready"
			} else {
				st.State = "failed"
			}
			return st
		},
	}
	if cfg.MetadataPluginPath != "" {
		entry.Restart = func(ctx context.Context) error {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			return mgr.Restart(ctx)
		}
	}
	s.plugins.Register(entry)
}
