package native

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/mediasegments"
	"github.com/rafaelvieiras/tinyfin/internal/pluginmanager"
	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

type pluginDTO struct {
	ID           string     `json:"id"`
	Kind         string     `json:"kind"`
	Name         string     `json:"name"`
	DisplayName  string     `json:"display_name"`
	Description  string     `json:"description"`
	Developer    string     `json:"developer"`
	Category     string     `json:"category"`
	Repository   string     `json:"repository"`
	ImageURL     string     `json:"image_url"`
	Changelog    string     `json:"changelog"`
	Mode         string     `json:"mode"`
	Source       string     `json:"source"`
	Status       string     `json:"status"`
	Enabled      bool       `json:"enabled"`
	Executable   string     `json:"executable"`
	Version      string     `json:"version"`
	Protocol     int        `json:"protocol"`
	Restartable  bool       `json:"restartable"`
	Toggleable   bool       `json:"toggleable"`
	CanUninstall bool       `json:"can_uninstall"`
	Configurable bool       `json:"configurable"`
	Restarts     int        `json:"restarts"`
	StartedAt    *time.Time `json:"started_at"`
	InstalledAt  *time.Time `json:"installed_at"`
	LastError    string     `json:"last_error"`
}

func pluginDTOFromSnapshot(s pluginregistry.Snapshot) pluginDTO {
	return pluginDTO{
		ID: s.ID, Kind: s.Kind, Name: s.Name, DisplayName: s.DisplayName, Description: s.Description,
		Developer: s.Developer, Category: s.Category, Repository: s.Repository, ImageURL: s.ImageURL,
		Changelog: s.Changelog, Mode: s.Status.Mode, Source: s.Status.Source, Status: s.Status.State,
		Enabled: s.Status.State != "disabled", Executable: s.Status.Executable, Version: s.Status.Version,
		Protocol: s.Status.Protocol, Restartable: s.Restartable, Toggleable: s.Toggleable,
		CanUninstall: s.CanUninstall, Configurable: s.Configurable, Restarts: s.Status.Restarts,
		StartedAt: s.Status.StartedAt, InstalledAt: s.Status.InstalledAt, LastError: s.Status.LastError,
	}
}

func pluginRegistryError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, pluginregistry.ErrNotFound):
		writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "no such plugin"))
	case errors.Is(err, pluginregistry.ErrNotRestartable):
		writeProblem(w, newProblem(http.StatusConflict, CodeConflict, "plugin is not restartable"))
	case errors.Is(err, pluginregistry.ErrNotToggleable):
		writeProblem(w, newProblem(http.StatusConflict, CodeConflict, "plugin is not toggleable"))
	default:
		writeProblem(w, newProblem(http.StatusInternalServerError, CodeInternalError, "plugin operation failed: "+err.Error()))
	}
}

func pluginManagerError(w http.ResponseWriter, err error) {
	var ve *pluginmanager.ValidationError
	switch {
	case errors.As(err, &ve):
		writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: ve.Field, Message: ve.Message})
	case errors.Is(err, pluginmanager.ErrNotFound):
		writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "no such plugin or package"))
	case errors.Is(err, pluginmanager.ErrBundled):
		writeProblem(w, newProblem(http.StatusConflict, CodeConflict, "bundled plugins cannot be changed or uninstalled"))
	case errors.Is(err, pluginmanager.ErrNotUninstallable):
		writeProblem(w, newProblem(http.StatusConflict, CodeConflict, "plugin is not uninstallable"))
	case errors.Is(err, pluginmanager.ErrDisabled):
		writeProblem(w, newProblem(http.StatusConflict, CodeConflict, "plugin is disabled"))
	case errors.Is(err, pluginmanager.ErrChecksum):
		writeProblem(w, newProblem(http.StatusUnprocessableEntity, CodeValidation, err.Error(), FieldError{Field: "checksum", Message: "downloaded file checksum does not match"}))
	case errors.Is(err, pluginmanager.ErrTooLarge):
		writeProblem(w, newProblem(http.StatusUnprocessableEntity, CodeValidation, err.Error(), FieldError{Field: "file", Message: "file exceeds the size limit"}))
	default:
		writeProblem(w, newProblem(http.StatusInternalServerError, CodeInternalError, err.Error()))
	}
}

func (s *Server) routePluginsList() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		items := []pluginDTO{}
		for _, snap := range s.plugins.List() {
			items = append(items, pluginDTOFromSnapshot(snap))
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	}}
}

func (s *Server) routePluginGet(id string) *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		snap, ok := s.plugins.Get(id)
		if !ok {
			writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "no such plugin"))
			return
		}
		writeJSON(w, http.StatusOK, pluginDTOFromSnapshot(snap))
	}}
}

func (s *Server) routePluginRestart(id string) *route {
	return &route{scope: scopes.SystemWrite, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		snap, err := s.plugins.Restart(ctx, id)
		if err != nil {
			pluginRegistryError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, pluginDTOFromSnapshot(snap))
	}}
}

func (s *Server) routePluginPatch(id string) *route {
	return &route{scope: scopes.SystemWrite, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		var body struct {
			Enabled *bool `json:"enabled"`
		}
		if !decodeBody(w, r, &body) {
			return
		}
		if body.Enabled == nil {
			writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: "enabled", Message: "enabled is required"})
			return
		}
		snap, err := s.plugins.SetEnabled(r.Context(), id, *body.Enabled)
		if err != nil {
			pluginRegistryError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, pluginDTOFromSnapshot(snap))
	}}
}

func (s *Server) routePluginDelete(id string) *route {
	return &route{scope: scopes.SystemWrite, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		if s.pluginsManager == nil {
			writeInternal(w, errors.New("plugin manager is not available"))
			return
		}
		if err := s.pluginsManager.Uninstall(r.Context(), id); err != nil {
			pluginManagerError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}}
}

func (s *Server) routePluginConfigGet(id string) *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		snap, ok := s.plugins.Get(id)
		if !ok {
			writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "no such plugin"))
			return
		}
		if !snap.Configurable || s.pluginsManager == nil {
			writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "plugin has no configurable settings"))
			return
		}
		if id == mediasegments.PluginID {
			s.chapterSegmentsConfigGet(w, r)
			return
		}
		fallbackKey, fallbackRaw := s.pluginFallbackConfig(id)
		state, err := s.pluginsManager.ConfigState(r.Context(), fallbackKey, fallbackRaw)
		if err != nil {
			writeInternal(w, err)
			return
		}
		writeJSON(w, http.StatusOK, state)
	}}
}

func (s *Server) pluginFallbackConfig(id string) (string, string) {
	if s.pluginFallback != nil {
		return s.pluginFallback(id)
	}
	return "", ""
}

func validateBaseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	u, err := url.ParseRequestURI(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", &pluginmanager.ValidationError{Field: "base_url", Message: "must be an empty string or an http/https URL"}
	}
	return trimmed, nil
}

func (s *Server) routePluginConfigPut(id string) *route {
	return &route{scope: scopes.SystemWrite, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		snap, ok := s.plugins.Get(id)
		if !ok {
			writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "no such plugin"))
			return
		}
		if !snap.Configurable || s.pluginsManager == nil {
			writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "plugin has no configurable settings"))
			return
		}
		if id == mediasegments.PluginID {
			s.chapterSegmentsConfigPut(w, r)
			return
		}
		var body struct {
			APIKey  *string `json:"api_key"`
			BaseURL *string `json:"base_url"`
		}
		if !decodeBody(w, r, &body) {
			return
		}
		existing := map[string]any{}
		if raw, ok, err := s.pluginsManager.PluginConfig(r.Context(), id); err == nil && ok {
			_ = json.Unmarshal(raw, &existing)
		}
		apiKey, _ := existing["api_key"].(string)
		baseURL, _ := existing["base_url"].(string)
		storedKey := strings.TrimSpace(apiKey)
		if body.APIKey != nil {
			if trimmed := strings.TrimSpace(*body.APIKey); trimmed != "" {
				apiKey = trimmed
				storedKey = trimmed
			}
		}
		if storedKey == "" {
			writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: "api_key", Message: "api_key is required"})
			return
		}
		if body.BaseURL != nil {
			clean, err := validateBaseURL(*body.BaseURL)
			if err != nil {
				pluginManagerError(w, err)
				return
			}
			baseURL = clean
		}
		config := map[string]any{}
		if strings.TrimSpace(apiKey) != "" {
			config["api_key"] = apiKey
		}
		if strings.TrimSpace(baseURL) != "" {
			config["base_url"] = baseURL
		}
		raw, _ := json.Marshal(config)
		if err := s.pluginsManager.SavePluginConfig(r.Context(), id, raw); err != nil {
			pluginManagerError(w, err)
			return
		}
		fallbackKey, fallbackRaw := s.pluginFallbackConfig(id)
		state, err := s.pluginsManager.ConfigState(r.Context(), fallbackKey, fallbackRaw)
		if err != nil {
			writeInternal(w, err)
			return
		}
		writeJSON(w, http.StatusOK, state)
	}}
}

func (s *Server) routePluginConfigDelete(id string) *route {
	return &route{scope: scopes.SystemWrite, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		snap, ok := s.plugins.Get(id)
		if !ok {
			writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "no such plugin"))
			return
		}
		if !snap.Configurable || s.pluginsManager == nil {
			writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "plugin has no configurable settings"))
			return
		}
		if id == mediasegments.PluginID {
			s.chapterSegmentsConfigDelete(w, r)
			return
		}
		if err := s.pluginsManager.DeletePluginConfig(r.Context(), id); err != nil {
			pluginManagerError(w, err)
			return
		}
		fallbackKey, fallbackRaw := s.pluginFallbackConfig(id)
		state, err := s.pluginsManager.ConfigState(r.Context(), fallbackKey, fallbackRaw)
		if err != nil {
			writeInternal(w, err)
			return
		}
		writeJSON(w, http.StatusOK, state)
	}}
}

func (s *Server) routePluginRepositoriesList() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		if s.pluginsManager == nil {
			writeInternal(w, errors.New("plugin manager is not available"))
			return
		}
		repos, err := s.pluginsManager.ListRepositories(r.Context())
		if err != nil {
			writeInternal(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": repos})
	}}
}

func (s *Server) routePluginRepositoriesPut() *route {
	return &route{scope: scopes.SystemWrite, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		if s.pluginsManager == nil {
			writeInternal(w, errors.New("plugin manager is not available"))
			return
		}
		var body struct {
			Items []pluginmanager.Repository `json:"items"`
		}
		if !decodeBody(w, r, &body) {
			return
		}
		saved, err := s.pluginsManager.SaveRepositories(r.Context(), body.Items)
		if err != nil {
			pluginManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": saved})
	}}
}

func (s *Server) routePluginCatalog() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		if s.pluginsManager == nil {
			writeInternal(w, errors.New("plugin manager is not available"))
			return
		}
		result, err := s.pluginsManager.Catalog(r.Context())
		if err != nil {
			writeInternal(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	}}
}

func (s *Server) routePluginInstall(id string) *route {
	return &route{scope: scopes.SystemWrite, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		if s.pluginsManager == nil {
			writeInternal(w, errors.New("plugin manager is not available"))
			return
		}
		var body struct {
			Version       string `json:"version"`
			RepositoryURL string `json:"repository_url"`
		}
		if r.Body != nil {
			raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
			if err != nil {
				writeValidation(w, http.StatusBadRequest, FieldError{Field: "$", Message: "request body is too large"})
				return
			}
			if strings.TrimSpace(string(raw)) != "" {
				dec := json.NewDecoder(strings.NewReader(string(raw)))
				if err := dec.Decode(&body); err != nil {
					writeValidation(w, http.StatusBadRequest, FieldError{Field: "$", Message: "request body is not valid JSON"})
					return
				}
			}
		}
		installed, err := s.pluginsManager.Install(r.Context(), id, body.Version, body.RepositoryURL)
		if err != nil {
			pluginManagerError(w, err)
			return
		}
		snap, ok := s.plugins.Get(id)
		if !ok {
			writeInternal(w, errors.New("installed plugin did not register"))
			return
		}
		_ = installed
		writeJSON(w, http.StatusCreated, pluginDTOFromSnapshot(snap))
	}}
}

func (s *Server) routePluginUpload() *route {
	return &route{scope: scopes.SystemWrite, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		if s.pluginsManager == nil {
			writeInternal(w, errors.New("plugin manager is not available"))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, (256<<20)+(8<<20))
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: "file", Message: "file exceeds the size limit"})
				return
			}
			writeValidation(w, http.StatusBadRequest, FieldError{Field: "$", Message: "multipart form is required"})
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: "file", Message: "file is required"})
			return
		}
		defer file.Close()
		filename := ""
		if header != nil {
			filename = header.Filename
		}
		meta := pluginmanager.UploadMetadata{
			ID: r.FormValue("id"), Name: r.FormValue("name"), Version: r.FormValue("version"),
			Developer: r.FormValue("developer"), Description: r.FormValue("description"),
			Category: r.FormValue("category"), ImageURL: r.FormValue("image_url"),
			Changelog: r.FormValue("changelog"), Filename: filename,
		}
		installed, err := s.pluginsManager.Upload(r.Context(), meta, file)
		if err != nil {
			pluginManagerError(w, err)
			return
		}
		snap, ok := s.plugins.Get(installed.ID)
		if !ok {
			writeInternal(w, errors.New("uploaded plugin did not register"))
			return
		}
		writeJSON(w, http.StatusCreated, pluginDTOFromSnapshot(snap))
	}}
}
