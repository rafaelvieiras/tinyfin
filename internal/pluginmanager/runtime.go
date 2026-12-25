package pluginmanager

import (
	"context"
	"encoding/json"
	"io"
	"sync"

	"github.com/rafaelvieiras/tinyfin/internal/metadata"
	"github.com/rafaelvieiras/tinyfin/internal/metadata/pluginhost"
	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// runtimePlugin owns one installed plugin's persisted metadata and live
// subprocess. The provider is either a live *pluginhost.Provider or a
// pluginhost.Failed provider that preserves a startup error until restart.
type runtimePlugin struct {
	manager *Manager

	mu       sync.Mutex
	meta     storage.InstalledPlugin
	provider metadata.Provider
	closer   io.Closer
	restarts int
	lastErr  string
}

func openInstalledProvider(ctx context.Context, meta storage.InstalledPlugin, config json.RawMessage) (metadata.Provider, io.Closer, error) {
	p, err := pluginhost.Open(ctx, pluginhost.Options{
		Path:   meta.ExecutablePath,
		Config: config,
	})
	if err != nil {
		return pluginhost.Failed(err), nil, err
	}
	return p, p, nil
}

func (r *runtimePlugin) start(ctx context.Context, config json.RawMessage, countRestart bool) error {
	r.mu.Lock()
	meta := r.meta
	r.mu.Unlock()
	if !meta.Enabled {
		return ErrDisabled
	}
	provider, closer, err := openInstalledProvider(ctx, meta, config)
	r.mu.Lock()
	oldCloser := r.closer
	r.closer = closer
	r.provider = provider
	if err == nil {
		r.lastErr = ""
		if countRestart {
			r.restarts++
		}
	} else {
		r.lastErr = err.Error()
	}
	r.mu.Unlock()
	if oldCloser != nil {
		_ = oldCloser.Close()
	}
	return err
}

func (r *runtimePlugin) stop() error {
	r.mu.Lock()
	closer := r.closer
	r.closer = nil
	r.provider = nil
	r.mu.Unlock()
	if closer != nil {
		return closer.Close()
	}
	return nil
}

func (r *runtimePlugin) reload(ctx context.Context, config json.RawMessage) error {
	r.mu.Lock()
	enabled := r.meta.Enabled
	r.mu.Unlock()
	if !enabled {
		return nil
	}
	_ = r.stop()
	return r.start(ctx, config, false)
}

func (r *runtimePlugin) restart(ctx context.Context, config json.RawMessage) error {
	r.mu.Lock()
	enabled := r.meta.Enabled
	provider := r.provider
	r.mu.Unlock()
	if !enabled {
		return ErrDisabled
	}
	if rp, ok := provider.(interface {
		Restart(context.Context) error
		Status() pluginhost.Status
	}); ok && provider != nil {
		if rp.Status().Running {
			if err := rp.Restart(ctx); err != nil {
				return err
			}
			r.mu.Lock()
			r.restarts++
			r.lastErr = ""
			r.mu.Unlock()
			return nil
		}
	}
	if err := r.start(ctx, config, true); err != nil {
		return err
	}
	return nil
}

func (r *runtimePlugin) setEnabled(ctx context.Context, enabled bool, config json.RawMessage) error {
	r.mu.Lock()
	if r.meta.Enabled == enabled {
		r.mu.Unlock()
		return nil
	}
	meta := r.meta
	meta.Enabled = enabled
	meta.UpdatedAt = r.manager.now().UTC()
	var oldCloser io.Closer
	if !enabled {
		oldCloser = r.closer
		r.closer = nil
		r.provider = nil
		r.lastErr = ""
	}
	r.meta = meta
	r.mu.Unlock()
	if oldCloser != nil {
		_ = oldCloser.Close()
	}
	if err := r.manager.store.UpsertInstalledPlugin(ctx, meta); err != nil {
		return err
	}
	if enabled {
		if err := r.start(ctx, config, false); err != nil {
			logPluginError("starting enabled plugin "+meta.ID, err)
		}
	}
	return nil
}

func (r *runtimePlugin) activeProvider() metadata.Provider {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.meta.Enabled {
		return nil
	}
	return r.provider
}

// activeProviderEntry snapshots the persisted descriptor and live provider
// together under the same lock, so callers never read meta while a toggle
// is rewriting it.
func (r *runtimePlugin) activeProviderEntry() (storage.InstalledPlugin, metadata.Provider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.meta.Enabled || r.provider == nil {
		return storage.InstalledPlugin{}, nil
	}
	return r.meta, r.provider
}

func (r *runtimePlugin) status() pluginregistry.Status {
	r.mu.Lock()
	meta := r.meta
	provider := r.provider
	restarts := r.restarts
	lastErr := r.lastErr
	r.mu.Unlock()

	st := pluginregistry.Status{
		Mode:       "subprocess",
		Source:     "installed",
		Executable: meta.ExecutablePath,
		Version:    meta.Version,
		Restarts:   restarts,
	}
	if !meta.InstalledAt.IsZero() {
		t := meta.InstalledAt.UTC()
		st.InstalledAt = &t
	}
	if !meta.Enabled {
		st.State = "disabled"
		return st
	}
	ps := pluginhost.Status{}
	if sp, ok := provider.(interface{ Status() pluginhost.Status }); ok && provider != nil {
		ps = sp.Status()
	} else if provider != nil {
		ps = pluginhost.Status{Running: true}
	}
	if ps.Info.Version != "" {
		st.Version = ps.Info.Version
	}
	st.Protocol = ps.Info.Protocol
	st.LastError = ps.LastError
	if st.LastError == "" && lastErr != "" && !ps.Running {
		st.LastError = lastErr
	}
	if !ps.StartedAt.IsZero() {
		t := ps.StartedAt.UTC()
		st.StartedAt = &t
	}
	if ps.Running {
		st.State = "ready"
	} else {
		st.State = "failed"
		if st.LastError == "" {
			st.LastError = "plugin process is not running"
		}
	}
	return st
}
