// Package mediasegments implements media-segment extraction from stored
// chapters (docs/22-media-segments.md). It is storage-facing only through the
// generator; the pattern and provider types are pure.
package mediasegments

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

const (
	// PluginID is the bundled plugin's registry/config id.
	PluginID = "chapter-segments"
	// ProviderName is the provider name shown and saved in LibraryOptions.
	ProviderName = "Chapter Segments Provider"
)

// Patterns is the server-wide chapter-title expression set. An empty string
// disables that pattern.
type Patterns struct {
	Intro      string
	Commercial string
	Preview    string
	Recap      string
	Outro      string
}

// DefaultPatterns returns the shipped expressions (docs/22).
func DefaultPatterns() Patterns {
	return Patterns{
		Intro:      `intro|opening|^OP$`,
		Commercial: `break|ad|advertisement|intermission|advert|commercial`,
		Preview:    `preview|next time on|next on|sneak peek`,
		Recap:      `recap|last time on|last on|previously on`,
		Outro:      `outro|closing|credits|ending|^ED$`,
	}
}

// PatternFieldError is a validation failure naming the configuration field.
type PatternFieldError struct {
	Field   string
	Message string
}

func (e *PatternFieldError) Error() string { return e.Field + ": " + e.Message }

type patternField struct {
	name  string
	value *string
	typ   storage.SegmentType
}

func patternFields(p *Patterns) []patternField {
	return []patternField{
		{"intro", &p.Intro, storage.SegmentTypeIntro},
		{"commercial", &p.Commercial, storage.SegmentTypeCommercial},
		{"preview", &p.Preview, storage.SegmentTypePreview},
		{"recap", &p.Recap, storage.SegmentTypeRecap},
		{"outro", &p.Outro, storage.SegmentTypeOutro},
	}
}

// Validate compiles every non-empty expression and returns the first invalid
// field (in matching order).
func (p Patterns) Validate() error {
	for _, f := range patternFields(&p) {
		if *f.value == "" {
			continue
		}
		if _, err := regexp.Compile("(?is)" + *f.value); err != nil {
			return &PatternFieldError{Field: f.name, Message: "invalid regular expression: " + err.Error()}
		}
	}
	return nil
}

// ParsePatterns decodes a stored/requested pattern object over the defaults.
// Absent fields keep the defaults; null or "" clears a pattern.
func ParsePatterns(raw []byte) (Patterns, error) {
	return ApplyPatterns(DefaultPatterns(), raw)
}

// ApplyPatterns applies the fields present in raw over base. Absent fields
// keep base's values; null or "" clears a field.
func ApplyPatterns(base Patterns, raw []byte) (Patterns, error) {
	out := base
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return out, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return Patterns{}, &PatternFieldError{Field: "$", Message: "must be a JSON object"}
	}
	apply := func(key string, dst *string) error {
		v, ok := fields[key]
		if !ok {
			return nil
		}
		if string(bytes.TrimSpace(v)) == "null" {
			*dst = ""
			return nil
		}
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			return &PatternFieldError{Field: key, Message: "must be a string or null"}
		}
		*dst = s
		return nil
	}
	for _, f := range patternFields(&out) {
		if err := apply(f.name, f.value); err != nil {
			return Patterns{}, err
		}
	}
	if err := out.Validate(); err != nil {
		return Patterns{}, err
	}
	return out, nil
}

// EncodePatterns returns the canonical stored JSON object with all five
// fields present.
func EncodePatterns(p Patterns) []byte {
	b, _ := json.Marshal(struct {
		Intro      string `json:"intro"`
		Commercial string `json:"commercial"`
		Preview    string `json:"preview"`
		Recap      string `json:"recap"`
		Outro      string `json:"outro"`
	}{p.Intro, p.Commercial, p.Preview, p.Recap, p.Outro})
	return b
}

type compiledPattern struct {
	typ storage.SegmentType
	re  *regexp.Regexp
}

func compilePatterns(p Patterns) ([]compiledPattern, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	var out []compiledPattern
	for _, f := range patternFields(&p) {
		if *f.value == "" {
			continue
		}
		re, err := regexp.Compile("(?is)" + *f.value)
		if err != nil {
			return nil, fmt.Errorf("compiling %s pattern: %w", f.name, err)
		}
		out = append(out, compiledPattern{typ: f.typ, re: re})
	}
	return out, nil
}
