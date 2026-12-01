package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// The server configuration document (GET|POST /System/Configuration) is the
// reference's whole ServerConfiguration: 53 members, each with the default the
// reference serves on a fresh install (admin.config.R12). It is stored as one
// JSON document; a POST replaces it and members left out fall back to the
// type's default, which is the zero document below (admin.config.R13).
//
// Six members are not stored here because this server keeps them elsewhere:
// ServerName, QuickConnectAvailable, UICulture, MetadataCountryCode and
// PreferredMetadataLanguage are the first-run wizard's settings (a save writes
// both), and IsStartupWizardCompleted / IsPortAuthorized are answered from the
// wizard state (admin.config.R15). Every other member is kept and served back;
// the ones that move something are listed in that rule.

const settingServerConfiguration = "ServerConfiguration"

// chapterImageResolutionValues are the accepted ChapterImageResolution names
// (admin.config.R14). "Full" is not one of them.
var chapterImageResolutionValues = []string{"P144", "P240", "P360", "P480", "P720", "P1080", "MatchSource"}

// trickplayScanBehaviors and processPriorities are the accepted values of the
// trickplay section (admin.config.R14); "Low" is not a process priority.
var (
	trickplayScanBehaviors = []string{"Blocking", "NonBlocking"}
	processPriorities      = []string{"High", "AboveNormal", "Normal", "BelowNormal", "Idle"}
	imageSavingConventions = []string{"Legacy", "Compatible"}
)

type castReceiverApplication struct {
	Id   string `json:"Id"`
	Name string `json:"Name"`
}

type metadataOption struct {
	DisabledImageFetchers    []string `json:"DisabledImageFetchers"`
	DisabledMetadataFetchers []string `json:"DisabledMetadataFetchers"`
	DisabledMetadataSavers   []string `json:"DisabledMetadataSavers"`
	ImageFetcherOrder        []string `json:"ImageFetcherOrder"`
	ItemType                 string   `json:"ItemType"`
	LocalMetadataReaderOrder []string `json:"LocalMetadataReaderOrder"`
	MetadataFetcherOrder     []string `json:"MetadataFetcherOrder"`
}

type pathSubstitution struct {
	From string `json:"From"`
	To   string `json:"To"`
}

type pluginRepository struct {
	Enabled bool   `json:"Enabled"`
	Name    string `json:"Name"`
	Url     string `json:"Url"`
}

type trickplayOptions struct {
	EnableHwAcceleration         bool   `json:"EnableHwAcceleration"`
	EnableHwEncoding             bool   `json:"EnableHwEncoding"`
	EnableKeyFrameOnlyExtraction bool   `json:"EnableKeyFrameOnlyExtraction"`
	Interval                     int    `json:"Interval"`
	JpegQuality                  int    `json:"JpegQuality"`
	ProcessPriority              string `json:"ProcessPriority"`
	ProcessThreads               int    `json:"ProcessThreads"`
	Qscale                       int    `json:"Qscale"`
	ScanBehavior                 string `json:"ScanBehavior"`
	TileHeight                   int    `json:"TileHeight"`
	TileWidth                    int    `json:"TileWidth"`
	WidthResolutions             []int  `json:"WidthResolutions"`
}

// serverConfiguration is the document. The members are in the order the
// reference writes them.
type serverConfiguration struct {
	ActivityLogRetentionDays            int                       `json:"ActivityLogRetentionDays"`
	AllowClientLogUpload                bool                      `json:"AllowClientLogUpload"`
	CacheSize                           int                       `json:"CacheSize"`
	CastReceiverApplications            []castReceiverApplication `json:"CastReceiverApplications"`
	ChapterImageResolution              string                    `json:"ChapterImageResolution"`
	CodecsUsed                          []string                  `json:"CodecsUsed"`
	ContentTypes                        []string                  `json:"ContentTypes"`
	CorsHosts                           []string                  `json:"CorsHosts"`
	DisableLiveTvChannelUserDataName    bool                      `json:"DisableLiveTvChannelUserDataName"`
	DisplaySpecialsWithinSeasons        bool                      `json:"DisplaySpecialsWithinSeasons"`
	DummyChapterDuration                int                       `json:"DummyChapterDuration"`
	EnableCaseSensitiveItemIds          bool                      `json:"EnableCaseSensitiveItemIds"`
	EnableExternalContentInSuggestions  bool                      `json:"EnableExternalContentInSuggestions"`
	EnableFolderView                    bool                      `json:"EnableFolderView"`
	EnableGroupingMoviesIntoCollections bool                      `json:"EnableGroupingMoviesIntoCollections"`
	EnableGroupingShowsIntoCollections  bool                      `json:"EnableGroupingShowsIntoCollections"`
	EnableLegacyAuthorization           bool                      `json:"EnableLegacyAuthorization"`
	EnableMetrics                       bool                      `json:"EnableMetrics"`
	EnableNormalizedItemByNameIds       bool                      `json:"EnableNormalizedItemByNameIds"`
	EnableSlowResponseWarning           bool                      `json:"EnableSlowResponseWarning"`
	ImageExtractionTimeoutMs            int                       `json:"ImageExtractionTimeoutMs"`
	ImageSavingConvention               string                    `json:"ImageSavingConvention"`
	InactiveSessionThreshold            int                       `json:"InactiveSessionThreshold"`
	IsPortAuthorized                    bool                      `json:"IsPortAuthorized"`
	IsStartupWizardCompleted            bool                      `json:"IsStartupWizardCompleted"`
	LibraryMetadataRefreshConcurrency   int                       `json:"LibraryMetadataRefreshConcurrency"`
	LibraryMonitorDelay                 int                       `json:"LibraryMonitorDelay"`
	LibraryScanFanoutConcurrency        int                       `json:"LibraryScanFanoutConcurrency"`
	LibraryUpdateDuration               int                       `json:"LibraryUpdateDuration"`
	LogFileRetentionDays                int                       `json:"LogFileRetentionDays"`
	MaxAudiobookResume                  int                       `json:"MaxAudiobookResume"`
	MaxResumePct                        int                       `json:"MaxResumePct"`
	MetadataCountryCode                 string                    `json:"MetadataCountryCode"`
	MetadataOptions                     []metadataOption          `json:"MetadataOptions"`
	MetadataPath                        string                    `json:"MetadataPath"`
	MinAudiobookResume                  int                       `json:"MinAudiobookResume"`
	MinResumeDurationSeconds            int                       `json:"MinResumeDurationSeconds"`
	MinResumePct                        int                       `json:"MinResumePct"`
	ParallelImageEncodingLimit          int                       `json:"ParallelImageEncodingLimit"`
	PathSubstitutions                   []pathSubstitution        `json:"PathSubstitutions"`
	PluginRepositories                  []pluginRepository        `json:"PluginRepositories"`
	PreferredMetadataLanguage           string                    `json:"PreferredMetadataLanguage"`
	QuickConnectAvailable               bool                      `json:"QuickConnectAvailable"`
	RemoteClientBitrateLimit            int                       `json:"RemoteClientBitrateLimit"`
	SaveMetadataHidden                  bool                      `json:"SaveMetadataHidden"`
	ServerName                          string                    `json:"ServerName"`
	SkipDeserializationForBasicTypes    bool                      `json:"SkipDeserializationForBasicTypes"`
	SlowResponseThresholdMs             int                       `json:"SlowResponseThresholdMs"`
	SortRemoveCharacters                []string                  `json:"SortRemoveCharacters"`
	SortRemoveWords                     []string                  `json:"SortRemoveWords"`
	SortReplaceCharacters               []string                  `json:"SortReplaceCharacters"`
	TrickplayOptions                    trickplayOptions          `json:"TrickplayOptions"`
	UICulture                           string                    `json:"UICulture"`
}

// metadataOptionDefaults is the reference's per-item-type fetcher table: every
// item type is listed, and the two providers it ships disabled stay disabled.
func metadataOptionDefaults() []metadataOption {
	entry := func(itemType string) metadataOption {
		return metadataOption{
			DisabledImageFetchers:    []string{},
			DisabledMetadataFetchers: []string{},
			DisabledMetadataSavers:   []string{},
			ImageFetcherOrder:        []string{},
			ItemType:                 itemType,
			LocalMetadataReaderOrder: []string{},
			MetadataFetcherOrder:     []string{},
		}
	}
	entries := []metadataOption{
		entry("Book"), entry("Movie"), entry("MusicVideo"), entry("Series"),
		entry("MusicAlbum"), entry("MusicArtist"), entry("BoxSet"), entry("Season"),
		entry("Episode"),
	}
	entries[2].DisabledImageFetchers = []string{"The Open Movie Database"}
	entries[2].DisabledMetadataFetchers = []string{"The Open Movie Database"}
	entries[4].DisabledMetadataFetchers = []string{"TheAudioDB"}
	entries[5].DisabledMetadataFetchers = []string{"TheAudioDB"}
	return entries
}

// zeroServerConfiguration is what a POST that names nothing leaves behind: the
// defaults the type itself carries (admin.config.R13). Four members are empty
// or false here because the reference only fills them from its shipped
// configuration file.
func zeroServerConfiguration() serverConfiguration {
	return serverConfiguration{
		ActivityLogRetentionDays:           30,
		AllowClientLogUpload:               true,
		CacheSize:                          1200,
		CastReceiverApplications:           []castReceiverApplication{},
		ChapterImageResolution:             "MatchSource",
		CodecsUsed:                         []string{},
		ContentTypes:                       []string{},
		CorsHosts:                          []string{"*"},
		DisableLiveTvChannelUserDataName:   true,
		DisplaySpecialsWithinSeasons:       true,
		EnableCaseSensitiveItemIds:         true,
		EnableExternalContentInSuggestions: true,
		EnableNormalizedItemByNameIds:      true,
		EnableSlowResponseWarning:          true,
		ImageSavingConvention:              "Legacy",
		LibraryMonitorDelay:                60,
		LibraryUpdateDuration:              30,
		LogFileRetentionDays:               3,
		MaxAudiobookResume:                 5,
		MaxResumePct:                       90,
		MetadataCountryCode:                defaultMetadataCtry,
		MetadataOptions:                    metadataOptionDefaults(),
		MinAudiobookResume:                 5,
		MinResumeDurationSeconds:           300,
		MinResumePct:                       5,
		PathSubstitutions:                  []pathSubstitution{},
		PluginRepositories:                 []pluginRepository{},
		PreferredMetadataLanguage:          defaultMetadataLang,
		QuickConnectAvailable:              true,
		SkipDeserializationForBasicTypes:   true,
		SlowResponseThresholdMs:            500,
		SortRemoveCharacters:               []string{",", "&", "-", "{", "}", "'"},
		SortRemoveWords:                    []string{"the", "a", "an"},
		SortReplaceCharacters:              []string{".", "+", "%"},
		TrickplayOptions: trickplayOptions{
			Interval:         10000,
			JpegQuality:      90,
			ProcessPriority:  "BelowNormal",
			ProcessThreads:   1,
			Qscale:           4,
			ScanBehavior:     "NonBlocking",
			TileHeight:       10,
			TileWidth:        10,
			WidthResolutions: []int{320},
		},
		UICulture: defaultUICulture,
	}
}

// defaultServerConfiguration is the document a fresh install serves: the zero
// document plus the four members the reference's shipped file fills in.
func defaultServerConfiguration() serverConfiguration {
	cfg := zeroServerConfiguration()
	cfg.CastReceiverApplications = []castReceiverApplication{
		{Id: "F007D354", Name: "Stable"},
		{Id: "6F511C87", Name: "Unstable"},
	}
	cfg.IsPortAuthorized = true
	cfg.PluginRepositories = []pluginRepository{{
		Enabled: true,
		Name:    "Jellyfin Stable",
		Url:     "https://repo.jellyfin.org/files/plugin/manifest.json",
	}}
	return cfg
}

// loadServerConfiguration reads the stored document over the fresh-install
// defaults.
func (s *Server) loadServerConfiguration(ctx context.Context) serverConfiguration {
	cfg := defaultServerConfiguration()
	s.loadSection(ctx, settingServerConfiguration, &cfg)
	return cfg
}

// derivedServerConfiguration answers the members this server keeps elsewhere
// (admin.config.R15).
func (s *Server) derivedServerConfiguration(ctx context.Context, cfg *serverConfiguration) {
	cfg.ServerName = s.effectiveServerName()
	cfg.QuickConnectAvailable = s.quickConnectEnabled()
	cfg.UICulture = s.setting(ctx, settingUICulture, cfg.UICulture)
	cfg.MetadataCountryCode = s.setting(ctx, settingMetadataCtry, cfg.MetadataCountryCode)
	cfg.PreferredMetadataLanguage = s.setting(ctx, settingMetadataLang, cfg.PreferredMetadataLanguage)
	cfg.IsStartupWizardCompleted = s.setupComplete(ctx)
	cfg.IsPortAuthorized = true
}

// validateServerConfiguration refuses the enumerated members that carry a name
// this server does not know (admin.config.R14).
func validateServerConfiguration(cfg *serverConfiguration) (string, bool) {
	if _, ok := matchName(chapterImageResolutionValues, cfg.ChapterImageResolution); !ok {
		return "$.ChapterImageResolution", false
	}
	if _, ok := matchName(imageSavingConventions, cfg.ImageSavingConvention); !ok {
		return "$.ImageSavingConvention", false
	}
	if _, ok := matchName(trickplayScanBehaviors, cfg.TrickplayOptions.ScanBehavior); !ok {
		return "$.TrickplayOptions.ScanBehavior", false
	}
	if _, ok := matchName(processPriorities, cfg.TrickplayOptions.ProcessPriority); !ok {
		return "$.TrickplayOptions.ProcessPriority", false
	}
	return "", true
}

// canonicalServerConfiguration rewrites the enumerated members to the spelling
// the document reports, and normalizes the device paths.
func canonicalServerConfiguration(cfg *serverConfiguration) {
	cfg.ChapterImageResolution, _ = matchName(chapterImageResolutionValues, cfg.ChapterImageResolution)
	cfg.ImageSavingConvention, _ = matchName(imageSavingConventions, cfg.ImageSavingConvention)
	cfg.TrickplayOptions.ScanBehavior, _ = matchName(trickplayScanBehaviors, cfg.TrickplayOptions.ScanBehavior)
	cfg.TrickplayOptions.ProcessPriority, _ = matchName(processPriorities, cfg.TrickplayOptions.ProcessPriority)
}

// matchName matches a value against a list of names ignoring case and
// surrounding whitespace and returns the canonical spelling.
func matchName(values []string, v string) (string, bool) {
	v = strings.TrimSpace(v)
	for _, want := range values {
		if strings.EqualFold(v, want) {
			return want, true
		}
	}
	return v, false
}

// handleSystemConfigurationGet is GET /System/Configuration (any signed-in
// user).
func (s *Server) handleSystemConfigurationGet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg := s.loadServerConfiguration(ctx)
	s.derivedServerConfiguration(ctx, &cfg)
	writeJSON(w, http.StatusOK, cfg)
}

// handleSystemConfigurationPost is POST /System/Configuration (administrator
// only). The body replaces the document: a member left out falls back to its
// default and an unknown member is ignored (admin.config.R13).
func (s *Server) handleSystemConfigurationPost(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg := zeroServerConfiguration()
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeInvalidBody(w)
		return
	}
	if field, ok := validateServerConfiguration(&cfg); !ok {
		writeValidationProblem(w, field, "The value is not a name this server accepts.")
		return
	}
	canonicalServerConfiguration(&cfg)
	if err := s.storeDocument(ctx, settingServerConfiguration, cfg); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	for _, kv := range []struct{ key, val string }{
		{settingServerName, cfg.ServerName},
		{settingUICulture, cfg.UICulture},
		{settingMetadataCtry, cfg.MetadataCountryCode},
		{settingMetadataLang, cfg.PreferredMetadataLanguage},
	} {
		if err := s.store.SetSetting(ctx, kv.key, kv.val); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
	if err := s.store.SetSetting(ctx, settingQuickConnect, strconv.FormatBool(cfg.QuickConnectAvailable)); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	s.setServerName(cfg.ServerName)
	s.setQuickConnect(cfg.QuickConnectAvailable)
	w.WriteHeader(http.StatusNoContent)
}

// storeDocument persists a configuration document as one JSON string.
func (s *Server) storeDocument(ctx context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.store.SetSetting(ctx, key, string(raw))
}
