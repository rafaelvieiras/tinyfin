package native

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
	"github.com/rafaelvieiras/tinyfin/internal/scopes"
)

type pluginResponseDTO struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Name        string     `json:"name"`
	DisplayName string     `json:"display_name"`
	Description string     `json:"description"`
	Mode        string     `json:"mode"`
	Source      string     `json:"source"`
	Status      string     `json:"status"`
	Executable  string     `json:"executable"`
	Version     string     `json:"version"`
	Protocol    int        `json:"protocol"`
	Restartable bool       `json:"restartable"`
	Restarts    int        `json:"restarts"`
	StartedAt   *time.Time `json:"started_at"`
	LastError   string     `json:"last_error"`
}

type pluginsDTO struct {
	Items []pluginResponseDTO `json:"items"`
}

func addPluginFixture(e *nativeTestEnv, restartErr error) *int {
	calls := 0
	started := time.Date(2026, 12, 24, 12, 30, 0, 0, time.UTC)
	state := "failed"
	lastErr := "starting plugin: missing executable"
	restarts := 0
	e.plugins.Register(pluginregistry.Entry{
		ID:          "tmdb",
		Kind:        "metadata",
		Name:        "tmdb",
		DisplayName: "TMDB",
		Description: "Fetch metadata from TMDB.",
		Status: func() pluginregistry.Status {
			return pluginregistry.Status{
				State: state, Mode: "subprocess", Source: "configured",
				Executable: "/opt/tinyfin/plugins/tinyfin-plugin-tmdb",
				Version:    "1", Protocol: 1, Restarts: restarts,
				LastError: lastErr, StartedAt: &started,
			}
		},
		Restart: func(ctx context.Context) error {
			calls++
			if restartErr != nil {
				lastErr = restartErr.Error()
				return restartErr
			}
			state, lastErr = "ready", ""
			restarts++
			return nil
		},
	})
	return &calls
}

func TestPluginsRoutesAdminSessionAndKey(t *testing.T) {
	e := newNativeEnv(t)
	addPluginFixture(e, nil)
	adminSess := sessionHeader(e.adminT)

	status, _, raw := e.do(http.MethodGet, "/v1/plugins", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /v1/plugins = %d %s", status, raw)
	}
	var list pluginsDTO
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatalf("decode plugins: %v (%s)", err, raw)
	}
	if len(list.Items) != 1 {
		t.Fatalf("plugins items = %+v", list.Items)
	}
	got := list.Items[0]
	if got.ID != "tmdb" || got.Kind != "metadata" || got.DisplayName != "TMDB" ||
		got.Mode != "subprocess" || got.Source != "configured" || got.Status != "failed" ||
		got.Version != "1" || got.Protocol != 1 || !got.Restartable || got.Restarts != 0 ||
		got.StartedAt == nil || got.LastError == "" {
		t.Fatalf("plugin item = %+v", got)
	}

	status, _, raw = e.do(http.MethodGet, "/v1/plugins/tmdb", adminSess, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"id":"tmdb"`) {
		t.Fatalf("GET /v1/plugins/tmdb = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/plugins/missing", adminSess, nil)
	if status != http.StatusNotFound || decodeProblem(t, raw).Code != CodeNotFound {
		t.Fatalf("missing plugin = %d %s", status, raw)
	}

	// A native key needs system:read for the list and gets its denial
	// recorded in the usage trail.
	_, readKey, status, raw := e.createKey(adminSess, "plugin-reader", []string{scopes.SystemRead}, "")
	if status != http.StatusCreated {
		t.Fatalf("create system:read key = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/plugins", e.bearer(readKey), nil)
	if status != http.StatusOK {
		t.Fatalf("GET /v1/plugins with system:read key = %d %s", status, raw)
	}
	_, catalogKey, status, raw := e.createKey(adminSess, "catalog-only", []string{scopes.CatalogRead}, "")
	if status != http.StatusCreated {
		t.Fatalf("create catalog:read key = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/plugins", e.bearer(catalogKey), nil)
	if status != http.StatusForbidden || decodeProblem(t, raw).Code != CodeScopeNotGrantable {
		t.Fatalf("GET /v1/plugins without scope = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/plugins", sessionHeader(e.userT), nil)
	if status != http.StatusForbidden || decodeProblem(t, raw).Code != CodeScopeNotGrantable {
		t.Fatalf("GET /v1/plugins non-admin session = %d %s", status, raw)
	}
}

func TestPluginsRestartAndErrors(t *testing.T) {
	e := newNativeEnv(t)
	calls := addPluginFixture(e, nil)
	adminSess := sessionHeader(e.adminT)

	status, _, raw := e.do(http.MethodPost, "/v1/plugins/tmdb/restart", adminSess, nil)
	if status != http.StatusOK || *calls != 1 {
		t.Fatalf("POST restart = %d %s calls=%d", status, raw, *calls)
	}
	var snap pluginResponseDTO
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatalf("decode restart: %v (%s)", err, raw)
	}
	if snap.Status != "ready" || snap.Restarts != 1 || snap.LastError != "" {
		t.Fatalf("restart snapshot = %+v", snap)
	}

	status, _, raw = e.do(http.MethodPost, "/v1/plugins/tmdb/restart", sessionHeader(e.userT), nil)
	if status != http.StatusForbidden || decodeProblem(t, raw).Code != CodeScopeNotGrantable {
		t.Fatalf("restart non-admin session = %d %s", status, raw)
	}
	_, readKey, _, _ := e.createKey(adminSess, "plugin-restart-read", []string{scopes.SystemRead}, "")
	status, _, raw = e.do(http.MethodPost, "/v1/plugins/tmdb/restart", e.bearer(readKey), nil)
	if status != http.StatusForbidden || decodeProblem(t, raw).Code != CodeScopeNotGrantable {
		t.Fatalf("restart with system:read key = %d %s", status, raw)
	}
	_, writeKey, _, _ := e.createKey(adminSess, "plugin-restart-write", []string{scopes.SystemWrite}, "")
	status, _, raw = e.do(http.MethodPost, "/v1/plugins/tmdb/restart", e.bearer(writeKey), nil)
	if status != http.StatusOK || *calls != 2 {
		t.Fatalf("restart with system:write key = %d %s calls=%d", status, raw, *calls)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/plugins/missing", adminSess, nil)
	status, _, raw = e.do(http.MethodPost, "/v1/plugins/missing/restart", adminSess, nil)
	if status != http.StatusNotFound || decodeProblem(t, raw).Code != CodeNotFound {
		t.Fatalf("restart missing = %d %s", status, raw)
	}

	// Non-restartable entry.
	e.plugins.Register(pluginregistry.Entry{
		ID: "builtin", Kind: "metadata", Name: "builtin", DisplayName: "Builtin", Description: "d",
		Status: func() pluginregistry.Status { return pluginregistry.Status{State: "ready", Mode: "in-process"} },
	})
	status, _, raw = e.do(http.MethodPost, "/v1/plugins/builtin/restart", adminSess, nil)
	if status != http.StatusConflict || decodeProblem(t, raw).Code != CodeConflict {
		t.Fatalf("restart builtin = %d %s", status, raw)
	}

	// Failed restart maps to internal_error and keeps the failed status.
	boom := errors.New("restart failed")
	brokenState := "ready"
	e.plugins.Register(pluginregistry.Entry{
		ID: "broken", Kind: "metadata", Name: "broken", DisplayName: "Broken", Description: "d",
		Status: func() pluginregistry.Status {
			s := pluginregistry.Status{State: brokenState}
			if brokenState == "failed" {
				s.LastError = boom.Error()
			}
			return s
		},
		Restart: func(ctx context.Context) error {
			brokenState = "failed"
			return boom
		},
	})
	status, _, raw = e.do(http.MethodPost, "/v1/plugins/broken/restart", adminSess, nil)
	if status != http.StatusInternalServerError || decodeProblem(t, raw).Code != CodeInternalError {
		t.Fatalf("restart failing entry = %d %s", status, raw)
	}
	status, _, _ = e.do(http.MethodPost, "/v1/plugins/tmdb", adminSess, nil)
	if status != http.StatusMethodNotAllowed {
		t.Fatalf("POST /v1/plugins/tmdb = %d, want 405", status)
	}
}
