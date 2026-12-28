package transcode

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
)

// WorkerConfig configures the HTTP worker role (docs/23).
type WorkerConfig struct {
	ID       string
	Capacity Capacity
	Secret   string
	Manager  *Manager
}

type capacityResponse struct {
	ID       string   `json:"id"`
	Capacity Capacity `json:"capacity"`
}

type workerStatusResponse struct {
	SessionID string `json:"sessionId"`
	Done      bool   `json:"done"`
	Error     string `json:"error,omitempty"`
	Written   int    `json:"written"`
}

var workerFileName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// NewWorkerHandler serves the internal worker protocol under
// /internal/transcode/v1. It is mounted on the worker process only, never on
// the Jellyfin-compatible API listener. When cfg.Secret is non-empty every
// request must carry Authorization: Bearer <secret> (constant-time compare).
func NewWorkerHandler(cfg WorkerConfig) http.Handler {
	if cfg.Manager == nil {
		panic("transcode: worker handler without a manager")
	}
	if cfg.ID == "" {
		cfg.ID = "worker"
	}
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if cfg.Secret != "" {
				got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
				if len(got) != len(cfg.Secret) || subtle.ConstantTimeCompare([]byte(got), []byte(cfg.Secret)) != 1 {
					writeWorkerError(w, http.StatusUnauthorized, "unauthorized")
					return
				}
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeWorkerJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /internal/transcode/v1/capacity", auth(func(w http.ResponseWriter, r *http.Request) {
		writeWorkerJSON(w, http.StatusOK, capacityResponse{ID: cfg.ID, Capacity: cfg.Capacity})
	}))
	mux.HandleFunc("POST /internal/transcode/v1/jobs/{key}", auth(func(w http.ResponseWriter, r *http.Request) {
		key := r.PathValue("key")
		var req Request
		if err := decodeWorkerJSON(r, &req); err != nil {
			writeWorkerError(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := cfg.Manager.Start(context.Background(), key, req); err != nil {
			writeWorkerError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeWorkerJSON(w, http.StatusCreated, map[string]string{"sessionId": key})
	}))
	mux.HandleFunc("POST /internal/transcode/v1/jobs/{key}/touch", auth(func(w http.ResponseWriter, r *http.Request) {
		job, ok := cfg.Manager.Get(r.PathValue("key"))
		if !ok {
			writeWorkerError(w, http.StatusNotFound, "no such job")
			return
		}
		job.Touch()
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /internal/transcode/v1/jobs/{key}/watch", auth(func(w http.ResponseWriter, r *http.Request) {
		job, ok := cfg.Manager.Get(r.PathValue("key"))
		if !ok {
			writeWorkerError(w, http.StatusNotFound, "no such job")
			return
		}
		var body struct {
			ClientTicks int64 `json:"clientTicks"`
		}
		if err := decodeWorkerJSON(r, &body); err != nil {
			writeWorkerError(w, http.StatusBadRequest, err.Error())
			return
		}
		job.WatchClientPosition(body.ClientTicks)
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("GET /internal/transcode/v1/jobs/{key}/status", auth(func(w http.ResponseWriter, r *http.Request) {
		job, ok := cfg.Manager.Get(r.PathValue("key"))
		if !ok {
			writeWorkerError(w, http.StatusNotFound, "no such job")
			return
		}
		ext := r.URL.Query().Get("ext")
		if ext == "" {
			ext = "ts"
		}
		out := workerStatusResponse{SessionID: job.SessionID(), Done: job.Done(), Written: job.Written(ext)}
		if err := job.Err(); err != nil {
			out.Error = err.Error()
		}
		writeWorkerJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("GET /internal/transcode/v1/jobs/{key}/playlist", auth(func(w http.ResponseWriter, r *http.Request) {
		job, ok := cfg.Manager.Get(r.PathValue("key"))
		if !ok {
			writeWorkerError(w, http.StatusNotFound, "no such job")
			return
		}
		data, err := job.ReadPlaylist()
		if os.IsNotExist(err) {
			writeWorkerError(w, http.StatusNotFound, "playlist not ready")
			return
		}
		if err != nil {
			writeWorkerError(w, http.StatusInternalServerError, err.Error())
			return
		}
		job.Touch()
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}))
	fileHandler := auth(func(w http.ResponseWriter, r *http.Request) {
		job, ok := cfg.Manager.Get(r.PathValue("key"))
		if !ok {
			writeWorkerError(w, http.StatusNotFound, "no such job")
			return
		}
		name := r.PathValue("name")
		if !workerFileName.MatchString(name) {
			writeWorkerError(w, http.StatusBadRequest, "invalid file name")
			return
		}
		if !job.FileExists(name) {
			writeWorkerError(w, http.StatusNotFound, "no such file")
			return
		}
		job.Touch()
		_ = job.ServeFile(w, r, name)
	})
	mux.HandleFunc("GET /internal/transcode/v1/jobs/{key}/files/{name}", fileHandler)
	mux.HandleFunc("HEAD /internal/transcode/v1/jobs/{key}/files/{name}", fileHandler)
	mux.HandleFunc("DELETE /internal/transcode/v1/jobs/{key}", auth(func(w http.ResponseWriter, r *http.Request) {
		cfg.Manager.Stop(r.PathValue("key"))
		w.WriteHeader(http.StatusNoContent)
	}))
	return mux
}

func decodeWorkerJSON(r *http.Request, dst any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return errors.New("empty body")
	}
	return json.Unmarshal(body, dst)
}

func writeWorkerJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeWorkerError(w http.ResponseWriter, status int, msg string) {
	writeWorkerJSON(w, status, map[string]string{"error": msg})
}

// StopWorkerManager stops all jobs when the worker process shuts down.
func StopWorkerManager(m *Manager) { m.StopAll() }
