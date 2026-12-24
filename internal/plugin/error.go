package plugin

import (
	"encoding/json"
	"errors"
)

// Wire protocol version carried by initialize. The host verifies the
// plugin echoes the same version; an incompatible version fails startup
// with CodeIncompatibleProtocol.
const ProtocolVersion = 1

// JSON-RPC and application error codes. The standard JSON-RPC range covers
// protocol faults; CodeIncompatibleProtocol and CodeInitializeFailed are
// server errors used during the initialize handshake; CodeTransport is
// synthesized by the client when the child process dies, its pipe breaks,
// or its output cannot be decoded.
const (
	CodeParseError           = -32700
	CodeInvalidRequest       = -32600
	CodeMethodNotFound       = -32601
	CodeInvalidParams        = -32602
	CodeInternalError        = -32603
	CodeIncompatibleProtocol = -32010
	CodeInitializeFailed     = -32011
	CodeTransport            = -32090
)

// ErrClosed is returned by Client.Call after Client.Close has run.
var ErrClosed = errors.New("plugin: client closed")

// Error is a JSON-RPC error object. The plugin SDK maps an error returned by
// a Handler to CodeInternalError; a handler can return *Error to choose a
// specific application code and Data. Callers inspect it with errors.As.
type Error struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil plugin error>"
	}
	if e.Message != "" {
		return e.Message
	}
	return "plugin error"
}
