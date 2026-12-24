package main

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/webicons"
)

// withWebUI wraps api to also serve a built jellyfin-web (dist/) from dir
// at /web/, redirecting "/" there — this is what makes the *official*
// mobile apps usable at all: they're a WebView shell that loads the
// server's own bundled web client, not a fully native UI (confirmed via
// logcat against a real jellyfin-android build, docs/00-decision-log.md).
// jellyfin-web itself is a separate, GPL-2.0 project (github.com/jellyfin/
// jellyfin-web); this package never imports or links against it, it only
// serves whatever static files happen to be in dir — see the Dockerfile's
// optional WITH_WEB build stage for how dir gets populated.
//
// No SPA-fallback route is needed: jellyfin-web routes client-side via URL
// fragments (#/home, ...), which browsers never send to the server, so a
// plain static file server matches its actual request pattern exactly.
func withWebUI(api http.Handler, dir string) http.Handler {
	return withWebUIAndNative(api, dir, false)
}

// withWebUIAndNative is withWebUI with the native shell switch: when
// nativeUI is true the served index.html gains the one Tinyfin script tag
// (docs/17-native-api.md). When false the client is served byte-for-byte as
// it was before the native surface existed.
func withWebUIAndNative(api http.Handler, dir string, nativeUI bool) http.Handler {
	fileServer := http.StripPrefix("/web/", http.FileServer(http.Dir(dir)))
	webHandler := withWebUICache(webAssets(fileServer))
	if nativeUI {
		webHandler = withIndexShell(webHandler, dir)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/", r.URL.Path == "/web":
			http.Redirect(w, r, "/web/", http.StatusFound)
		// API routes that happen to live under the /web/ prefix on the
		// reference server (its plugin-settings-page registry and the page
		// itself) rather than static assets — must be checked before the
		// generic /web/ prefix case below, or the file server would shadow
		// them and 404 trying to serve a file named "ConfigurationPages".
		// Like every API route they also answer with a trailing slash and in
		// any letter case (wire.path.R1, R3).
		case isWebConfigurationRoute(r.URL.Path):
			api.ServeHTTP(w, r)
		case strings.HasPrefix(r.URL.Path, "/web/"):
			// The cache headers and the compression the plain file server
			// does not do (webui_cache.go); the optional shell injection is
			// layered on top.
			webHandler.ServeHTTP(w, r)
		default:
			api.ServeHTTP(w, r)
		}
	})
}

// isWebConfigurationRoute reports whether path is one of the two
// configuration-page API routes that live under /web/ on the reference.
func isWebConfigurationRoute(path string) bool {
	trimmed := strings.TrimSuffix(path, "/")
	return strings.EqualFold(trimmed, "/web/ConfigurationPages") ||
		strings.EqualFold(trimmed, "/web/ConfigurationPage")
}

// shellScriptTag is the one MIT script the served index.html gains when
// -native-ui is on. It adds the Tinyfin drawer group and the warning on the
// stock keys page; jellyfin-web's own files are never edited.
const shellScriptTag = `<script type="module" src="/web/tinyfin/shell.js"></script>`

// withIndexShell rewrites the served index.html to carry shellScriptTag. Only
// /web/ and /web/index.html match; every other file goes to next untouched.
func withIndexShell(next http.Handler, dir string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isIndexRequest(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		indexPath := filepath.Join(dir, "index.html")
		data, err := os.ReadFile(indexPath)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		info, _ := os.Stat(indexPath)
		out := injectShellScript(data)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		if info != nil {
			http.ServeContent(w, r, "index.html", info.ModTime(), bytes.NewReader(out))
		} else {
			http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(out))
		}
	})
}

func isIndexRequest(path string) bool {
	return path == "/web/" || strings.EqualFold(path, "/web/index.html")
}

// injectShellScript inserts shellScriptTag before </head> (or </body>, or at
// the end when neither tag is present).
func injectShellScript(html []byte) []byte {
	tag := []byte(shellScriptTag)
	lower := bytes.ToLower(html)
	for _, marker := range []string{"</head>", "</body>"} {
		if i := bytes.Index(lower, []byte(marker)); i >= 0 {
			out := make([]byte, 0, len(html)+len(tag)+1)
			out = append(out, html[:i]...)
			out = append(out, tag...)
			out = append(out, '\n')
			out = append(out, html[i:]...)
			return out
		}
	}
	out := make([]byte, 0, len(html)+len(tag)+1)
	out = append(out, html...)
	out = append(out, '\n')
	out = append(out, tag...)
	return out
}

// webAssets answers the icon-only pictures of the bundle with the Tinyfin
// mascot and lets every other request fall through to the files themselves.
//
// The set of pictures is small and fixed (internal/webicons owns it), and they
// sit on paths the bundle fingerprints, so a rebuild of the client does not
// break the match — see that package for why the wordmark stays upstream.
func webAssets(files http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveWebIcon(w, r) {
			return
		}
		files.ServeHTTP(w, r)
	})
}

// serveWebIcon writes the mascot for a path webicons owns. The zero modtime
// keeps Last-Modified off the answer; the asset's ETag is the validator, which
// is what turns a revalidating reload into a 304.
func serveWebIcon(w http.ResponseWriter, r *http.Request) bool {
	asset, ok := webicons.Lookup(r.URL.Path)
	if !ok {
		return false
	}
	w.Header().Set("Content-Type", asset.ContentType)
	w.Header().Set("ETag", asset.ETag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(asset.Data))
	return true
}
