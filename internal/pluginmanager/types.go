package pluginmanager

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var (
	ErrNotFound         = errors.New("pluginmanager: not found")
	ErrBundled          = errors.New("pluginmanager: bundled plugin cannot be changed")
	ErrNotUninstallable = errors.New("pluginmanager: plugin is not uninstallable")
	ErrDisabled         = errors.New("pluginmanager: plugin is disabled")
	ErrChecksum         = errors.New("pluginmanager: checksum mismatch")
	ErrTooLarge         = errors.New("pluginmanager: file exceeds the size limit")
	ErrInvalid          = errors.New("pluginmanager: invalid value")
)

// ValidationError names the field that failed validation.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return e.Field + ": " + e.Message
}

func validationErrorf(field, format string, args ...any) error {
	return &ValidationError{Field: field, Message: fmt.Sprintf(format, args...)}
}

// Categories are the reference dashboard's plugin categories. Unknown values
// are folded into Other.
var Categories = []string{
	"Administration", "General", "Anime", "Books", "LiveTV",
	"MoviesAndShows", "Music", "Subtitles", "Other",
}

var categoryAliases = map[string]string{
	"administration": "Administration",
	"general":        "General",
	"anime":          "Anime",
	"books":          "Books",
	"livetv":         "LiveTV",
	"moviesandshows": "MoviesAndShows",
	"movies":         "MoviesAndShows",
	"music":          "Music",
	"subtitles":      "Subtitles",
	"other":          "Other",
}

// NormalizeCategory maps a manifest or upload category to a canonical value.
func NormalizeCategory(raw string) string {
	key := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""), "-", ""))
	if c, ok := categoryAliases[key]; ok {
		return c
	}
	return "Other"
}

var (
	pluginIDPattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	pluginVersionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)
)

var reservedPluginIDs = map[string]bool{
	"repositories": true, "catalog": true, "upload": true, "packages": true,
}

// ValidatePluginID validates an id used in URLs and directories.
func ValidatePluginID(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return validationErrorf("id", "is required")
	}
	if !pluginIDPattern.MatchString(id) || reservedPluginIDs[strings.ToLower(id)] {
		return validationErrorf("id", "must be 1-64 letters, digits, dots, underscores or dashes and not a reserved name")
	}
	return nil
}

// ValidateVersion validates an installed plugin version.
func ValidateVersion(version string) error {
	version = strings.TrimSpace(version)
	if version == "" {
		return validationErrorf("version", "is required")
	}
	if !pluginVersionPattern.MatchString(version) {
		return validationErrorf("version", "must be 1-64 letters, digits, dots, underscores, pluses or dashes")
	}
	return nil
}

// Repository is one configured plugin repository.
type Repository struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// ValidateRepository checks one repository entry.
func ValidateRepository(repo Repository) (Repository, error) {
	repo.Name = strings.TrimSpace(repo.Name)
	repo.URL = strings.TrimSpace(repo.URL)
	if repo.Name == "" {
		return repo, validationErrorf("name", "is required")
	}
	if len(repo.Name) > 100 {
		return repo, validationErrorf("name", "must be at most 100 characters")
	}
	if repo.URL == "" {
		return repo, validationErrorf("url", "is required")
	}
	u, err := url.ParseRequestURI(repo.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return repo, validationErrorf("url", "must be an http or https URL")
	}
	if u.User != nil {
		return repo, validationErrorf("url", "must not include credentials")
	}
	return repo, nil
}

// CatalogVersion is one downloadable version of a catalog package.
type CatalogVersion struct {
	Version   string `json:"version"`
	Changelog string `json:"changelog,omitempty"`
	Timestamp string `json:"timestamp,omitempty"`
	TargetABI string `json:"target_abi,omitempty"`
	SourceURL string `json:"source_url"`
	Checksum  string `json:"checksum"`
	Protocol  int    `json:"protocol,omitempty"`
}

// CatalogPackage is one plugin package from a repository, enriched with
// installed state.
type CatalogPackage struct {
	ID               string           `json:"id"`
	Name             string           `json:"name"`
	Developer        string           `json:"developer"`
	Description      string           `json:"description"`
	Category         string           `json:"category"`
	ImageURL         string           `json:"image_url,omitempty"`
	Repository       string           `json:"repository"`
	RepositoryURL    string           `json:"repository_url"`
	Installed        bool             `json:"installed"`
	InstalledVersion string           `json:"installed_version,omitempty"`
	Versions         []CatalogVersion `json:"versions"`
}

// CatalogError is one repository fetch or parse failure.
type CatalogError struct {
	Repository string `json:"repository"`
	URL        string `json:"url"`
	Message    string `json:"message"`
}

// CatalogResult is the merged catalog answer.
type CatalogResult struct {
	Items  []CatalogPackage `json:"items"`
	Errors []CatalogError   `json:"errors"`
}

// ConfigState is the non-secret configuration state returned for a plugin.
type ConfigState struct {
	PluginID   string  `json:"plugin_id"`
	Configured bool    `json:"configured"`
	APIKeySet  bool    `json:"api_key_set"`
	Source     string  `json:"source"`
	BaseURL    string  `json:"base_url"`
	UpdatedAt  *string `json:"updated_at"`
}

// UploadMetadata is the metadata supplied with a multipart plugin upload.
type UploadMetadata struct {
	ID          string
	Name        string
	Version     string
	Developer   string
	Description string
	Category    string
	ImageURL    string
	Changelog   string
	Filename    string
}

// NormalizeChecksum accepts sha256:<hex> or 64 hex digits and returns the
// canonical lowercase form.
func NormalizeChecksum(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	v = strings.TrimPrefix(v, "sha256:")
	v = strings.ToLower(v)
	if len(v) != 64 {
		return "", validationErrorf("checksum", "must be sha256 followed by 64 hex digits")
	}
	for _, c := range v {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", validationErrorf("checksum", "must be sha256 followed by 64 hex digits")
		}
	}
	return "sha256:" + v, nil
}

func parseTimestamp(raw string) (time.Time, bool) {
	if strings.TrimSpace(raw) == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}
