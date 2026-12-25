package storage

import (
	"context"
	"errors"
	"time"
)

// ErrPluginNotFound reports that no installed plugin row has the requested id.
var ErrPluginNotFound = errors.New("storage: plugin not found")

// InstalledPlugin is one external plugin installed by the native plugin
// manager (docs/21-plugin-manager.md). Bundled plugins are not stored here.
type InstalledPlugin struct {
	ID             string
	Name           string
	Version        string
	Developer      string
	Description    string
	Category       string
	ImageURL       string
	Repository     string
	RepositoryURL  string
	Changelog      string
	ExecutablePath string
	Checksum       string
	Enabled        bool
	InstalledAt    time.Time
	UpdatedAt      time.Time
}

// PluginStore persists external installed plugins.
type PluginStore interface {
	ListInstalledPlugins(ctx context.Context) ([]InstalledPlugin, error)
	GetInstalledPlugin(ctx context.Context, id string) (InstalledPlugin, bool, error)
	UpsertInstalledPlugin(ctx context.Context, plugin InstalledPlugin) error
	DeleteInstalledPlugin(ctx context.Context, id string) error
}
