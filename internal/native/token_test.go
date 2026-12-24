package native

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestTokenFormat(t *testing.T) {
	tok, err := newToken()
	if err != nil {
		t.Fatalf("newToken: %v", err)
	}
	if len(tok) != 47 || !strings.HasPrefix(tok, "tfk_") {
		t.Fatalf("token = %q (len %d), want tfk_ + 43 base64url chars", tok, len(tok))
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(tok, "tfk_"))
	if err != nil || len(raw) != 32 {
		t.Fatalf("decoded token bytes = %d, err %v", len(raw), err)
	}
	if got := tokenPrefix(tok); len(got) != 12 || !strings.HasPrefix(tok, got) {
		t.Fatalf("tokenPrefix = %q", got)
	}
	hash := hashToken(tok)
	if len(hash) != 64 || hash != hashToken(tok) || hash == tok {
		t.Fatalf("unexpected hash %q", hash)
	}
	tok2, _ := newToken()
	if tok2 == tok {
		t.Fatal("newToken returned the same token twice")
	}
	id, err := newKeyID()
	if err != nil {
		t.Fatalf("newKeyID: %v", err)
	}
	if len(id) != 26 || !strings.HasPrefix(id, "k_") {
		t.Fatalf("key id = %q, want k_ + 24 hex", id)
	}
}

func TestProblemCodeSet(t *testing.T) {
	all := []string{CodeValidation, CodeAuthenticationRequired, CodeCredentialNotAccepted,
		CodeLegacyKeyNotAccepted, CodeKeyExpired, CodeKeyRevoked, CodeOwnerDisabled,
		CodeScopeNotGrantable, CodeNotFound, CodeConflict, CodeMethodNotAllowed, CodeInternalError}
	if len(problemCodes) != len(all) {
		t.Fatalf("problemCodes has %d entries, want %d", len(problemCodes), len(all))
	}
	for _, code := range all {
		if !problemCodes[code] {
			t.Errorf("code %q missing from closed set", code)
		}
	}
	if problemCodes["something_else"] {
		t.Fatal("unknown code accepted")
	}
}
