package bundled

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafaelvieiras/tinyfin/internal/plugin"
)

// TMDB is the bundled TMDB metadata plugin name.
const TMDB = "tmdb"

// CommandName is the server subcommand that enters plugin mode.
const CommandName = "plugin"

// Names returns the bundled plugin names in a caller-safe copy.
func Names() []string {
	return []string{TMDB}
}

// Command returns the arguments that make a Tinyfin executable serve the
// named bundled plugin.
func Command(name string) []string {
	return []string{CommandName, name}
}

// Serve runs the named bundled plugin protocol on stdin/stdout until
// shutdown, EOF or context cancellation.
func Serve(ctx context.Context, name string) error {
	switch name {
	case TMDB:
		return plugin.Serve(ctx, tmdbServeConfig())
	default:
		return fmt.Errorf("plugin: unknown bundled plugin %q (available: %s)", name, strings.Join(Names(), ", "))
	}
}
