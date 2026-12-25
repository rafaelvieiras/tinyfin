package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"

	"github.com/rafaelvieiras/tinyfin/internal/plugin/bundled"
)

// runBundledPlugin handles the `tinyfin plugin <name>` entry point used by
// the host to start a bundled plugin in a child process. It returns true when
// the arguments selected plugin mode, so callers exit before server setup.
func runBundledPlugin(args []string) (bool, error) {
	if len(args) == 0 || args[0] != bundled.CommandName {
		return false, nil
	}
	if len(args) != 2 {
		return true, fmt.Errorf("usage: tinyfin %s <name>", bundled.CommandName)
	}
	return true, bundled.Serve(context.Background(), args[1])
}

// resolveMetadataPlugin selects the metadata plugin configuration from the
// explicit flag and TMDB key (docs/18, docs/20). Empty explicit path with a
// key selects the bundled plugin in this executable; an explicit path wins;
// no key disables enrichment.
func resolveMetadataPlugin(explicitPath, apiKey string) (path string, args []string, config string, bundledPlugin bool) {
	config = ""
	if apiKey != "" {
		raw, err := json.Marshal(map[string]string{"api_key": apiKey})
		if err != nil {
			log.Fatalf("tinyfin: encoding metadata plugin config: %v", err)
		}
		config = string(raw)
	}
	if explicitPath != "" {
		return explicitPath, nil, config, false
	}
	exe, err := os.Executable()
	if err != nil {
		log.Printf("tinyfin: locating bundled metadata plugin executable: %v; using the in-process provider", err)
		return "", nil, config, false
	}
	return exe, bundled.Command(bundled.TMDB), config, true
}
