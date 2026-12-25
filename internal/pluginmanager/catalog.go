package pluginmanager

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const maxManifestBytes = 4 << 20

type manifestFile struct {
	Name     string            `json:"name"`
	Packages []manifestPackage `json:"packages"`
}

type manifestPackage struct {
	GUID        string            `json:"guid"`
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Owner       string            `json:"owner"`
	Developer   string            `json:"developer"`
	Description string            `json:"description"`
	Overview    string            `json:"overview"`
	Category    string            `json:"category"`
	ImageURL    string            `json:"imageUrl"`
	ImageURLAlt string            `json:"image_url"`
	Versions    []manifestVersion `json:"versions"`
}

type manifestVersion struct {
	Version      string `json:"version"`
	Changelog    string `json:"changelog"`
	Timestamp    string `json:"timestamp"`
	TargetABI    string `json:"targetAbi"`
	SourceURL    string `json:"sourceUrl"`
	SourceURLAlt string `json:"source_url"`
	Checksum     string `json:"checksum"`
	Protocol     int    `json:"protocol"`
}

func (p manifestPackage) id() string {
	if strings.TrimSpace(p.ID) != "" {
		return strings.TrimSpace(p.ID)
	}
	return strings.TrimSpace(p.GUID)
}

func (p manifestPackage) developer() string {
	if strings.TrimSpace(p.Owner) != "" {
		return strings.TrimSpace(p.Owner)
	}
	return strings.TrimSpace(p.Developer)
}

func (p manifestPackage) description() string {
	if strings.TrimSpace(p.Description) != "" {
		return strings.TrimSpace(p.Description)
	}
	return strings.TrimSpace(p.Overview)
}

func (p manifestPackage) imageURL() string {
	if strings.TrimSpace(p.ImageURL) != "" {
		return strings.TrimSpace(p.ImageURL)
	}
	return strings.TrimSpace(p.ImageURLAlt)
}

func (v manifestVersion) sourceURL() string {
	if strings.TrimSpace(v.SourceURL) != "" {
		return strings.TrimSpace(v.SourceURL)
	}
	return strings.TrimSpace(v.SourceURLAlt)
}

func (m *Manager) fetchManifest(ctx context.Context, repo Repository) (manifestFile, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, repo.URL, nil)
	if err != nil {
		return manifestFile{}, err
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return manifestFile{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return manifestFile{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes+1))
	if err != nil {
		return manifestFile{}, err
	}
	if len(raw) > maxManifestBytes {
		return manifestFile{}, fmt.Errorf("manifest exceeds %d bytes", maxManifestBytes)
	}
	var mf manifestFile
	if err := json.Unmarshal(raw, &mf); err != nil {
		return manifestFile{}, fmt.Errorf("decoding manifest: %w", err)
	}
	if len(mf.Packages) == 0 {
		return manifestFile{}, fmt.Errorf("manifest has no packages")
	}
	return mf, nil
}

func validateManifestPackage(p manifestPackage, repo Repository) (CatalogPackage, error) {
	id := p.id()
	if err := ValidatePluginID(id); err != nil {
		return CatalogPackage{}, err
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return CatalogPackage{}, validationErrorf("name", "is required for package %q", id)
	}
	if len(p.Versions) == 0 {
		return CatalogPackage{}, validationErrorf("versions", "package %q has no versions", id)
	}
	versions := make([]CatalogVersion, 0, len(p.Versions))
	for i, v := range p.Versions {
		version := strings.TrimSpace(v.Version)
		if err := ValidateVersion(version); err != nil {
			return CatalogPackage{}, validationErrorf(fmt.Sprintf("versions[%d].version", i), "invalid version in package %q", id)
		}
		src := v.sourceURL()
		u, err := http.NewRequest(http.MethodGet, src, nil)
		if err != nil || u.URL == nil || (u.URL.Scheme != "http" && u.URL.Scheme != "https") || u.URL.Host == "" {
			return CatalogPackage{}, validationErrorf(fmt.Sprintf("versions[%d].sourceUrl", i), "must be an http or https URL in package %q", id)
		}
		checksum, err := NormalizeChecksum(v.Checksum)
		if err != nil {
			return CatalogPackage{}, validationErrorf(fmt.Sprintf("versions[%d].checksum", i), "invalid checksum in package %q", id)
		}
		versions = append(versions, CatalogVersion{
			Version: version, Changelog: v.Changelog, Timestamp: strings.TrimSpace(v.Timestamp),
			TargetABI: strings.TrimSpace(v.TargetABI), SourceURL: src, Checksum: checksum, Protocol: v.Protocol,
		})
	}
	return CatalogPackage{
		ID: id, Name: name, Developer: p.developer(), Description: p.description(),
		Category: NormalizeCategory(p.Category), ImageURL: p.imageURL(),
		Repository: repo.Name, RepositoryURL: repo.URL, Versions: versions,
	}, nil
}

// Catalog fetches every configured repository and merges package metadata
// with installed state. Repository failures are reported in Errors without
// hiding other repositories.
func (m *Manager) Catalog(ctx context.Context) (CatalogResult, error) {
	result := CatalogResult{Items: []CatalogPackage{}, Errors: []CatalogError{}}
	if m == nil {
		return result, fmt.Errorf("pluginmanager: manager is nil")
	}
	repos, err := m.ListRepositories(ctx)
	if err != nil {
		return result, err
	}
	installed := map[string]string{}
	if m.store != nil {
		rows, err := m.store.ListInstalledPlugins(ctx)
		if err != nil {
			return result, err
		}
		for _, row := range rows {
			installed[row.ID] = row.Version
		}
	}
	seen := map[string]bool{}
	for _, repo := range repos {
		mf, err := m.fetchManifest(ctx, repo)
		if err != nil {
			result.Errors = append(result.Errors, CatalogError{Repository: repo.Name, URL: repo.URL, Message: err.Error()})
			continue
		}
		for _, rawPkg := range mf.Packages {
			pkg, err := validateManifestPackage(rawPkg, repo)
			if err != nil {
				result.Errors = append(result.Errors, CatalogError{Repository: repo.Name, URL: repo.URL, Message: err.Error()})
				continue
			}
			if seen[pkg.ID] {
				continue
			}
			seen[pkg.ID] = true
			if v, ok := installed[pkg.ID]; ok {
				pkg.Installed = true
				pkg.InstalledVersion = v
			}
			result.Items = append(result.Items, pkg)
		}
	}
	return result, nil
}
