package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"sync"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/metadata"
	"github.com/rafaelvieiras/tinyfin/internal/metadata/pluginhost"
	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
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

// metadataProviderManager owns the provider the scanner holds so a plugin
// restart can replace it at runtime without rebuilding the server.
type metadataProviderManager struct {
	cfg Config

	restartMu sync.Mutex
	mu        sync.RWMutex
	provider  metadata.Provider
	closer    io.Closer
	closed    bool
	restarts  int
}

func newMetadataProviderManager(cfg Config) *metadataProviderManager {
	provider, closer, _ := openMetadataProvider(context.Background(), cfg)
	return &metadataProviderManager{cfg: cfg, provider: provider, closer: closer}
}

func (m *metadataProviderManager) Lookup(ctx context.Context, q metadata.Query) (metadata.Result, error) {
	m.mu.RLock()
	p := m.provider
	m.mu.RUnlock()
	if p == nil {
		return metadata.Result{}, metadata.ErrNotFound
	}
	return p.Lookup(ctx, q)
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
	m.restartMu.Lock()
	defer m.restartMu.Unlock()
	m.mu.RLock()
	closed := m.closed
	oldCloser := m.closer
	m.mu.RUnlock()
	if closed {
		return errors.New("metadata provider manager is closed")
	}
	provider, closer, err := openMetadataProvider(ctx, m.cfg)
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
	if err == nil {
		m.restarts++
	}
	m.mu.Unlock()
	if oldCloser != nil {
		_ = oldCloser.Close()
	}
	return err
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
		ID:          "tmdb",
		Kind:        "metadata",
		Name:        "tmdb",
		DisplayName: "TMDB",
		Description: "Fetch movie, series and episode metadata and artwork from TMDB.",
		Status: func() pluginregistry.Status {
			if cfg.MetadataPluginPath == "" {
				if cfg.TMDBAPIKey != "" {
					return pluginregistry.Status{Mode: "in-process", Source: "built-in", State: "ready"}
				}
				return pluginregistry.Status{Mode: "disabled", Source: "built-in", State: "disabled"}
			}
			source := "configured"
			if cfg.MetadataPluginBundled {
				source = "bundled"
			}
			st := pluginregistry.Status{
				Mode:       "subprocess",
				Source:     source,
				Executable: cfg.MetadataPluginPath,
			}
			ps := mgr.Status()
			st.Version = ps.Info.Version
			st.Protocol = ps.Info.Protocol
			st.Restarts = ps.Restarts
			st.LastError = ps.LastError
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
