// Package pluginwire holds the metadata-specific JSON-RPC application codes
// and payloads exchanged by internal/metadata/pluginhost and metadata plugin
// binaries (docs/18-metadata-plugins.md). The generic stdio transport lives
// in internal/plugin.
package pluginwire

// JSON-RPC application error codes used by metadata plugins.
const (
	// CodeNotFound reports a normal provider miss; the host maps it to
	// metadata.ErrNotFound.
	CodeNotFound = -32001
	// CodeProviderError carries a metadata.ProviderError in Data.
	CodeProviderError = -32002
)

// ProviderErrorData is the Data object of CodeProviderError.
type ProviderErrorData struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
