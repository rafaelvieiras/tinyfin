package native

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
)

const (
	tokenPrefixText = "tfk_"
	// tokenPrefixLength is what listings show: the first 12 characters of
	// the token (4 prefix characters + 8 random characters).
	tokenPrefixLength = 12
)

// newToken mints a native key secret: "tfk_" + 32 random bytes base64url
// without padding (47 characters, docs/17-native-api.md).
func newToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return tokenPrefixText + base64.RawURLEncoding.EncodeToString(raw), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func tokenPrefix(token string) string {
	if len(token) > tokenPrefixLength {
		return token[:tokenPrefixLength]
	}
	return token
}

// newKeyID mints "k_" + 24 lowercase hex characters.
func newKeyID() (string, error) {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return "k_" + hex.EncodeToString(raw), nil
}

func isNativeToken(token string) bool {
	return strings.HasPrefix(token, tokenPrefixText)
}

// ErrNotNativeToken is returned by the compatibility-surface token resolver
// when a token is not a native key (the compatibility layer treats it as
// "not mine" and keeps its 401 behavior).
var ErrNotNativeToken = errors.New("native: not a native token")
