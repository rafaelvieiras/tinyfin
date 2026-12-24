package native

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

const (
	defaultKeyLifetime = 90 * 24 * time.Hour
	maxKeyLifetime     = 365 * 24 * time.Hour
	defaultListLimit   = 50
	maxListLimit       = 200
)

type keyDTO struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Owner         string     `json:"owner"`
	ParentID      *string    `json:"parent_id"`
	Scopes        []string   `json:"scopes"`
	Token         string     `json:"token,omitempty"`
	TokenPrefix   string     `json:"token_prefix"`
	CreatedAt     time.Time  `json:"created_at"`
	ExpiresAt     time.Time  `json:"expires_at"`
	RevokedAt     *time.Time `json:"revoked_at"`
	Status        string     `json:"status"`
	LastUsedAt    *time.Time `json:"last_used_at"`
	LastIP        string     `json:"last_ip"`
	LastUserAgent string     `json:"last_user_agent"`
	UseCount      int64      `json:"use_count"`
	CreatedBy     string     `json:"created_by"`
}

func (s *Server) keyStatus(k storage.NativeKey, now time.Time) string {
	switch {
	case k.RevokedAt != nil:
		return "revoked"
	case !k.ExpiresAt.After(now):
		return "expired"
	default:
		return "active"
	}
}

func (s *Server) keyDTO(k storage.NativeKey, token string) keyDTO {
	now := s.now()
	dto := keyDTO{
		ID: string(k.ID), Name: k.Name, Owner: string(k.OwnerUserID), Scopes: append([]string{}, k.Scopes...),
		Token: token, TokenPrefix: k.TokenPrefix, CreatedAt: k.CreatedAt, ExpiresAt: k.ExpiresAt,
		RevokedAt: k.RevokedAt, Status: s.keyStatus(k, now), LastUsedAt: k.LastUsedAt,
		LastIP: k.LastIP, LastUserAgent: k.LastUserAgent, UseCount: k.UseCount, CreatedBy: string(k.CreatedBy),
	}
	if k.ParentKeyID != "" {
		p := string(k.ParentKeyID)
		dto.ParentID = &p
	}
	if dto.Scopes == nil {
		dto.Scopes = []string{}
	}
	return dto
}

func (s *Server) canSeeKey(p *principal, k storage.NativeKey) bool {
	if p.User.IsAdministrator {
		return true
	}
	return k.OwnerUserID == p.User.ID || k.CreatedBy == p.User.ID
}

func (s *Server) loadVisibleKey(w http.ResponseWriter, r *http.Request, p *principal, rawID string) (storage.NativeKey, bool) {
	if rawID == "" {
		writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "no such key"))
		return storage.NativeKey{}, false
	}
	key, err := s.store.GetNativeKey(r.Context(), storage.NativeKeyID(rawID))
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "no such key"))
		} else {
			writeInternal(w, err)
		}
		return storage.NativeKey{}, false
	}
	if !s.canSeeKey(p, key) {
		writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "no such key"))
		return storage.NativeKey{}, false
	}
	return key, true
}

func decodeBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		writeValidation(w, http.StatusBadRequest, FieldError{Field: "$", Message: "request body is missing or is not valid JSON"})
		return false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeValidation(w, http.StatusBadRequest, FieldError{Field: "$", Message: "request body must be one JSON value"})
		return false
	}
	return true
}

func validName(name string) (string, *FieldError) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", &FieldError{Field: "name", Message: "name is required"}
	}
	if len(trimmed) > 100 {
		return "", &FieldError{Field: "name", Message: "name must be at most 100 characters"}
	}
	return trimmed, nil
}

// validateScopes checks the known names and normalizes the list. A missing
// or empty scope list is a validation error.
func validateScopes(list []string) ([]string, []FieldError) {
	if len(list) == 0 {
		return nil, []FieldError{{Field: "scopes", Message: "at least one scope is required"}}
	}
	var errs []FieldError
	for _, name := range list {
		if !scopes.Valid(name) {
			errs = append(errs, FieldError{Field: "scopes", Message: "unknown scope \"" + name + "\""})
		}
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return scopes.Normalize(list), nil
}

func parseExpiry(raw string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

func encodeCursor(at time.Time, id storage.NativeKeyID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(at.UTC().Format(time.RFC3339Nano) + "|" + string(id)))
}

func decodeCursor(raw string) (time.Time, storage.NativeKeyID, bool) {
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return time.Time{}, "", false
	}
	atText, id, ok := strings.Cut(string(b), "|")
	if !ok || id == "" {
		return time.Time{}, "", false
	}
	at, err := time.Parse(time.RFC3339Nano, atText)
	if err != nil {
		return time.Time{}, "", false
	}
	return at.UTC(), storage.NativeKeyID(id), true
}

func listLimit(raw string) (int, *FieldError) {
	if raw == "" {
		return defaultListLimit, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 || n > maxListLimit {
		return 0, &FieldError{Field: "limit", Message: "limit must be between 1 and 200"}
	}
	return n, nil
}

// --- meta / me ---

func (s *Server) routeMeta() *route {
	return &route{handler: func(w http.ResponseWriter, r *http.Request, p *principal, _ storage.NativeKeyID) {
		grantable := append([]string{}, p.Scopes...)
		if grantable == nil {
			grantable = []string{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"api_version": "v1",
			"scopes":      scopes.Catalogue(),
			"grantable":   grantable,
		})
	}}
}

func (s *Server) routeMe() *route {
	return &route{handler: func(w http.ResponseWriter, r *http.Request, p *principal, _ storage.NativeKeyID) {
		owner := map[string]string{"id": string(p.User.ID), "name": p.User.Name}
		out := map[string]any{
			"credential": p.Kind,
			"owner":      owner,
			"scopes":     append([]string{}, p.Scopes...),
			"expires_at": nil,
		}
		if p.Kind == "key" && p.Key != nil {
			out["key_id"] = string(p.Key.ID)
			out["key_name"] = p.Key.Name
			out["expires_at"] = p.Key.ExpiresAt
			if p.Key.ParentKeyID != "" {
				out["parent_id"] = string(p.Key.ParentKeyID)
			}
		}
		writeJSON(w, http.StatusOK, out)
	}}
}

// --- list / create ---

func (s *Server) routeKeysList() *route {
	return &route{scope: scopes.KeysRead, handler: func(w http.ResponseWriter, r *http.Request, p *principal, _ storage.NativeKeyID) {
		q := r.URL.Query()
		limit, lerr := listLimit(q.Get("limit"))
		if lerr != nil {
			writeValidation(w, http.StatusUnprocessableEntity, *lerr)
			return
		}
		query := storage.NativeKeyQuery{Limit: limit}
		if !p.User.IsAdministrator {
			query.VisibleTo = p.User.ID
		}
		if cur := q.Get("cursor"); cur != "" {
			at, id, ok := decodeCursor(cur)
			if !ok {
				writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: "cursor", Message: "cursor is not valid"})
				return
			}
			query.BeforeCreatedAt, query.BeforeID = &at, id
		}
		page, err := s.store.QueryNativeKeys(r.Context(), query)
		if err != nil {
			writeInternal(w, err)
			return
		}
		items := make([]keyDTO, 0, len(page.Keys))
		for _, k := range page.Keys {
			items = append(items, s.keyDTO(k, ""))
		}
		var next *string
		if page.NextCursor != "" && len(page.Keys) > 0 {
			last := page.Keys[len(page.Keys)-1]
			c := encodeCursor(last.CreatedAt, last.ID)
			next = &c
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": next})
	}}
}

type createKeyRequest struct {
	Name      string   `json:"name"`
	Scopes    []string `json:"scopes"`
	ExpiresAt *string  `json:"expires_at"`
}

func (s *Server) routeKeysCreate() *route {
	return &route{scope: scopes.KeysWrite, handler: func(w http.ResponseWriter, r *http.Request, p *principal, _ storage.NativeKeyID) {
		var req createKeyRequest
		if !decodeBody(w, r, &req) {
			return
		}
		name, nerr := validName(req.Name)
		if nerr != nil {
			writeValidation(w, http.StatusUnprocessableEntity, *nerr)
			return
		}
		list, serrs := validateScopes(req.Scopes)
		if len(serrs) > 0 {
			writeValidation(w, http.StatusUnprocessableEntity, serrs...)
			return
		}
		if missing := scopes.FirstMissing(list, p.Scopes); missing != "" {
			writeProblem(w, newProblem(http.StatusForbidden, CodeScopeNotGrantable,
				"scope \""+missing+"\" is not grantable by this credential"))
			return
		}
		now := s.now().UTC()
		expires := now.Add(defaultKeyLifetime)
		if req.ExpiresAt != nil && strings.TrimSpace(*req.ExpiresAt) != "" {
			t, err := parseExpiry(*req.ExpiresAt)
			if err != nil {
				writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: "expires_at", Message: "expires_at must be an RFC 3339 timestamp"})
				return
			}
			expires = t
		}
		if !expires.After(now) {
			writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: "expires_at", Message: "expires_at must be in the future"})
			return
		}
		if expires.After(now.Add(maxKeyLifetime)) {
			writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: "expires_at", Message: "expires_at cannot be more than 365 days away"})
			return
		}
		var parentID storage.NativeKeyID
		if p.Kind == "key" && p.Key != nil {
			parentID = p.Key.ID
			if expires.After(p.Key.ExpiresAt) {
				writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: "expires_at", Message: "expires_at cannot pass the parent key's expiry"})
				return
			}
		}
		id, err := newKeyID()
		if err != nil {
			writeInternal(w, err)
			return
		}
		token, err := newToken()
		if err != nil {
			writeInternal(w, err)
			return
		}
		key := storage.NativeKey{
			ID: storage.NativeKeyID(id), OwnerUserID: p.User.ID, ParentKeyID: parentID, Name: name,
			Scopes: list, TokenHash: hashToken(token), TokenPrefix: tokenPrefix(token),
			CreatedAt: now, ExpiresAt: expires, CreatedBy: p.User.ID,
		}
		created, err := s.store.CreateNativeKey(r.Context(), key)
		if err != nil {
			if errors.Is(err, storage.ErrNativeKeyNameTaken) {
				writeProblem(w, newProblem(http.StatusConflict, CodeConflict, "a key with this name already exists for this owner"))
			} else {
				writeInternal(w, err)
			}
			return
		}
		writeJSON(w, http.StatusCreated, s.keyDTO(created, token))
	}}
}

// --- get / patch / delete / rotate / usage ---

func (s *Server) routeKeyGet(rawID string) *route {
	return &route{scope: scopes.KeysRead, handler: func(w http.ResponseWriter, r *http.Request, p *principal, _ storage.NativeKeyID) {
		key, ok := s.loadVisibleKey(w, r, p, rawID)
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, s.keyDTO(key, ""))
	}}
}

type patchKeyRequest struct {
	Name      *string         `json:"name"`
	Scopes    json.RawMessage `json:"scopes"`
	ExpiresAt json.RawMessage `json:"expires_at"`
}

func (s *Server) routeKeyPatch(rawID string) *route {
	return &route{scope: scopes.KeysWrite, handler: func(w http.ResponseWriter, r *http.Request, p *principal, _ storage.NativeKeyID) {
		key, ok := s.loadVisibleKey(w, r, p, rawID)
		if !ok {
			return
		}
		if key.RevokedAt != nil {
			writeProblem(w, newProblem(http.StatusConflict, CodeConflict, "a revoked key cannot be changed"))
			return
		}
		var req patchKeyRequest
		if !decodeBody(w, r, &req) {
			return
		}
		updated := key
		if req.Name != nil {
			name, nerr := validName(*req.Name)
			if nerr != nil {
				writeValidation(w, http.StatusUnprocessableEntity, *nerr)
				return
			}
			updated.Name = name
		}
		if req.Scopes != nil {
			var list []string
			if err := json.Unmarshal(req.Scopes, &list); err != nil || list == nil {
				writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: "scopes", Message: "scopes must be an array of scope names"})
				return
			}
			valid, serrs := validateScopes(list)
			if len(serrs) > 0 {
				writeValidation(w, http.StatusUnprocessableEntity, serrs...)
				return
			}
			if missing := scopes.FirstMissing(valid, key.Scopes); missing != "" {
				writeProblem(w, newProblem(http.StatusForbidden, CodeScopeNotGrantable,
					"scope \""+missing+"\" cannot be added by PATCH; create a new key to widen"))
				return
			}
			updated.Scopes = valid
		}
		if req.ExpiresAt != nil {
			var raw string
			if err := json.Unmarshal(req.ExpiresAt, &raw); err != nil {
				writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: "expires_at", Message: "expires_at must be an RFC 3339 timestamp"})
				return
			}
			t, err := parseExpiry(raw)
			if err != nil {
				writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: "expires_at", Message: "expires_at must be an RFC 3339 timestamp"})
				return
			}
			now := s.now().UTC()
			if t.After(key.ExpiresAt) {
				writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: "expires_at", Message: "expires_at cannot be extended by PATCH"})
				return
			}
			if !t.After(now) {
				writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: "expires_at", Message: "expires_at must be in the future"})
				return
			}
			updated.ExpiresAt = t
		}
		if err := s.store.UpdateNativeKey(r.Context(), updated); err != nil {
			if errors.Is(err, storage.ErrNativeKeyNameTaken) {
				writeProblem(w, newProblem(http.StatusConflict, CodeConflict, "a key with this name already exists for this owner"))
			} else if errors.Is(err, storage.ErrNotFound) {
				writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "no such key"))
			} else {
				writeInternal(w, err)
			}
			return
		}
		fresh, err := s.store.GetNativeKey(r.Context(), updated.ID)
		if err != nil {
			writeInternal(w, err)
			return
		}
		writeJSON(w, http.StatusOK, s.keyDTO(fresh, ""))
	}}
}

func (s *Server) routeKeyDelete(rawID string) *route {
	return &route{scope: scopes.KeysWrite, handler: func(w http.ResponseWriter, r *http.Request, p *principal, _ storage.NativeKeyID) {
		key, ok := s.loadVisibleKey(w, r, p, rawID)
		if !ok {
			return
		}
		if key.RevokedAt == nil {
			now := s.now().UTC()
			key.RevokedAt = &now
			if err := s.store.UpdateNativeKey(r.Context(), key); err != nil {
				if errors.Is(err, storage.ErrNotFound) {
					writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "no such key"))
				} else {
					writeInternal(w, err)
				}
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}}
}

func (s *Server) routeKeyRotate(rawID string) *route {
	return &route{scope: scopes.KeysWrite, handler: func(w http.ResponseWriter, r *http.Request, p *principal, _ storage.NativeKeyID) {
		key, ok := s.loadVisibleKey(w, r, p, rawID)
		if !ok {
			return
		}
		if key.RevokedAt != nil {
			writeProblem(w, newProblem(http.StatusConflict, CodeConflict, "a revoked key cannot be rotated"))
			return
		}
		token, err := newToken()
		if err != nil {
			writeInternal(w, err)
			return
		}
		key.TokenHash = hashToken(token)
		key.TokenPrefix = tokenPrefix(token)
		if err := s.store.UpdateNativeKey(r.Context(), key); err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "no such key"))
			} else {
				writeInternal(w, err)
			}
			return
		}
		fresh, err := s.store.GetNativeKey(r.Context(), key.ID)
		if err != nil {
			writeInternal(w, err)
			return
		}
		writeJSON(w, http.StatusOK, s.keyDTO(fresh, token))
	}}
}

func (s *Server) routeKeyUsage(rawID string) *route {
	return &route{scope: scopes.KeysRead, handler: func(w http.ResponseWriter, r *http.Request, p *principal, _ storage.NativeKeyID) {
		key, ok := s.loadVisibleKey(w, r, p, rawID)
		if !ok {
			return
		}
		limit := 50
		if raw := r.URL.Query().Get("limit"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n <= 0 || n > maxListLimit {
				writeValidation(w, http.StatusUnprocessableEntity, FieldError{Field: "limit", Message: "limit must be between 1 and 200"})
				return
			}
			limit = n
		}
		rows, err := s.store.QueryNativeKeyUsage(r.Context(), key.ID, limit)
		if err != nil {
			writeInternal(w, err)
			return
		}
		type usageDTO struct {
			At        time.Time `json:"at"`
			Method    string    `json:"method"`
			Path      string    `json:"path"`
			Status    int       `json:"status"`
			IP        string    `json:"ip"`
			UserAgent string    `json:"user_agent"`
			Reason    string    `json:"reason"`
		}
		entries := make([]usageDTO, 0, len(rows))
		for _, u := range rows {
			entries = append(entries, usageDTO{u.At, u.Method, u.Path, u.Status, u.IP, u.UserAgent, u.Reason})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"key_id":          string(key.ID),
			"use_count":       key.UseCount,
			"last_used_at":    key.LastUsedAt,
			"last_ip":         key.LastIP,
			"last_user_agent": key.LastUserAgent,
			"entries":         entries,
		})
	}}
}
