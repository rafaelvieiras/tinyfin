package mediasegments

import (
	"encoding/json"
	"strings"
)

// LibraryOptions is the segment-provider subset of a library's saved
// LibraryOptions (docs/22).
type LibraryOptions struct {
	Disabled []string
	Order    []string
}

// ParseLibraryOptions reads DisabledMediaSegmentProviders and
// MediaSegmentProviderOrder from raw LibraryOptions JSON; absent or malformed
// options leave every provider enabled with default order.
func ParseLibraryOptions(raw []byte) LibraryOptions {
	var in struct {
		Disabled []string `json:"DisabledMediaSegmentProviders"`
		Order    []string `json:"MediaSegmentProviderOrder"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &in) != nil {
		return LibraryOptions{}
	}
	return LibraryOptions{Disabled: in.Disabled, Order: in.Order}
}

// ProviderEnabled reports whether name is not listed in the disabled array
// (case-insensitive).
func (o LibraryOptions) ProviderEnabled(name string) bool {
	for _, d := range o.Disabled {
		if strings.EqualFold(strings.TrimSpace(d), name) {
			return false
		}
	}
	return true
}

// ExtractionOrder orders the available providers for extraction: saved order
// first (matching names), then providers absent from the saved order in
// catalog order; disabled providers are omitted.
func (o LibraryOptions) ExtractionOrder(available []string) []string {
	enabled := make(map[string]string, len(available))
	for _, name := range available {
		if o.ProviderEnabled(name) {
			enabled[strings.ToLower(strings.TrimSpace(name))] = name
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, name := range o.Order {
		key := strings.ToLower(strings.TrimSpace(name))
		if actual, ok := enabled[key]; ok && !seen[key] {
			out = append(out, actual)
			seen[key] = true
		}
	}
	for _, name := range available {
		key := strings.ToLower(strings.TrimSpace(name))
		if actual, ok := enabled[key]; ok && !seen[key] {
			out = append(out, actual)
			seen[key] = true
		}
	}
	return out
}
