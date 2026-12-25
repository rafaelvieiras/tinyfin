package native

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

type pluginDTO struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Name        string     `json:"name"`
	DisplayName string     `json:"display_name"`
	Description string     `json:"description"`
	Mode        string     `json:"mode"`
	Source      string     `json:"source"`
	Status      string     `json:"status"`
	Executable  string     `json:"executable"`
	Version     string     `json:"version"`
	Protocol    int        `json:"protocol"`
	Restartable bool       `json:"restartable"`
	Restarts    int        `json:"restarts"`
	StartedAt   *time.Time `json:"started_at"`
	LastError   string     `json:"last_error"`
}

func pluginDTOFromSnapshot(s pluginregistry.Snapshot) pluginDTO {
	return pluginDTO{
		ID: s.ID, Kind: s.Kind, Name: s.Name, DisplayName: s.DisplayName, Description: s.Description,
		Mode: s.Status.Mode, Source: s.Status.Source, Status: s.Status.State,
		Executable: s.Status.Executable, Version: s.Status.Version, Protocol: s.Status.Protocol,
		Restartable: s.Restartable, Restarts: s.Status.Restarts, StartedAt: s.Status.StartedAt,
		LastError: s.Status.LastError,
	}
}

func (s *Server) routePluginsList() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, p *principal, _ storage.NativeKeyID) {
		items := []pluginDTO{}
		for _, snap := range s.plugins.List() {
			items = append(items, pluginDTOFromSnapshot(snap))
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	}}
}

func (s *Server) routePluginGet(id string) *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, p *principal, _ storage.NativeKeyID) {
		snap, ok := s.plugins.Get(id)
		if !ok {
			writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "no such plugin"))
			return
		}
		writeJSON(w, http.StatusOK, pluginDTOFromSnapshot(snap))
	}}
}

func (s *Server) routePluginRestart(id string) *route {
	return &route{scope: scopes.SystemWrite, handler: func(w http.ResponseWriter, r *http.Request, p *principal, _ storage.NativeKeyID) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		snap, err := s.plugins.Restart(ctx, id)
		if err != nil {
			switch {
			case errors.Is(err, pluginregistry.ErrNotFound):
				writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "no such plugin"))
			case errors.Is(err, pluginregistry.ErrNotRestartable):
				writeProblem(w, newProblem(http.StatusConflict, CodeConflict, "plugin is not restartable"))
			default:
				writeProblem(w, newProblem(http.StatusInternalServerError, CodeInternalError, "restarting plugin: "+err.Error()))
			}
			return
		}
		writeJSON(w, http.StatusOK, pluginDTOFromSnapshot(snap))
	}}
}
