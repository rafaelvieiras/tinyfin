// Package native implements Tinyfin's own API surface under /v1
// (docs/17-native-api.md, decision D17). It has its own mux, middleware,
// errors and tests and never imports internal/api; the compatibility layer
// talks to it through the consumer-side interfaces declared there.
package native

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// Problem codes. Every failure body carries one of these; a test fails on a
// code outside the set.
const (
	CodeValidation             = "validation"
	CodeAuthenticationRequired = "authentication_required"
	CodeCredentialNotAccepted  = "credential_not_accepted"
	CodeLegacyKeyNotAccepted   = "legacy_key_not_accepted"
	CodeKeyExpired             = "key_expired"
	CodeKeyRevoked             = "key_revoked"
	CodeOwnerDisabled          = "owner_disabled"
	CodeScopeNotGrantable      = "scope_not_grantable"
	CodeNotFound               = "not_found"
	CodeConflict               = "conflict"
	CodeMethodNotAllowed       = "method_not_allowed"
	CodeInternalError          = "internal_error"
)

// problemCodes is the closed set documented in docs/17-native-api.md.
var problemCodes = map[string]bool{
	CodeValidation:             true,
	CodeAuthenticationRequired: true,
	CodeCredentialNotAccepted:  true,
	CodeLegacyKeyNotAccepted:   true,
	CodeKeyExpired:             true,
	CodeKeyRevoked:             true,
	CodeOwnerDisabled:          true,
	CodeScopeNotGrantable:      true,
	CodeNotFound:               true,
	CodeConflict:               true,
	CodeMethodNotAllowed:       true,
	CodeInternalError:          true,
}

// FieldError is one entry of the errors[] member of a validation problem.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// problem is an RFC 9457 problem document (application/problem+json).
type problem struct {
	Type   string       `json:"type"`
	Title  string       `json:"title"`
	Status int          `json:"status"`
	Detail string       `json:"detail,omitempty"`
	Code   string       `json:"code"`
	Errors []FieldError `json:"errors,omitempty"`
}

func newProblem(status int, code, detail string, errs ...FieldError) *problem {
	return &problem{
		Type:   "about:blank",
		Title:  http.StatusText(status),
		Status: status,
		Detail: detail,
		Code:   code,
		Errors: errs,
	}
}

func writeProblem(w http.ResponseWriter, p *problem) {
	if !problemCodes[p.Code] {
		// A bug in the server, not a client answer.
		p = newProblem(http.StatusInternalServerError, CodeInternalError, "unclassified problem code")
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

func writeValidation(w http.ResponseWriter, status int, errs ...FieldError) {
	writeProblem(w, newProblem(status, CodeValidation, "request validation failed", errs...))
}

func writeInternal(w http.ResponseWriter, err error) {
	writeProblem(w, newProblem(http.StatusInternalServerError, CodeInternalError, "internal storage error"))
}

// problemError is an error carrying a ready problem document, used inside
// helpers that cannot write the response themselves.
type problemError struct{ p *problem }

func (e *problemError) Error() string {
	return fmt.Sprintf("%s: %s", e.p.Code, e.p.Detail)
}
