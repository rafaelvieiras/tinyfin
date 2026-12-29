package native

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/bandwidth"
	"github.com/rafaelvieiras/tinyfin/internal/pluginmanager"
	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/telemetry"
	"github.com/rafaelvieiras/tinyfin/internal/transcode"
)

// PolicySource answers which native scopes a user can grant (docs/17).
// internal/api implements it because the user-policy JSON schema belongs
// there. The signature uses only storage types so neither package imports
// the other.
type PolicySource interface {
	GrantableScopes(ctx context.Context, userID storage.UserID) ([]string, error)
}

// Config configures a native Server. Zero values select the documented
// defaults.
type Config struct {
	Store  storage.Store
	Policy PolicySource
	// Now is the clock; tests replace it. Defaults to time.Now.
	Now func() time.Time
	// UsageCapacity bounds the throttled counter map (default 1024).
	UsageCapacity int
	// UsageThrottle is the shortest interval between counter writes per key
	// (default 1 minute).
	UsageThrottle time.Duration
	// UsageRetention drops usage rows older than this (default 30 days).
	UsageRetention time.Duration
	// UsageKeepPerKey keeps at most this many usage rows per key (default 500).
	UsageKeepPerKey int
	// RevokedRetention deletes keys revoked longer ago than this (default 90 days).
	RevokedRetention time.Duration
	// Plugins is the shared process-local plugin registry exposed by
	// /v1/plugins and the plugins page (docs/19). Nil is an empty registry.
	Plugins *pluginregistry.Registry
	// PluginsManager owns installed plugins, repositories and configuration
	// (docs/21). Nil keeps only the registry routes available.
	PluginsManager *pluginmanager.Manager
	// PluginFallbackConfig supplies the flag/env fallback for a configurable
	// plugin's non-secret ConfigState answer (tmdb). Nil means no fallback.
	PluginFallbackConfig func(pluginID string) (apiKey, rawConfig string)
	// UIEnabled turns on the dashboard shell injection and its drawer entry
	// (docs/17-native-api.md, the -native-ui flag). When false the page is
	// registered under "Plugins" (EnableInMainMenu true) and the shell route
	// answers 404; the served jellyfin-web client is then byte-for-byte as
	// it is without this feature.
	UIEnabled bool
	// Telemetry is the shared in-process recorder exposed by the read-only
	// /v1/analytics/* routes (docs/24). Nil creates an empty bounded recorder
	// so a server assembled without telemetry still answers the documented
	// zero/empty shapes.
	Telemetry *telemetry.Recorder
	// TranscodeSnapshots returns a consistent scheduler view for the
	// read-only /v1/transcode/* routes. Nil serves empty arrays.
	TranscodeSnapshots func() transcode.SchedulerSnapshot
	// PlaybackActivity reports the current in-process session count and
	// how many sessions are playing an item, for the analytics overview.
	PlaybackActivity func() (sessions, playing int)
	// BandwidthSnapshot returns the live in-process per-session bandwidth
	// snapshot for /v1/analytics/bandwidth and /v1/analytics/devices. Nil
	// answers the documented empty shape.
	BandwidthSnapshot func() bandwidth.Snapshot
}

// Server is the native /v1 surface. Construct with New.
type Server struct {
	store              storage.Store
	policy             PolicySource
	now                func() time.Time
	usage              *usageTracker
	usageRetention     time.Duration
	usageKeepPerKey    int
	revokedRetention   time.Duration
	pruneInterval      time.Duration
	uiEnabled          bool
	plugins            *pluginregistry.Registry
	pluginsManager     *pluginmanager.Manager
	pluginFallback     func(pluginID string) (apiKey, rawConfig string)
	telemetry          *telemetry.Recorder
	transcodeSnapshots func() transcode.SchedulerSnapshot
	playbackActivity   func() (sessions, playing int)
	bandwidthSnapshots func() bandwidth.Snapshot
}

// New builds a native Server.
func New(cfg Config) *Server {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.UsageRetention <= 0 {
		cfg.UsageRetention = 30 * 24 * time.Hour
	}
	if cfg.UsageKeepPerKey <= 0 {
		cfg.UsageKeepPerKey = 500
	}
	if cfg.RevokedRetention <= 0 {
		cfg.RevokedRetention = 90 * 24 * time.Hour
	}
	if cfg.Telemetry == nil {
		cfg.Telemetry = telemetry.NewRecorder(0)
	}
	s := &Server{
		store:              cfg.Store,
		policy:             cfg.Policy,
		now:                cfg.Now,
		usageRetention:     cfg.UsageRetention,
		usageKeepPerKey:    cfg.UsageKeepPerKey,
		revokedRetention:   cfg.RevokedRetention,
		pruneInterval:      24 * time.Hour,
		uiEnabled:          cfg.UIEnabled,
		plugins:            cfg.Plugins,
		pluginsManager:     cfg.PluginsManager,
		pluginFallback:     cfg.PluginFallbackConfig,
		telemetry:          cfg.Telemetry,
		transcodeSnapshots: cfg.TranscodeSnapshots,
		playbackActivity:   cfg.PlaybackActivity,
		bandwidthSnapshots: cfg.BandwidthSnapshot,
	}
	if s.plugins == nil {
		s.plugins = pluginregistry.New()
	}
	s.usage = newUsageTracker(cfg.Store, cfg.UsageCapacity, cfg.UsageThrottle, cfg.Now)
	return s
}

// Handler returns the http.Handler serving /v1/*. Paths are matched exactly
// and case-sensitively; no compatibility middleware wraps this handler.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(s.serve)
}

// FlushUsage writes every pending usage counter to storage. Call on shutdown.
func (s *Server) FlushUsage(ctx context.Context) {
	s.usage.flush(ctx)
}

// PruneNow applies the retention rules immediately.
func (s *Server) PruneNow(ctx context.Context) error {
	now := s.now()
	_, _, err := s.store.PruneNativeKeys(ctx, now.Add(-s.usageRetention), s.usageKeepPerKey, now.Add(-s.revokedRetention))
	return err
}

// Run prunes at start and once a day until ctx ends. It is deliberately not
// listed in GET /ScheduledTasks: that list is the reference's twenty tasks
// and part of the compatibility contract (docs/17-native-api.md).
func (s *Server) Run(ctx context.Context) {
	if err := s.PruneNow(ctx); err != nil {
		log.Printf("native: pruning keys: %v", err)
	}
	t := time.NewTicker(s.pruneInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.PruneNow(ctx); err != nil {
				log.Printf("native: pruning keys: %v", err)
			}
		}
	}
}

// statusWriter records the status a handler wrote, so the wrapper can record
// one usage row for a mutation.
type statusWriter struct {
	http.ResponseWriter
	status       int
	wrote        bool
	usageHandled bool
}

func (w *statusWriter) WriteHeader(code int) {
	if !w.wrote {
		w.status = code
		w.wrote = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.status = http.StatusOK
		w.wrote = true
	}
	return w.ResponseWriter.Write(b)
}

// route is one /v1 operation.
type route struct {
	handler func(w http.ResponseWriter, r *http.Request, p *principal, keyID storage.NativeKeyID)
	scope   string
}

// resolveRoute maps method+path to an operation. It returns (nil, status,
// allowedMethod) where status is 0 when matched.
func (s *Server) resolveRoute(method, path string) (rt *route, status int, allowed string) {
	switch path {
	case "/v1/meta":
		return s.routeMeta(), methodCheck(method, http.MethodGet, ""), ""
	case "/v1/me":
		return s.routeMe(), methodCheck(method, http.MethodGet, ""), ""
	case "/v1/plugins":
		if method == http.MethodGet {
			return s.routePluginsList(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	case "/v1/plugins/repositories":
		switch method {
		case http.MethodGet:
			return s.routePluginRepositoriesList(), 0, ""
		case http.MethodPut:
			return s.routePluginRepositoriesPut(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET, PUT"
	case "/v1/plugins/catalog":
		if method == http.MethodGet {
			return s.routePluginCatalog(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	case "/v1/plugins/upload":
		if method == http.MethodPost {
			return s.routePluginUpload(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "POST"
	case "/v1/keys":
		if method == http.MethodGet {
			return s.routeKeysList(), 0, ""
		}
		if method == http.MethodPost {
			return s.routeKeysCreate(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET, POST"
	case "/v1/analytics/summary":
		if method == http.MethodGet {
			return s.routeAnalyticsSummary(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	case "/v1/analytics/overview":
		if method == http.MethodGet {
			return s.routeAnalyticsOverview(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	case "/v1/analytics/content":
		if method == http.MethodGet {
			return s.routeAnalyticsContent(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	case "/v1/analytics/content-insights":
		if method == http.MethodGet {
			return s.routeAnalyticsContentInsights(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	case "/v1/analytics/storage":
		if method == http.MethodGet {
			return s.routeAnalyticsStorage(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	case "/v1/analytics/stale":
		if method == http.MethodGet {
			return s.routeAnalyticsStale(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	case "/v1/analytics/activity":
		if method == http.MethodGet {
			return s.routeAnalyticsActivity(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	case "/v1/analytics/bandwidth":
		if method == http.MethodGet {
			return s.routeAnalyticsBandwidth(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	case "/v1/analytics/devices":
		if method == http.MethodGet {
			return s.routeAnalyticsDevices(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	case "/v1/analytics/alerts":
		if method == http.MethodGet {
			return s.routeAnalyticsAlerts(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	case "/v1/analytics/events", "/v1/analytics/history":
		// /history is the browser UI path: generic EasyPrivacy rule
		// /analytics/event blocks /events in ad-blocked browsers.
		if method == http.MethodGet {
			return s.routeAnalyticsEvents(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	case "/v1/transcode/workers":
		if method == http.MethodGet {
			return s.routeTranscodeWorkers(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	case "/v1/transcode/jobs":
		if method == http.MethodGet {
			return s.routeTranscodeJobs(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	case "/v1/transcode/history":
		if method == http.MethodGet {
			return s.routeTranscodeHistory(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	case "/v1/transcode/stats":
		if method == http.MethodGet {
			return s.routeTranscodeStats(), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	}
	const histogramPrefix = "/v1/analytics/histograms/"
	if strings.HasPrefix(path, histogramPrefix) {
		rest := strings.TrimPrefix(path, histogramPrefix)
		if rest == "" || strings.Contains(rest, "/") {
			return nil, http.StatusNotFound, ""
		}
		if method == http.MethodGet {
			return s.routeAnalyticsHistogram(rest), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	}
	const packagePrefix = "/v1/plugins/packages/"
	if strings.HasPrefix(path, packagePrefix) {
		rest := strings.TrimPrefix(path, packagePrefix)
		parts := strings.Split(rest, "/")
		if len(parts) == 2 && parts[0] != "" && parts[1] == "install" {
			if method == http.MethodPost {
				return s.routePluginInstall(parts[0]), 0, ""
			}
			return nil, http.StatusMethodNotAllowed, "POST"
		}
		return nil, http.StatusNotFound, ""
	}
	const pluginPrefix = "/v1/plugins/"
	if strings.HasPrefix(path, pluginPrefix) {
		rest := strings.TrimPrefix(path, pluginPrefix)
		if rest == "" {
			return nil, http.StatusNotFound, ""
		}
		parts := strings.Split(rest, "/")
		switch {
		case len(parts) == 1:
			if parts[0] == "" {
				return nil, http.StatusNotFound, ""
			}
			switch method {
			case http.MethodGet:
				return s.routePluginGet(parts[0]), 0, ""
			case http.MethodPatch:
				return s.routePluginPatch(parts[0]), 0, ""
			case http.MethodDelete:
				return s.routePluginDelete(parts[0]), 0, ""
			}
			return nil, http.StatusMethodNotAllowed, "GET, PATCH, DELETE"
		case len(parts) == 2 && parts[0] != "":
			switch parts[1] {
			case "restart":
				if method == http.MethodPost {
					return s.routePluginRestart(parts[0]), 0, ""
				}
				return nil, http.StatusMethodNotAllowed, "POST"
			case "config":
				switch method {
				case http.MethodGet:
					return s.routePluginConfigGet(parts[0]), 0, ""
				case http.MethodPut:
					return s.routePluginConfigPut(parts[0]), 0, ""
				case http.MethodDelete:
					return s.routePluginConfigDelete(parts[0]), 0, ""
				}
				return nil, http.StatusMethodNotAllowed, "GET, PUT, DELETE"
			}
		}
		return nil, http.StatusNotFound, ""
	}
	const prefix = "/v1/keys/"
	if !strings.HasPrefix(path, prefix) {
		return nil, http.StatusNotFound, ""
	}
	rest := strings.TrimPrefix(path, prefix)
	if rest == "" {
		return nil, http.StatusNotFound, ""
	}
	parts := strings.Split(rest, "/")
	switch {
	case len(parts) == 1:
		if parts[0] == "" {
			return nil, http.StatusNotFound, ""
		}
		switch method {
		case http.MethodGet:
			return s.routeKeyGet(parts[0]), 0, ""
		case http.MethodPatch:
			return s.routeKeyPatch(parts[0]), 0, ""
		case http.MethodDelete:
			return s.routeKeyDelete(parts[0]), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET, PATCH, DELETE"
	case len(parts) == 2 && parts[0] != "" && parts[1] == "rotate":
		if method == http.MethodPost {
			return s.routeKeyRotate(parts[0]), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "POST"
	case len(parts) == 2 && parts[0] != "" && parts[1] == "usage":
		if method == http.MethodGet {
			return s.routeKeyUsage(parts[0]), 0, ""
		}
		return nil, http.StatusMethodNotAllowed, "GET"
	}
	return nil, http.StatusNotFound, ""
}

func methodCheck(method, want, allowed string) int {
	if method == want {
		return 0
	}
	return http.StatusMethodNotAllowed
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("native: panic serving %s %s: %v", r.Method, r.URL.Path, rec)
			if !sw.wrote {
				writeInternal(sw, nil)
			}
		}
	}()

	rt, status, allowed := s.resolveRoute(r.Method, r.URL.Path)
	if status == http.StatusMethodNotAllowed {
		sw.Header().Set("Allow", allowed)
		writeProblem(sw, newProblem(status, CodeMethodNotAllowed, "method not allowed for this path"))
		return
	}
	if status == http.StatusNotFound || rt == nil {
		writeProblem(sw, newProblem(http.StatusNotFound, CodeNotFound, "no such native route"))
		return
	}

	p, perr := s.authenticate(r)
	if perr != nil {
		writeProblem(sw, perr)
		return
	}

	if rt.scope != "" && !containsScope(p.Scopes, rt.scope) {
		if p.Kind == "key" {
			sw.usageHandled = true
			s.recordUsageRow(r.Context(), p.Key.ID, r.Method, r.URL.Path, http.StatusForbidden, "missing_scope:"+rt.scope, r)
		}
		writeProblem(sw, newProblem(http.StatusForbidden, CodeScopeNotGrantable,
			"the credential does not hold the scope \""+rt.scope+"\""))
		return
	}

	rt.handler(sw, r, p, "")
	if p.Kind == "key" && isMutation(r.Method) && !sw.usageHandled {
		sw.usageHandled = true
		s.recordUsageRow(r.Context(), p.Key.ID, r.Method, r.URL.Path, sw.status, "", r)
	}
}

func isMutation(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPatch, http.MethodDelete, http.MethodPut:
		return true
	}
	return false
}

func containsScope(list []string, scope string) bool {
	for _, s := range list {
		if s == scope {
			return true
		}
	}
	return false
}

// recordUsageRow appends one native_key_usage row for keyID.
func (s *Server) recordUsageRow(ctx context.Context, keyID storage.NativeKeyID, method, path string, status int, reason string, r *http.Request) {
	if keyID == "" {
		return
	}
	err := s.store.AppendNativeKeyUsage(ctx, storage.NativeKeyUsage{
		KeyID: keyID, At: s.now().UTC(), Method: method, Path: path, Status: status,
		IP: RemoteIP(r), UserAgent: truncateUA(r.UserAgent()), Reason: reason,
	})
	if err != nil {
		log.Printf("native: recording usage row: %v", err)
	}
}

func truncateUA(ua string) string {
	const max = 512
	if len(ua) > max {
		return ua[:max]
	}
	return ua
}

// RecordNativeUsage is the compatibility-surface recorder, implementing
// api.NativeBridge. The compatibility middleware calls it for non-GET
// requests and denials made with a native key.
func (s *Server) RecordNativeUsage(ctx context.Context, keyID, method, path string, status int, reason, ip, userAgent string) {
	if keyID == "" {
		return
	}
	err := s.store.AppendNativeKeyUsage(ctx, storage.NativeKeyUsage{
		KeyID: storage.NativeKeyID(keyID), At: s.now().UTC(), Method: method, Path: path, Status: status,
		IP: ip, UserAgent: truncateUA(userAgent), Reason: reason,
	})
	if err != nil {
		log.Printf("native: recording compatibility usage row: %v", err)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}
