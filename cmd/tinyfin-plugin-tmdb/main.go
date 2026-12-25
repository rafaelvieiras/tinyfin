// Command tinyfin-plugin-tmdb runs the TMDB metadata plugin as a standalone
// executable. The Tinyfin server embeds the same plugin implementation
// (docs/20-bundled-plugins.md) and runs it with `tinyfin plugin tmdb`; this
// command remains for external hosts and protocol tests.
package main

import (
	"context"
	"log"
	"os"

	"github.com/rafaelvieiras/tinyfin/internal/plugin/bundled"
)

func main() {
	if err := bundled.Serve(context.Background(), bundled.TMDB); err != nil {
		log.Printf("tinyfin-plugin-tmdb: %v", err)
		os.Exit(1)
	}
}
