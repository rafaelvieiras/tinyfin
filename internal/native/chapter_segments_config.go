package native

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/rafaelvieiras/tinyfin/internal/mediasegments"
)

type chapterSegmentsConfigDTO struct {
	PluginID   string `json:"plugin_id"`
	Configured bool   `json:"configured"`
	Intro      string `json:"intro"`
	Commercial string `json:"commercial"`
	Preview    string `json:"preview"`
	Recap      string `json:"recap"`
	Outro      string `json:"outro"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

func (s *Server) chapterSegmentsConfigState(ctx context.Context) (chapterSegmentsConfigDTO, error) {
	patterns := mediasegments.DefaultPatterns()
	out := chapterSegmentsConfigDTO{PluginID: mediasegments.PluginID}
	if s.pluginsManager != nil {
		raw, ok, err := s.pluginsManager.PluginConfig(ctx, mediasegments.PluginID)
		if err != nil {
			return out, err
		}
		if ok && len(raw) > 0 {
			patterns, err = mediasegments.ParsePatterns(raw)
			if err != nil {
				return out, err
			}
			out.Configured = true
		}
		if t, err := s.pluginsManager.ConfigUpdatedAt(ctx, mediasegments.PluginID); err == nil && t != nil {
			out.UpdatedAt = t.Format("2006-01-02T15:04:05Z07:00")
		}
	}
	out.Intro = patterns.Intro
	out.Commercial = patterns.Commercial
	out.Preview = patterns.Preview
	out.Recap = patterns.Recap
	out.Outro = patterns.Outro
	return out, nil
}

func writeChapterPatternProblem(w http.ResponseWriter, err error) {
	var pe *mediasegments.PatternFieldError
	switch {
	case errors.As(err, &pe):
		writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: pe.Field, Message: pe.Message})
	default:
		writeInternal(w, err)
	}
}

func (s *Server) chapterSegmentsConfigGet(w http.ResponseWriter, r *http.Request) {
	state, err := s.chapterSegmentsConfigState(r.Context())
	if err != nil {
		writeChapterPatternProblem(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) chapterSegmentsConfigPut(w http.ResponseWriter, r *http.Request) {
	if s.pluginsManager == nil {
		writeInternal(w, errors.New("plugin manager is not available"))
		return
	}
	var body struct {
		Intro      json.RawMessage `json:"intro"`
		Commercial json.RawMessage `json:"commercial"`
		Preview    json.RawMessage `json:"preview"`
		Recap      json.RawMessage `json:"recap"`
		Outro      json.RawMessage `json:"outro"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	current := mediasegments.DefaultPatterns()
	if raw, ok, err := s.pluginsManager.PluginConfig(r.Context(), mediasegments.PluginID); err != nil {
		writeChapterPatternProblem(w, err)
		return
	} else if ok && len(raw) > 0 {
		current, err = mediasegments.ParsePatterns(raw)
		if err != nil {
			writeChapterPatternProblem(w, err)
			return
		}
	}
	fields := map[string]json.RawMessage{}
	if len(body.Intro) > 0 {
		fields["intro"] = body.Intro
	}
	if len(body.Commercial) > 0 {
		fields["commercial"] = body.Commercial
	}
	if len(body.Preview) > 0 {
		fields["preview"] = body.Preview
	}
	if len(body.Recap) > 0 {
		fields["recap"] = body.Recap
	}
	if len(body.Outro) > 0 {
		fields["outro"] = body.Outro
	}
	patch, err := json.Marshal(fields)
	if err != nil {
		writeInternal(w, err)
		return
	}
	updated, err := mediasegments.ApplyPatterns(current, patch)
	if err != nil {
		writeChapterPatternProblem(w, err)
		return
	}
	if err := s.pluginsManager.SavePluginConfig(r.Context(), mediasegments.PluginID, mediasegments.EncodePatterns(updated)); err != nil {
		writeChapterPatternProblem(w, err)
		return
	}
	state, err := s.chapterSegmentsConfigState(r.Context())
	if err != nil {
		writeChapterPatternProblem(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) chapterSegmentsConfigDelete(w http.ResponseWriter, r *http.Request) {
	if s.pluginsManager == nil {
		writeInternal(w, errors.New("plugin manager is not available"))
		return
	}
	if err := s.pluginsManager.DeletePluginConfig(r.Context(), mediasegments.PluginID); err != nil {
		writeChapterPatternProblem(w, err)
		return
	}
	state, err := s.chapterSegmentsConfigState(r.Context())
	if err != nil {
		writeChapterPatternProblem(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}
