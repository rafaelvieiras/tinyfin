package native

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repoRoot returns the repository root from this package directory.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("filepath.Abs: %v", err)
	}
	return root
}

// TestNativeNeverImportsCompat enforces the package boundary: internal/native
// (and its ui subpackage) must never import internal/api.
func TestNativeNeverImportsCompat(t *testing.T) {
	for _, dir := range []string{".", filepath.Join(".", "ui")} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("ReadDir %s: %v", dir, err)
		}
		fset := token.NewFileSet()
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("ParseFile %s: %v", e.Name(), err)
			}
			for _, imp := range f.Imports {
				path := strings.Trim(imp.Path.Value, `"`)
				if strings.HasPrefix(path, "github.com/rafaelvieiras/tinyfin/internal/api") {
					t.Errorf("%s imports %s; internal/native must not import internal/api", filepath.Join(dir, e.Name()), path)
				}
			}
		}
	}
}

// TestNativePathsAbsentFromCompatAndContract enforces the other half of the
// boundary: /v1 and /tinyfin never appear in the compatibility route list or
// in the conformance contract.
func TestNativePathsAbsentFromCompatAndContract(t *testing.T) {
	root := repoRoot(t)
	routing, err := os.ReadFile(filepath.Join(root, "internal", "api", "routing.go"))
	if err != nil {
		t.Fatalf("reading routing.go: %v", err)
	}
	for _, needle := range []string{`"/v1`, `"/tinyfin`} {
		if strings.Contains(string(routing), needle) {
			t.Errorf("internal/api/routing.go mentions native prefix %s", needle)
		}
	}
	contractDir := filepath.Join(root, "docs", "contract")
	err = filepath.Walk(contractDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !(strings.HasSuffix(path, ".json") || strings.HasSuffix(path, ".md")) {
			return nil
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		if strings.Contains(string(data), `"/v1`) || strings.Contains(string(data), "`/v1") ||
			strings.Contains(string(data), `"/tinyfin`) || strings.Contains(string(data), "`/tinyfin") {
			t.Errorf("docs/contract file %s mentions a native prefix", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking docs/contract: %v", err)
	}
}

// TestEveryNativeRouteIsDocumented enforces that docs/17-native-api.md names
// every route this package serves.
func TestEveryNativeRouteIsDocumented(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "17-native-api.md"))
	if err != nil {
		t.Fatalf("reading docs/17-native-api.md: %v", err)
	}
	for _, route := range []string{"/v1/meta", "/v1/me", "/v1/keys", "/v1/keys/{id}",
		"/v1/keys/{id}/rotate", "/v1/keys/{id}/usage", "/v1/plugins", "/v1/plugins/{id}",
		"/v1/plugins/{id}/restart", "/v1/plugins/{id}/config", "/v1/plugins/repositories",
		"/v1/plugins/catalog", "/v1/plugins/packages/{id}/install", "/v1/plugins/upload",
		"/v1/analytics/summary", "/v1/analytics/overview", "/v1/analytics/content", "/v1/analytics/content-insights",
		"/v1/analytics/storage", "/v1/analytics/stale", "/v1/analytics/bandwidth", "/v1/analytics/devices", "/v1/analytics/alerts", "/v1/analytics/events", "/v1/analytics/history",
		"/v1/analytics/histograms/{metric}", "/v1/transcode/workers", "/v1/transcode/jobs"} {
		if !strings.Contains(string(doc), route) {
			t.Errorf("docs/17-native-api.md does not document %s", route)
		}
	}
}
