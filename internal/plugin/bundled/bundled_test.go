package bundled

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestNamesAndCommand(t *testing.T) {
	names := Names()
	if len(names) != 1 || names[0] != TMDB {
		t.Fatalf("Names() = %v, want [%s]", names, TMDB)
	}
	names[0] = "mutated"
	if got := Names(); len(got) != 1 || got[0] != TMDB {
		t.Fatalf("Names() is not isolated from caller mutation: %v", got)
	}
	args := Command(TMDB)
	if len(args) != 2 || args[0] != "plugin" || args[1] != TMDB {
		t.Fatalf("Command(%q) = %v", TMDB, args)
	}
}

func TestServeUnknownPlugin(t *testing.T) {
	err := Serve(context.Background(), "missing")
	if err == nil || !strings.Contains(err.Error(), "missing") || !strings.Contains(err.Error(), TMDB) {
		t.Fatalf("Serve(missing) = %v, want an error naming the plugin and %s", err, TMDB)
	}
}

func TestTMDBConfigurationValidation(t *testing.T) {
	cfg := tmdbServeConfig()
	if cfg.Name != TMDB || cfg.Version == "" {
		t.Fatalf("tmdb serve config = name %q version %q", cfg.Name, cfg.Version)
	}
	if err := cfg.Configure(context.Background(), json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "api_key") {
		t.Fatalf("Configure(missing api_key) = %v", err)
	}
	if err := cfg.Configure(context.Background(), json.RawMessage(`{"api_key":"test-key"}`)); err != nil {
		t.Fatalf("Configure(api_key) = %v", err)
	}
}
