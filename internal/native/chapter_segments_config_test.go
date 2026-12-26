package native

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/mediasegments"
	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
)

func TestNativeChapterSegmentsConfigRoutes(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	userSess := sessionHeader(e.userT)
	e.plugins.Register(pluginregistry.Entry{
		ID: mediasegments.PluginID, Kind: "mediasegment", Name: mediasegments.PluginID,
		DisplayName: mediasegments.ProviderName, Description: "d", Developer: "Tinyfin",
		Category: "General", Repository: "Bundled", Configurable: true,
		Status: func() pluginregistry.Status {
			return pluginregistry.Status{State: "ready", Mode: "in-process", Source: "built-in"}
		},
	})

	status, _, raw := e.do(http.MethodGet, "/v1/plugins/chapter-segments/config", adminSess, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"configured":false`) ||
		!strings.Contains(string(raw), `"intro":"intro|opening|^OP$"`) {
		t.Fatalf("initial chapter config = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/plugins/chapter-segments/config", userSess, nil)
	if status != http.StatusForbidden {
		t.Fatalf("non-admin chapter config = %d %s", status, raw)
	}

	status, _, raw = e.do(http.MethodPut, "/v1/plugins/chapter-segments/config", adminSess, map[string]any{
		"intro": "[unclosed",
	})
	if status != http.StatusUnprocessableEntity || decodeProblem(t, raw).Code != CodeValidation ||
		!strings.Contains(string(raw), `"field":"intro"`) {
		t.Fatalf("invalid regex = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodPut, "/v1/plugins/chapter-segments/config", adminSess, map[string]any{
		"intro": "Opening", "commercial": nil,
	})
	if status != http.StatusOK || !strings.Contains(string(raw), `"configured":true`) ||
		!strings.Contains(string(raw), `"intro":"Opening"`) || !strings.Contains(string(raw), `"commercial":""`) ||
		!strings.Contains(string(raw), `"preview":"preview|next time on|next on|sneak peek"`) ||
		!strings.Contains(string(raw), `"updated_at":`) {
		t.Fatalf("valid chapter config = %d %s", status, raw)
	}
	stored, ok, err := e.manager.PluginConfig(context.Background(), mediasegments.PluginID)
	if err != nil || !ok || !strings.Contains(string(stored), `"intro":"Opening"`) || !strings.Contains(string(stored), `"commercial":""`) {
		t.Fatalf("stored chapter config = %s ok=%v err=%v", stored, ok, err)
	}
	// Non-string and invalid later updates leave the stored config intact.
	status, _, raw = e.do(http.MethodPut, "/v1/plugins/chapter-segments/config", adminSess, map[string]any{
		"preview": 3,
	})
	if status != http.StatusUnprocessableEntity || !strings.Contains(string(raw), `"field":"preview"`) {
		t.Fatalf("non-string preview = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodPut, "/v1/plugins/chapter-segments/config", adminSess, map[string]any{
		"outro": "(?=bad)",
	})
	if status != http.StatusUnprocessableEntity || !strings.Contains(string(raw), `"field":"outro"`) {
		t.Fatalf("lookahead regex = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodPut, "/v1/plugins/chapter-segments/config", adminSess, map[string]any{
		"recap": "Previously",
	})
	if status != http.StatusOK || !strings.Contains(string(raw), `"recap":"Previously"`) || !strings.Contains(string(raw), `"intro":"Opening"`) {
		t.Fatalf("partial update = %d %s", status, raw)
	}

	status, _, raw = e.do(http.MethodDelete, "/v1/plugins/chapter-segments/config", adminSess, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"configured":false`) ||
		!strings.Contains(string(raw), `"intro":"intro|opening|^OP$"`) {
		t.Fatalf("delete chapter config = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodDelete, "/v1/plugins/chapter-segments/config", adminSess, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"configured":false`) {
		t.Fatalf("delete absent chapter config = %d %s", status, raw)
	}
}
