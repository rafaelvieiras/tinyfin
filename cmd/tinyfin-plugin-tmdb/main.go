// Command tinyfin-plugin-tmdb is Tinyfin's first metadata plugin: it wraps
// the existing direct TMDB provider (internal/metadata.TMDBProvider) behind
// the stdio JSON-RPC protocol in docs/18-metadata-plugins.md. The host
// passes {"api_key":"...","base_url":"..."} once at initialize; base_url is
// optional and defaults to TMDB's public v3 API.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/rafaelvieiras/tinyfin/internal/metadata"
	"github.com/rafaelvieiras/tinyfin/internal/metadata/pluginwire"
	"github.com/rafaelvieiras/tinyfin/internal/plugin"
)

const pluginVersion = "1"

type config struct {
	APIKey  string `json:"api_key"`
	BaseURL string `json:"base_url"`
}

func run() error {
	var provider metadata.Provider
	cfg := plugin.ServeConfig{
		Name:    "tmdb",
		Version: pluginVersion,
		Configure: func(ctx context.Context, raw json.RawMessage) error {
			var c config
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &c); err != nil {
					return fmt.Errorf("decoding plugin config: %w", err)
				}
			}
			if c.APIKey == "" {
				return errors.New("api_key is required")
			}
			provider = metadata.NewTMDBProviderWithBaseURL(c.APIKey, c.BaseURL)
			return nil
		},
		Handler: plugin.HandlerFunc(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			if method != "lookup" {
				return nil, &plugin.Error{Code: plugin.CodeMethodNotFound, Message: "method not found: " + method}
			}
			var q metadata.Query
			if err := json.Unmarshal(params, &q); err != nil {
				return nil, &plugin.Error{Code: plugin.CodeInvalidParams, Message: err.Error()}
			}
			res, err := provider.Lookup(ctx, q)
			if err == nil {
				return res, nil
			}
			if errors.Is(err, metadata.ErrNotFound) {
				return nil, &plugin.Error{Code: pluginwire.CodeNotFound, Message: err.Error()}
			}
			var pe *metadata.ProviderError
			if errors.As(err, &pe) {
				data, marshalErr := json.Marshal(pluginwire.ProviderErrorData{Code: pe.Code, Message: pe.Message})
				if marshalErr != nil {
					return nil, pe
				}
				return nil, &plugin.Error{Code: pluginwire.CodeProviderError, Message: pe.Error(), Data: data}
			}
			return nil, err
		}),
	}
	return plugin.Serve(context.Background(), cfg)
}

func main() {
	if err := run(); err != nil {
		log.Printf("tinyfin-plugin-tmdb: %v", err)
		os.Exit(1)
	}
}
