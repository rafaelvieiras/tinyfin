package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

const nativeKeyColumns = `id, owner_user_id, parent_key_id, name, scopes, token_hash, token_prefix,
	created_at, expires_at, last_used_at, last_ip, last_user_agent, use_count, revoked_at, created_by`

func scanNativeKey(rs rowScanner) (storage.NativeKey, error) {
	var (
		key                                    storage.NativeKey
		id, owner, parent, name, scopes        string
		tokenHash, tokenPrefix, lastIP, lastUA string
		createdBy                              string
		lastUsed, revoked                      sql.NullTime
	)
	if err := rs.Scan(&id, &owner, &parent, &name, &scopes, &tokenHash, &tokenPrefix,
		&key.CreatedAt, &key.ExpiresAt, &lastUsed, &lastIP, &lastUA, &key.UseCount, &revoked, &createdBy); err != nil {
		return storage.NativeKey{}, err
	}
	key.ID = storage.NativeKeyID(id)
	key.OwnerUserID = storage.UserID(owner)
	key.ParentKeyID = storage.NativeKeyID(parent)
	key.Name = name
	if scopes != "" {
		if err := json.Unmarshal([]byte(scopes), &key.Scopes); err != nil {
			return storage.NativeKey{}, fmt.Errorf("sqlite: decoding native key scopes: %w", err)
		}
	}
	if key.Scopes == nil {
		key.Scopes = []string{}
	}
	key.TokenHash = tokenHash
	key.TokenPrefix = tokenPrefix
	if lastUsed.Valid {
		t := lastUsed.Time
		key.LastUsedAt = &t
	}
	key.LastIP = lastIP
	key.LastUserAgent = lastUA
	if revoked.Valid {
		t := revoked.Time
		key.RevokedAt = &t
	}
	key.CreatedBy = storage.UserID(createdBy)
	return key, nil
}

func encodeScopes(scopes []string) string {
	if scopes == nil {
		scopes = []string{}
	}
	b, _ := json.Marshal(scopes)
	return string(b)
}

func isNativeKeyNameTaken(err error) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	return strings.Contains(text, "UNIQUE constraint failed") && strings.Contains(text, "native_keys.owner_user_id")
}

func (s *Store) CreateNativeKey(ctx context.Context, key storage.NativeKey) (storage.NativeKey, error) {
	_, err := s.exec(ctx, `INSERT INTO native_keys
		(id, owner_user_id, parent_key_id, name, scopes, token_hash, token_prefix, created_at, expires_at,
		 last_ip, last_user_agent, use_count, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, '', '', 0, ?)`,
		string(key.ID), string(key.OwnerUserID), string(key.ParentKeyID), key.Name, encodeScopes(key.Scopes),
		key.TokenHash, key.TokenPrefix, key.CreatedAt, key.ExpiresAt, string(key.CreatedBy))
	if err != nil {
		if isNativeKeyNameTaken(err) {
			return storage.NativeKey{}, fmt.Errorf("sqlite: creating native key %q: %w", key.Name, storage.ErrNativeKeyNameTaken)
		}
		return storage.NativeKey{}, fmt.Errorf("sqlite: creating native key %q: %w", key.Name, err)
	}
	return s.GetNativeKey(ctx, key.ID)
}

func (s *Store) GetNativeKey(ctx context.Context, id storage.NativeKeyID) (storage.NativeKey, error) {
	row := s.ex.QueryRowContext(ctx, `SELECT `+nativeKeyColumns+` FROM native_keys WHERE id = ?`, string(id))
	key, err := scanNativeKey(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return storage.NativeKey{}, fmt.Errorf("sqlite: native key %q not found: %w", id, storage.ErrNotFound)
		}
		return storage.NativeKey{}, fmt.Errorf("sqlite: getting native key %q: %w", id, err)
	}
	return key, nil
}

func (s *Store) LookupNativeKeyByHash(ctx context.Context, hash string) (storage.NativeKey, error) {
	row := s.ex.QueryRowContext(ctx, `SELECT `+nativeKeyColumns+` FROM native_keys WHERE token_hash = ?`, hash)
	key, err := scanNativeKey(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return storage.NativeKey{}, fmt.Errorf("sqlite: native key hash not found: %w", storage.ErrNotFound)
		}
		return storage.NativeKey{}, fmt.Errorf("sqlite: looking up native key: %w", err)
	}
	return key, nil
}

func (s *Store) QueryNativeKeys(ctx context.Context, q storage.NativeKeyQuery) (storage.NativeKeyPage, error) {
	if q.Limit <= 0 {
		return storage.NativeKeyPage{}, fmt.Errorf("sqlite: native key query limit must be positive")
	}
	var where []string
	var args []any
	if q.VisibleTo != "" {
		where = append(where, "(owner_user_id = ? OR created_by = ?)")
		args = append(args, string(q.VisibleTo), string(q.VisibleTo))
	}
	if q.BeforeCreatedAt != nil || q.BeforeID != "" {
		if q.BeforeCreatedAt == nil || q.BeforeID == "" {
			return storage.NativeKeyPage{}, fmt.Errorf("sqlite: native key cursor needs both time and id")
		}
		where = append(where, "(created_at < ? OR (created_at = ? AND id < ?))")
		args = append(args, *q.BeforeCreatedAt, *q.BeforeCreatedAt, string(q.BeforeID))
	}
	query := `SELECT ` + nativeKeyColumns + ` FROM native_keys`
	if len(where) > 0 {
		query += ` WHERE ` + strings.Join(where, " AND ")
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, q.Limit+1)
	rows, err := s.ex.QueryContext(ctx, query, args...)
	if err != nil {
		return storage.NativeKeyPage{}, fmt.Errorf("sqlite: querying native keys: %w", err)
	}
	defer rows.Close()
	var out []storage.NativeKey
	for rows.Next() {
		key, err := scanNativeKey(rows)
		if err != nil {
			return storage.NativeKeyPage{}, fmt.Errorf("sqlite: scanning native key: %w", err)
		}
		out = append(out, key)
	}
	if err := rows.Err(); err != nil {
		return storage.NativeKeyPage{}, err
	}
	page := storage.NativeKeyPage{}
	if len(out) > q.Limit {
		out = out[:q.Limit]
		page.NextCursor = out[len(out)-1].ID
	}
	page.Keys = out
	return page, nil
}

func (s *Store) UpdateNativeKey(ctx context.Context, key storage.NativeKey) error {
	res, err := s.exec(ctx, `UPDATE native_keys SET
		name = ?, scopes = ?, token_hash = ?, token_prefix = ?, expires_at = ?, revoked_at = ?
		WHERE id = ?`,
		key.Name, encodeScopes(key.Scopes), key.TokenHash, key.TokenPrefix, key.ExpiresAt, key.RevokedAt, string(key.ID))
	if err != nil {
		if isNativeKeyNameTaken(err) {
			return fmt.Errorf("sqlite: updating native key %q: %w", key.ID, storage.ErrNativeKeyNameTaken)
		}
		return fmt.Errorf("sqlite: updating native key %q: %w", key.ID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("sqlite: updating native key %q: %w", key.ID, err)
	}
	if n == 0 {
		return fmt.Errorf("sqlite: native key %q not found: %w", key.ID, storage.ErrNotFound)
	}
	return nil
}

func (s *Store) RecordNativeKeyUse(ctx context.Context, id storage.NativeKeyID, uses int64, at time.Time, ip, userAgent string) error {
	if uses <= 0 {
		uses = 1
	}
	res, err := s.exec(ctx, `UPDATE native_keys SET use_count = use_count + ?, last_used_at = ?, last_ip = ?, last_user_agent = ? WHERE id = ?`,
		uses, at, ip, userAgent, string(id))
	if err != nil {
		return fmt.Errorf("sqlite: recording native key use: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("sqlite: recording native key use: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("sqlite: native key %q not found: %w", id, storage.ErrNotFound)
	}
	return nil
}

func (s *Store) AppendNativeKeyUsage(ctx context.Context, usage storage.NativeKeyUsage) error {
	_, err := s.exec(ctx, `INSERT INTO native_key_usage (key_id, at, method, path, status, ip, user_agent, reason)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		string(usage.KeyID), usage.At, usage.Method, usage.Path, usage.Status, usage.IP, usage.UserAgent, usage.Reason)
	if err != nil {
		return fmt.Errorf("sqlite: appending native key usage: %w", err)
	}
	return nil
}

func (s *Store) QueryNativeKeyUsage(ctx context.Context, keyID storage.NativeKeyID, limit int) ([]storage.NativeKeyUsage, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("sqlite: native key usage limit must be positive")
	}
	rows, err := s.ex.QueryContext(ctx, `SELECT key_id, at, method, path, status, ip, user_agent, reason
		FROM native_key_usage WHERE key_id = ? ORDER BY at DESC, id DESC LIMIT ?`, string(keyID), limit)
	if err != nil {
		return nil, fmt.Errorf("sqlite: querying native key usage: %w", err)
	}
	defer rows.Close()
	var out []storage.NativeKeyUsage
	for rows.Next() {
		var u storage.NativeKeyUsage
		var id string
		if err := rows.Scan(&id, &u.At, &u.Method, &u.Path, &u.Status, &u.IP, &u.UserAgent, &u.Reason); err != nil {
			return nil, fmt.Errorf("sqlite: scanning native key usage: %w", err)
		}
		u.KeyID = storage.NativeKeyID(id)
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) PruneNativeKeys(ctx context.Context, usageBefore time.Time, keepPerKey int, revokedBefore time.Time) (usageDeleted, keysDeleted int64, err error) {
	if keepPerKey < 0 {
		keepPerKey = 0
	}
	err = s.withTx(ctx, func(tx dbtx) error {
		// Outer limit: keep the newest keepPerKey rows per key; anything
		// older than usageBefore goes regardless. Both conditions delete, so
		// the surviving set is the intersection of the two rules.
		var res sql.Result
		if keepPerKey > 0 {
			res, err = tx.ExecContext(ctx, `DELETE FROM native_key_usage
				WHERE at < ?
				   OR id NOT IN (
				       SELECT id FROM (
				           SELECT id, ROW_NUMBER() OVER (PARTITION BY key_id ORDER BY at DESC, id DESC) AS rn
				           FROM native_key_usage
				       ) WHERE rn <= ?
				   )`, usageBefore, keepPerKey)
		} else {
			res, err = tx.ExecContext(ctx, `DELETE FROM native_key_usage WHERE at < ?`, usageBefore)
		}
		if err != nil {
			return fmt.Errorf("sqlite: pruning native key usage: %w", err)
		}
		usageDeleted, _ = res.RowsAffected()

		res, err = tx.ExecContext(ctx, `DELETE FROM native_keys WHERE revoked_at IS NOT NULL AND revoked_at < ?`, revokedBefore)
		if err != nil {
			return fmt.Errorf("sqlite: pruning revoked native keys: %w", err)
		}
		keysDeleted, _ = res.RowsAffected()
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return usageDeleted, keysDeleted, nil
}
