package pluginmanager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// ListRepositories returns the configured repositories in saved order.
func (m *Manager) ListRepositories(ctx context.Context) ([]Repository, error) {
	if m == nil || m.store == nil {
		return []Repository{}, nil
	}
	raw, ok, err := m.store.GetSetting(ctx, SettingRepositories)
	if err != nil {
		return nil, fmt.Errorf("pluginmanager: reading repositories: %w", err)
	}
	if !ok || strings.TrimSpace(raw) == "" {
		return []Repository{}, nil
	}
	var repos []Repository
	if err := json.Unmarshal([]byte(raw), &repos); err != nil {
		return nil, fmt.Errorf("pluginmanager: decoding repositories: %w", err)
	}
	if repos == nil {
		repos = []Repository{}
	}
	return repos, nil
}

// SaveRepositories validates and replaces the repository list.
func (m *Manager) SaveRepositories(ctx context.Context, repos []Repository) ([]Repository, error) {
	if m == nil || m.store == nil {
		return nil, errors.New("pluginmanager: store is required")
	}
	if len(repos) > 50 {
		return nil, validationErrorf("items", "at most 50 repositories are allowed")
	}
	seen := map[string]bool{}
	clean := make([]Repository, 0, len(repos))
	for i, repo := range repos {
		valid, err := ValidateRepository(repo)
		if err != nil {
			var ve *ValidationError
			if errors.As(err, &ve) {
				ve.Field = fmt.Sprintf("items[%d].%s", i, ve.Field)
			}
			return nil, err
		}
		key := strings.ToLower(valid.URL)
		if seen[key] {
			return nil, validationErrorf(fmt.Sprintf("items[%d].url", i), "duplicate repository URL")
		}
		seen[key] = true
		clean = append(clean, valid)
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return nil, fmt.Errorf("pluginmanager: encoding repositories: %w", err)
	}
	if err := m.store.SetSetting(ctx, SettingRepositories, string(raw)); err != nil {
		return nil, fmt.Errorf("pluginmanager: saving repositories: %w", err)
	}
	return clean, nil
}

// PluginConfig returns a plugin's stored raw config.
func (m *Manager) PluginConfig(ctx context.Context, id string) (json.RawMessage, bool, error) {
	if m == nil || m.store == nil {
		return nil, false, nil
	}
	raw, ok, err := m.store.GetSetting(ctx, SettingPluginConfigPrefix+id)
	if err != nil {
		return nil, false, fmt.Errorf("pluginmanager: reading config for %q: %w", id, err)
	}
	if !ok || strings.TrimSpace(raw) == "" {
		return nil, false, nil
	}
	if !json.Valid([]byte(raw)) {
		return nil, false, fmt.Errorf("pluginmanager: stored config for %q is not valid JSON", id)
	}
	return json.RawMessage(raw), true, nil
}

// ConfigUpdatedAt returns the last stored-config timestamp for id, if any.
func (m *Manager) ConfigUpdatedAt(ctx context.Context, id string) (*time.Time, error) {
	if m == nil || m.store == nil {
		return nil, nil
	}
	raw, ok, err := m.store.GetSetting(ctx, settingConfigUpdatedPrefix+id)
	if err != nil {
		return nil, fmt.Errorf("pluginmanager: reading config timestamp for %q: %w", id, err)
	}
	if !ok || strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
	if err != nil {
		return nil, nil
	}
	utc := t.UTC()
	return &utc, nil
}

// SavePluginConfig stores raw initialization config for id and notifies
// listeners outside any manager lock. Secrets are never logged.
func (m *Manager) SavePluginConfig(ctx context.Context, id string, raw json.RawMessage) error {
	if m == nil || m.store == nil {
		return errors.New("pluginmanager: store is required")
	}
	if err := ValidatePluginID(id); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || !json.Valid([]byte(trimmed)) {
		return validationErrorf("config", "must be valid JSON")
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil || obj == nil {
		return validationErrorf("config", "must be a JSON object")
	}
	if err := m.store.SetSetting(ctx, SettingPluginConfigPrefix+id, trimmed); err != nil {
		return fmt.Errorf("pluginmanager: saving config for %q: %w", id, err)
	}
	if err := m.store.SetSetting(ctx, settingConfigUpdatedPrefix+id, m.now().UTC().Format(time.RFC3339)); err != nil {
		return fmt.Errorf("pluginmanager: saving config timestamp for %q: %w", id, err)
	}
	m.reloadInstalledIfPresent(ctx, id)
	m.notifyConfigChange(ctx, id)
	return nil
}

// DeletePluginConfig removes stored config for id. Removing an absent config
// succeeds.
func (m *Manager) DeletePluginConfig(ctx context.Context, id string) error {
	if m == nil || m.store == nil {
		return errors.New("pluginmanager: store is required")
	}
	if err := m.store.SetSetting(ctx, SettingPluginConfigPrefix+id, ""); err != nil {
		return fmt.Errorf("pluginmanager: clearing config for %q: %w", id, err)
	}
	if err := m.store.SetSetting(ctx, settingConfigUpdatedPrefix+id, ""); err != nil {
		return fmt.Errorf("pluginmanager: clearing config timestamp for %q: %w", id, err)
	}
	m.reloadInstalledIfPresent(ctx, id)
	m.notifyConfigChange(ctx, id)
	return nil
}

func (m *Manager) reloadInstalledIfPresent(ctx context.Context, id string) {
	r := m.runtimeByID(id)
	if r == nil {
		return
	}
	if err := r.reload(ctx, m.pluginConfigRaw(ctx, id)); err != nil {
		logPluginError("reloading plugin "+id, err)
	}
}

// AddConfigListener registers fn for config mutations of id (empty id means
// every plugin).
func (m *Manager) AddConfigListener(id string, fn func(context.Context)) {
	if m == nil || fn == nil {
		return
	}
	m.mu.Lock()
	m.listeners[id] = append(m.listeners[id], fn)
	m.mu.Unlock()
}

func (m *Manager) notifyConfigChange(ctx context.Context, id string) {
	m.mu.RLock()
	fns := append([]func(context.Context){}, m.listeners[id]...)
	fns = append(fns, m.listeners[""]...)
	m.mu.RUnlock()
	for _, fn := range fns {
		fn(ctx)
	}
}

// ConfigState returns the non-secret TMDB configuration state. It is used by
// the native API; the effective key never leaves this package except in the
// initialization config handed to the plugin subprocess.
func (m *Manager) ConfigState(ctx context.Context, fallbackAPIKey, fallbackConfig string) (ConfigState, error) {
	state := ConfigState{PluginID: "tmdb", Source: "none"}
	var storedKey, storedBase string
	if raw, ok, err := m.PluginConfig(ctx, "tmdb"); err != nil {
		return state, err
	} else if ok {
		var c struct {
			APIKey  string `json:"api_key"`
			BaseURL string `json:"base_url"`
		}
		if err := json.Unmarshal(raw, &c); err == nil {
			storedKey = strings.TrimSpace(c.APIKey)
			storedBase = strings.TrimSpace(c.BaseURL)
		}
	}
	if storedKey != "" {
		state.Configured = true
		state.APIKeySet = true
		state.Source = "database"
		state.BaseURL = storedBase
		if t, err := m.ConfigUpdatedAt(ctx, "tmdb"); err == nil && t != nil {
			s := t.Format(time.RFC3339)
			state.UpdatedAt = &s
		}
		return state, nil
	}
	// Fallback flag/env config is parsed here only for its non-secret fields.
	key := strings.TrimSpace(fallbackAPIKey)
	baseURL := ""
	if strings.TrimSpace(fallbackConfig) != "" {
		var c struct {
			APIKey  string `json:"api_key"`
			BaseURL string `json:"base_url"`
		}
		if err := json.Unmarshal([]byte(fallbackConfig), &c); err == nil {
			if key == "" {
				key = strings.TrimSpace(c.APIKey)
			}
			baseURL = strings.TrimSpace(c.BaseURL)
		}
	}
	if key != "" {
		state.Configured = true
		state.APIKeySet = true
		state.Source = "environment"
		state.BaseURL = baseURL
	}
	return state, nil
}

// EffectiveTMDBConfig merges a stored database config over the flag/env
// fallback and returns the raw initialize config and whether an API key is
// present. The key itself is not logged.
func (m *Manager) EffectiveTMDBConfig(ctx context.Context, fallbackRaw string) (json.RawMessage, bool) {
	if m != nil {
		if raw, ok, err := m.PluginConfig(ctx, "tmdb"); err == nil && ok {
			var c struct {
				APIKey string `json:"api_key"`
			}
			if json.Unmarshal(raw, &c) == nil && strings.TrimSpace(c.APIKey) != "" {
				return raw, true
			}
		}
	}
	if strings.TrimSpace(fallbackRaw) == "" {
		return json.RawMessage("{}"), false
	}
	var c struct {
		APIKey string `json:"api_key"`
	}
	if json.Unmarshal([]byte(fallbackRaw), &c) != nil || strings.TrimSpace(c.APIKey) == "" {
		return json.RawMessage("{}"), false
	}
	return json.RawMessage(fallbackRaw), true
}

// RepositoryNames returns sorted names for diagnostics/tests.
func RepositoryNames(repos []Repository) []string {
	out := make([]string, 0, len(repos))
	for _, r := range repos {
		out = append(out, r.Name)
	}
	sort.Strings(out)
	return out
}
