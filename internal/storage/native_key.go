package storage

import (
	"context"
	"errors"
	"time"
)

// ErrNativeKeyNameTaken is returned by CreateNativeKey/UpdateNativeKey when
// another active key of the same owner already has the name.
var ErrNativeKeyNameTaken = errors.New("storage: native key name already taken")

// NativeKeyID is a native key's opaque identifier ("k_" + hex).
type NativeKeyID string

// NativeKey is one native API key (docs/17-native-api.md): an owner-bound
// credential with requested scopes, an expiry and a hashed secret. Only the
// hash and a short prefix of the secret are stored.
type NativeKey struct {
	ID            NativeKeyID
	OwnerUserID   UserID
	ParentKeyID   NativeKeyID
	Name          string
	Scopes        []string
	TokenHash     string
	TokenPrefix   string
	CreatedAt     time.Time
	ExpiresAt     time.Time
	LastUsedAt    *time.Time
	LastIP        string
	LastUserAgent string
	UseCount      int64
	RevokedAt     *time.Time
	CreatedBy     UserID
}

// NativeKeyUsage is one entry of a native key's usage trail.
type NativeKeyUsage struct {
	KeyID     NativeKeyID
	At        time.Time
	Method    string
	Path      string
	Status    int
	IP        string
	UserAgent string
	Reason    string
}

// NativeKeyQuery selects a page of native keys, newest first. VisibleTo is
// the non-administrator visibility filter (owner or creator); zero lists
// every key (administrator). BeforeCreatedAt/BeforeID are the keyset cursor:
// the last row of the previous page.
type NativeKeyQuery struct {
	VisibleTo       UserID
	BeforeCreatedAt *time.Time
	BeforeID        NativeKeyID
	Limit           int
}

// NativeKeyPage is one page of native keys.
type NativeKeyPage struct {
	Keys       []NativeKey
	NextCursor NativeKeyID
}

// NativeKeyStore covers the native API key tables. It is separate from
// APIKeyStore: the compatibility keys and their routes stay untouched.
type NativeKeyStore interface {
	CreateNativeKey(ctx context.Context, key NativeKey) (NativeKey, error)
	GetNativeKey(ctx context.Context, id NativeKeyID) (NativeKey, error)
	LookupNativeKeyByHash(ctx context.Context, hash string) (NativeKey, error)
	QueryNativeKeys(ctx context.Context, q NativeKeyQuery) (NativeKeyPage, error)
	// UpdateNativeKey writes the mutable settings (name, scopes, expiry,
	// token hash/prefix, revocation); usage counters are only touched by
	// RecordNativeKeyUse so a concurrent use cannot be lost to a settings
	// change.
	UpdateNativeKey(ctx context.Context, key NativeKey) error
	// RecordNativeKeyUse adds uses to use_count and records the latest use
	// fields in one statement.
	RecordNativeKeyUse(ctx context.Context, id NativeKeyID, uses int64, at time.Time, ip, userAgent string) error
	AppendNativeKeyUsage(ctx context.Context, usage NativeKeyUsage) error
	QueryNativeKeyUsage(ctx context.Context, keyID NativeKeyID, limit int) ([]NativeKeyUsage, error)
	// PruneNativeKeys removes usage rows older than usageBefore or beyond the
	// newest keepPerKey rows per key (whichever leaves fewer), and deletes
	// keys revoked before revokedBefore together with their usage. It returns
	// the number of usage rows and keys deleted.
	PruneNativeKeys(ctx context.Context, usageBefore time.Time, keepPerKey int, revokedBefore time.Time) (usageDeleted, keysDeleted int64, err error)
}
