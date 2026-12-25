package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/rafaelvieiras/tinyfin/internal/metadata"
)

// metadataProviderSource supplies the live provider catalog in default
// priority order. metadataProviderManager implements it in production; tests
// use a small fake.
type metadataProviderSource interface {
	NamedProviders() []namedMetadataProvider
}

// libraryTypeProviderOptions is the subset of LibraryOptions.TypeOptions
// that selects and orders metadata/image providers for one item kind.
// Pointers distinguish an absent list (default: every available provider
// enabled) from an explicit empty list (nothing enabled).
type libraryTypeProviderOptions struct {
	Type                 string    `json:"Type"`
	MetadataFetchers     *[]string `json:"MetadataFetchers"`
	MetadataFetcherOrder *[]string `json:"MetadataFetcherOrder"`
	ImageFetchers        *[]string `json:"ImageFetchers"`
	ImageFetcherOrder    *[]string `json:"ImageFetcherOrder"`
}

type libraryProviderOptions struct {
	TypeOptions []libraryTypeProviderOptions `json:"TypeOptions"`
}

// libraryMetadataProvider applies a library's saved LibraryOptions provider
// selection and priority order to each lookup. With no matching TypeOptions
// entry it behaves like the default provider chain (all available providers
// in default order).
type libraryMetadataProvider struct {
	source  metadataProviderSource
	options libraryProviderOptions
}

func newLibraryMetadataProvider(source metadataProviderSource, raw []byte) *libraryMetadataProvider {
	p := &libraryMetadataProvider{source: source}
	if len(raw) == 0 {
		return p
	}
	_ = json.Unmarshal(raw, &p.options)
	return p
}

func (p *libraryMetadataProvider) typeOptions(kind metadata.Kind) *libraryTypeProviderOptions {
	for i := range p.options.TypeOptions {
		if strings.EqualFold(p.options.TypeOptions[i].Type, string(kind)) {
			return &p.options.TypeOptions[i]
		}
	}
	return nil
}

// planNames turns the saved enabled/order fields into an ordered list of
// available provider names. An absent enabled list means all available
// providers are enabled; an explicit empty list means none. Entries in the
// saved order win; enabled providers missing from the order are appended in
// the default catalog order.
func planNames(enabledField, orderField *[]string, available []string) []string {
	availableSet := make(map[string]bool, len(available))
	for _, name := range available {
		availableSet[name] = true
	}
	enabled := map[string]bool{}
	if enabledField == nil {
		for _, name := range available {
			enabled[name] = true
		}
	} else {
		for _, name := range *enabledField {
			enabled[name] = true
		}
	}
	var order []string
	switch {
	case orderField != nil:
		order = *orderField
	case enabledField != nil:
		order = *enabledField
	default:
		order = available
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(available))
	for _, name := range order {
		if seen[name] || !enabled[name] || !availableSet[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	for _, name := range available {
		if seen[name] || !enabled[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// Lookup runs the metadata and image provider plans for q.Kind in the
// library's configured order. Metadata fields merge in order (the first
// provider that has a value wins; lower-priority providers fill missing
// fields), and images fill missing kinds in the image-fetcher order. A
// provider error propagates instead of being treated as a miss.
func (p *libraryMetadataProvider) Lookup(ctx context.Context, q metadata.Query) (metadata.Result, error) {
	if p == nil || p.source == nil {
		return metadata.Result{}, metadata.ErrNotFound
	}
	named := p.source.NamedProviders()
	if len(named) == 0 {
		return metadata.Result{}, metadata.ErrNotFound
	}
	byName := make(map[string]metadata.Provider, len(named))
	available := make([]string, 0, len(named))
	for _, entry := range named {
		if entry.Provider == nil || entry.Name == "" {
			continue
		}
		if _, ok := byName[entry.Name]; ok {
			continue
		}
		byName[entry.Name] = entry.Provider
		available = append(available, entry.Name)
	}

	var metaNames, imageNames []string
	if opt := p.typeOptions(q.Kind); opt != nil {
		metaNames = planNames(opt.MetadataFetchers, opt.MetadataFetcherOrder, available)
		imageNames = planNames(opt.ImageFetchers, opt.ImageFetcherOrder, available)
	} else {
		metaNames = planNames(nil, nil, available)
		imageNames = planNames(nil, nil, available)
	}

	type outcome struct {
		result metadata.Result
		err    error
	}
	cache := map[string]outcome{}
	lookup := func(name string) (metadata.Result, error) {
		if o, ok := cache[name]; ok {
			return o.result, o.err
		}
		res, err := byName[name].Lookup(ctx, q)
		cache[name] = outcome{result: res, err: err}
		return res, err
	}

	var out metadata.Result
	matched := false
	for _, name := range metaNames {
		res, err := lookup(name)
		if err != nil {
			if errors.Is(err, metadata.ErrNotFound) {
				continue
			}
			return metadata.Result{}, err
		}
		matched = true
		mergeMetadataResult(&out, res)
	}
	for _, name := range imageNames {
		res, err := lookup(name)
		if err != nil {
			if errors.Is(err, metadata.ErrNotFound) {
				continue
			}
			return metadata.Result{}, err
		}
		matched = true
		mergeResultImages(&out, res.Images)
	}
	if !matched {
		return metadata.Result{}, metadata.ErrNotFound
	}
	return out, nil
}

func mergeMetadataResult(dst *metadata.Result, src metadata.Result) {
	if dst.Title == "" {
		dst.Title = src.Title
	}
	if dst.OriginalTitle == "" {
		dst.OriginalTitle = src.OriginalTitle
	}
	if dst.Overview == "" {
		dst.Overview = src.Overview
	}
	if len(dst.Genres) == 0 && len(src.Genres) > 0 {
		dst.Genres = append([]string(nil), src.Genres...)
	}
	if len(dst.Tags) == 0 && len(src.Tags) > 0 {
		dst.Tags = append([]string(nil), src.Tags...)
	}
	if len(dst.Studios) == 0 && len(src.Studios) > 0 {
		dst.Studios = append([]string(nil), src.Studios...)
	}
	if dst.ProductionYear == 0 {
		dst.ProductionYear = src.ProductionYear
	}
	if dst.PremiereDateUnix == 0 {
		dst.PremiereDateUnix = src.PremiereDateUnix
	}
	if dst.EndDate == 0 {
		dst.EndDate = src.EndDate
	}
	if dst.OfficialRating == "" {
		dst.OfficialRating = src.OfficialRating
	}
	if dst.CommunityRating == 0 {
		dst.CommunityRating = src.CommunityRating
	}
	if len(src.ExternalIDs) > 0 {
		if dst.ExternalIDs == nil {
			dst.ExternalIDs = make(map[string]string, len(src.ExternalIDs))
		}
		for k, v := range src.ExternalIDs {
			if _, ok := dst.ExternalIDs[k]; !ok && v != "" {
				dst.ExternalIDs[k] = v
			}
		}
	}
	if len(dst.People) == 0 && len(src.People) > 0 {
		dst.People = append([]metadata.Person(nil), src.People...)
	}
}

func mergeResultImages(dst *metadata.Result, images []metadata.Image) {
	seen := make(map[string]bool, len(dst.Images))
	for _, img := range dst.Images {
		seen[img.Kind] = true
	}
	for _, img := range images {
		if img.Kind == "" || img.URL == "" || seen[img.Kind] {
			continue
		}
		seen[img.Kind] = true
		dst.Images = append(dst.Images, img)
	}
}
