package pluginmanager

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

func (m *Manager) isBundledID(id string) bool {
	if m == nil || m.registry == nil {
		return false
	}
	snap, ok := m.registry.Get(id)
	return ok && !snap.CanUninstall
}

func safeFilename(raw, fallback string) string {
	name := path.Base(strings.TrimSpace(raw))
	if name == "." || name == "/" || name == "" {
		name = fallback
	}
	var b strings.Builder
	for _, c := range name {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '-', c == '_':
			b.WriteRune(c)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), ".")
	if out == "" {
		out = fallback
	}
	if len(out) > 128 {
		out = out[:128]
	}
	return out
}

func (m *Manager) downloadTemp(ctx context.Context, srcURL, expectedChecksum string) (string, string, error) {
	if m.pluginsDir == "" {
		return "", "", errors.New("pluginmanager: data directory is not configured")
	}
	if err := m.ensurePluginDir(); err != nil {
		return "", "", err
	}
	u, err := url.Parse(srcURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "", validationErrorf("source_url", "must be an http or https URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srcURL, nil)
	if err != nil {
		return "", "", err
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("downloading plugin: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("downloading plugin: HTTP %d", resp.StatusCode)
	}
	tmp, err := os.CreateTemp(m.pluginsDir, ".plugin-download-*")
	if err != nil {
		return "", "", fmt.Errorf("pluginmanager: creating temporary file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	h := sha256.New()
	n, copyErr := copyLimited(io.MultiWriter(tmp, h), resp.Body, m.maxBytes)
	if copyErr != nil {
		cleanup()
		if errors.Is(copyErr, ErrTooLarge) {
			return "", "", ErrTooLarge
		}
		return "", "", fmt.Errorf("pluginmanager: downloading plugin: %w", copyErr)
	}
	if n == 0 {
		cleanup()
		return "", "", errors.New("pluginmanager: downloaded file is empty")
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", "", err
	}
	got := "sha256:" + hex.EncodeToString(h.Sum(nil))
	want, err := NormalizeChecksum(expectedChecksum)
	if err != nil {
		_ = os.Remove(tmpName)
		return "", "", err
	}
	if got != want {
		_ = os.Remove(tmpName)
		return "", "", fmt.Errorf("%w: want %s, got %s", ErrChecksum, want, got)
	}
	return tmpName, got, nil
}

func (m *Manager) writeUploadTemp(r io.Reader, id string) (string, string, error) {
	if m.pluginsDir == "" {
		return "", "", errors.New("pluginmanager: data directory is not configured")
	}
	if err := m.ensurePluginDir(); err != nil {
		return "", "", err
	}
	tmp, err := os.CreateTemp(m.pluginsDir, ".plugin-upload-*")
	if err != nil {
		return "", "", fmt.Errorf("pluginmanager: creating temporary file: %w", err)
	}
	tmpName := tmp.Name()
	h := sha256.New()
	_, copyErr := copyLimited(io.MultiWriter(tmp, h), r, m.maxBytes)
	if copyErr != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		if errors.Is(copyErr, ErrTooLarge) {
			return "", "", ErrTooLarge
		}
		return "", "", fmt.Errorf("pluginmanager: saving upload: %w", copyErr)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", "", err
	}
	info, err := os.Stat(tmpName)
	if err != nil || info.Size() == 0 {
		_ = os.Remove(tmpName)
		if err == nil {
			err = errors.New("uploaded file is empty")
		}
		return "", "", err
	}
	return tmpName, "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// placeTemp moves a verified temporary executable to its final path and
// returns the absolute path.
func (m *Manager) placeTemp(tmpName, id, version, filename string) (string, error) {
	dir := m.pluginsPath(id, version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("pluginmanager: creating plugin directory: %w", err)
	}
	target := filepath.Join(dir, safeFilename(filename, safeFilename(id, "plugin")))
	if err := os.Chmod(tmpName, 0o755); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("pluginmanager: moving plugin executable: %w", err)
	}
	return target, nil
}

func (m *Manager) activateInstalled(ctx context.Context, meta storage.InstalledPlugin) (storage.InstalledPlugin, error) {
	now := m.now().UTC()
	oldRow, hadOld, err := m.store.GetInstalledPlugin(ctx, meta.ID)
	if err != nil {
		return meta, err
	}
	if hadOld {
		if meta.InstalledAt.IsZero() {
			meta.InstalledAt = oldRow.InstalledAt
		}
		meta.Enabled = oldRow.Enabled
	}
	if meta.InstalledAt.IsZero() {
		meta.InstalledAt = now
	}
	meta.UpdatedAt = now
	if err := m.store.UpsertInstalledPlugin(ctx, meta); err != nil {
		return meta, err
	}
	oldRuntime := m.runtimeByID(meta.ID)
	if oldRuntime != nil {
		_ = oldRuntime.stop()
		m.registry.Unregister(meta.ID)
		m.mu.Lock()
		delete(m.runtimes, meta.ID)
		m.mu.Unlock()
	}
	r := &runtimePlugin{manager: m, meta: meta}
	if meta.Enabled {
		if err := r.start(ctx, m.pluginConfigRaw(ctx, meta.ID), false); err != nil {
			logPluginError("starting installed plugin "+meta.ID, err)
		}
	}
	m.mu.Lock()
	m.runtimes[meta.ID] = r
	m.mu.Unlock()
	m.register(r)
	if hadOld {
		oldDir := filepath.Dir(oldRow.ExecutablePath)
		newDir := filepath.Dir(meta.ExecutablePath)
		if oldDir != newDir {
			_ = m.removeDirInsidePlugins(oldDir)
		}
	}
	return meta, nil
}

// Install finds a package version in the configured catalog, downloads and
// verifies it, and starts it. A failure before activation keeps any previous
// installation intact.
func (m *Manager) Install(ctx context.Context, id, version, repositoryURL string) (storage.InstalledPlugin, error) {
	if m == nil {
		return storage.InstalledPlugin{}, errors.New("pluginmanager: manager is nil")
	}
	if err := ValidatePluginID(id); err != nil {
		return storage.InstalledPlugin{}, err
	}
	if m.isBundledID(id) {
		return storage.InstalledPlugin{}, ErrBundled
	}
	catalog, err := m.Catalog(ctx)
	if err != nil {
		return storage.InstalledPlugin{}, err
	}
	var pkg *CatalogPackage
	for i := range catalog.Items {
		p := &catalog.Items[i]
		if p.ID != id {
			continue
		}
		if strings.TrimSpace(repositoryURL) != "" && p.RepositoryURL != strings.TrimSpace(repositoryURL) {
			continue
		}
		pkg = p
		break
	}
	if pkg == nil {
		return storage.InstalledPlugin{}, ErrNotFound
	}
	var chosen *CatalogVersion
	if strings.TrimSpace(version) == "" {
		chosen = &pkg.Versions[0]
	} else {
		for i := range pkg.Versions {
			if pkg.Versions[i].Version == version {
				chosen = &pkg.Versions[i]
				break
			}
		}
	}
	if chosen == nil {
		return storage.InstalledPlugin{}, ErrNotFound
	}
	tmp, checksum, err := m.downloadTemp(ctx, chosen.SourceURL, chosen.Checksum)
	if err != nil {
		return storage.InstalledPlugin{}, err
	}
	filename := safeFilename(path.Base(chosen.SourceURL), safeFilename(pkg.ID, "plugin"))
	target, err := m.placeTemp(tmp, pkg.ID, chosen.Version, filename)
	if err != nil {
		return storage.InstalledPlugin{}, err
	}
	meta := storage.InstalledPlugin{
		ID: pkg.ID, Name: pkg.Name, Version: chosen.Version, Developer: pkg.Developer,
		Description: pkg.Description, Category: pkg.Category, ImageURL: pkg.ImageURL,
		Repository: pkg.Repository, RepositoryURL: pkg.RepositoryURL, Changelog: chosen.Changelog,
		ExecutablePath: target, Checksum: checksum, Enabled: true,
	}
	return m.activateInstalled(ctx, meta)
}

func validateUploadMetadata(meta *UploadMetadata) error {
	meta.ID = strings.TrimSpace(meta.ID)
	meta.Name = strings.TrimSpace(meta.Name)
	meta.Version = strings.TrimSpace(meta.Version)
	if err := ValidatePluginID(meta.ID); err != nil {
		return err
	}
	if meta.Name == "" {
		return validationErrorf("name", "is required")
	}
	if len(meta.Name) > 120 {
		return validationErrorf("name", "must be at most 120 characters")
	}
	if err := ValidateVersion(meta.Version); err != nil {
		return err
	}
	if strings.TrimSpace(meta.ImageURL) != "" {
		u, err := url.ParseRequestURI(strings.TrimSpace(meta.ImageURL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return validationErrorf("image_url", "must be an http or https URL")
		}
		meta.ImageURL = strings.TrimSpace(meta.ImageURL)
	}
	meta.Developer = strings.TrimSpace(meta.Developer)
	meta.Description = strings.TrimSpace(meta.Description)
	meta.Changelog = strings.TrimSpace(meta.Changelog)
	meta.Category = NormalizeCategory(meta.Category)
	return nil
}

// Upload stores an uploaded executable and starts it with the given metadata.
func (m *Manager) Upload(ctx context.Context, meta UploadMetadata, r io.Reader) (storage.InstalledPlugin, error) {
	if m == nil {
		return storage.InstalledPlugin{}, errors.New("pluginmanager: manager is nil")
	}
	if err := validateUploadMetadata(&meta); err != nil {
		return storage.InstalledPlugin{}, err
	}
	if m.isBundledID(meta.ID) {
		return storage.InstalledPlugin{}, ErrBundled
	}
	tmp, checksum, err := m.writeUploadTemp(r, meta.ID)
	if err != nil {
		return storage.InstalledPlugin{}, err
	}
	filename := safeFilename(meta.Filename, safeFilename(meta.ID, "plugin"))
	target, err := m.placeTemp(tmp, meta.ID, meta.Version, filename)
	if err != nil {
		return storage.InstalledPlugin{}, err
	}
	row := storage.InstalledPlugin{
		ID: meta.ID, Name: meta.Name, Version: meta.Version, Developer: meta.Developer,
		Description: meta.Description, Category: meta.Category, ImageURL: meta.ImageURL,
		Repository: "Uploaded", RepositoryURL: "", Changelog: meta.Changelog,
		ExecutablePath: target, Checksum: checksum, Enabled: true,
	}
	return m.activateInstalled(ctx, row)
}

// Uninstall removes an external plugin, its files, row and registry entry.
func (m *Manager) Uninstall(ctx context.Context, id string) error {
	if m == nil {
		return ErrNotFound
	}
	if m.isBundledID(id) {
		return ErrBundled
	}
	row, ok, err := m.store.GetInstalledPlugin(ctx, id)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	if old := m.runtimeByID(id); old != nil {
		_ = old.stop()
		m.registry.Unregister(id)
		m.mu.Lock()
		delete(m.runtimes, id)
		m.mu.Unlock()
	} else {
		m.registry.Unregister(id)
	}
	if err := m.store.DeleteInstalledPlugin(ctx, id); err != nil && !errors.Is(err, storage.ErrPluginNotFound) {
		return err
	}
	// Stored configuration belongs to the installed plugin and is removed too.
	_ = m.store.SetSetting(ctx, SettingPluginConfigPrefix+id, "")
	_ = m.store.SetSetting(ctx, settingConfigUpdatedPrefix+id, "")
	if m.pluginsDir != "" {
		_ = m.removeDirInsidePlugins(m.pluginsPath(id))
	}
	_ = row
	return nil
}
