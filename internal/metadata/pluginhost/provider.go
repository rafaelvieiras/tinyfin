// Package pluginhost adapts a metadata plugin subprocess (docs/18) to the
// metadata.Provider interface. It owns the plugin process through
// internal/plugin.Client and maps wire errors back to metadata.ErrNotFound
// and *metadata.ProviderError.
package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/metadata"
	"github.com/rafaelvieiras/tinyfin/internal/metadata/pluginwire"
	"github.com/rafaelvieiras/tinyfin/internal/plugin"
)

// Options configures one plugin subprocess. Path is required. Config is the
// raw JSON passed once to initialize; secrets belong there, not in Args.
type Options struct {
	Path           string
	Args           []string
	Env            []string
	Config         json.RawMessage
	InitTimeout    time.Duration
	RestartBackoff time.Duration
	Stderr         io.Writer
}

// Provider implements metadata.Provider by calling a plugin subprocess.
type Provider struct {
	client *plugin.Client
}

// Open starts and initializes the plugin. A startup failure is returned as a
// *metadata.ProviderError so the caller can report it; Failed builds a
// provider that surfaces that condition on every Lookup without taking the
// server down.
func Open(ctx context.Context, opts Options) (*Provider, error) {
	c, err := plugin.NewClient(ctx, plugin.ClientConfig{
		Path:           opts.Path,
		Args:           opts.Args,
		Env:            opts.Env,
		Config:         opts.Config,
		InitTimeout:    opts.InitTimeout,
		RestartBackoff: opts.RestartBackoff,
		Stderr:         opts.Stderr,
	})
	if err != nil {
		return nil, mapOpenError(err)
	}
	return &Provider{client: c}, nil
}

// Lookup implements metadata.Provider.
func (p *Provider) Lookup(ctx context.Context, q metadata.Query) (metadata.Result, error) {
	var res metadata.Result
	if err := p.client.Call(ctx, "lookup", q, &res); err != nil {
		return metadata.Result{}, mapLookupError(err)
	}
	return res, nil
}

// Close stops the plugin subprocess. It is idempotent.
func (p *Provider) Close() error {
	if p == nil || p.client == nil {
		return nil
	}
	return p.client.Close()
}

// Status is the live process status from the host client.
type Status = plugin.Status

// Status reports whether the plugin process is running, its handshake info,
// restart count, last error and start time.
func (p *Provider) Status() Status {
	if p == nil || p.client == nil {
		return Status{}
	}
	return p.client.Status()
}

// Restart replaces the plugin process immediately with a new child using the
// same configuration.
func (p *Provider) Restart(ctx context.Context) error {
	if p == nil || p.client == nil {
		return plugin.ErrClosed
	}
	return p.client.Restart(ctx)
}

// Info returns the plugin identity reported at initialize.
func (p *Provider) Info() plugin.Info {
	if p == nil || p.client == nil {
		return plugin.Info{}
	}
	return p.client.Info()
}

type failedProvider struct {
	pe *metadata.ProviderError
}

// Failed returns a provider whose every Lookup reports this startup failure
// as plugin_unavailable, keeping a misconfigured optional plugin from
// silently behaving like a miss.
func Failed(err error) metadata.Provider {
	return &failedProvider{pe: &metadata.ProviderError{
		Code:    "plugin_unavailable",
		Message: err.Error(),
	}}
}

func (f *failedProvider) Lookup(ctx context.Context, q metadata.Query) (metadata.Result, error) {
	return metadata.Result{}, f.pe
}

func (f *failedProvider) Close() error { return nil }

func (f *failedProvider) Status() Status {
	return Status{Running: false, LastError: f.pe.Message}
}

func mapOpenError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &metadata.ProviderError{Code: "plugin_initialize", Message: "plugin initialization timed out"}
	}
	if errors.Is(err, context.Canceled) {
		return &metadata.ProviderError{Code: "plugin_initialize", Message: "plugin initialization canceled"}
	}
	var pe *plugin.Error
	if errors.As(err, &pe) {
		switch pe.Code {
		case plugin.CodeIncompatibleProtocol:
			return &metadata.ProviderError{Code: "plugin_protocol", Message: pe.Message}
		case plugin.CodeInitializeFailed:
			return &metadata.ProviderError{Code: "plugin_initialize", Message: pe.Message}
		case plugin.CodeTransport:
			return &metadata.ProviderError{Code: "plugin_transport", Message: pe.Message}
		}
		return &metadata.ProviderError{Code: "plugin_initialize", Message: pe.Message}
	}
	return &metadata.ProviderError{Code: "plugin_initialize", Message: err.Error()}
}

func mapLookupError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &metadata.ProviderError{Code: "deadline_exceeded", Message: "metadata plugin lookup timed out"}
	}
	if errors.Is(err, context.Canceled) {
		return &metadata.ProviderError{Code: "canceled", Message: "metadata plugin lookup canceled"}
	}
	if errors.Is(err, plugin.ErrClosed) {
		return &metadata.ProviderError{Code: "plugin_unavailable", Message: "metadata plugin is closed"}
	}
	var pe *plugin.Error
	if errors.As(err, &pe) {
		switch pe.Code {
		case pluginwire.CodeNotFound:
			return metadata.ErrNotFound
		case pluginwire.CodeProviderError:
			var data pluginwire.ProviderErrorData
			if err := json.Unmarshal(pe.Data, &data); err != nil || data.Code == "" {
				return &metadata.ProviderError{Code: "plugin_protocol", Message: "malformed provider error from plugin"}
			}
			return &metadata.ProviderError{Code: data.Code, Message: data.Message}
		case plugin.CodeTransport:
			return &metadata.ProviderError{Code: "plugin_transport", Message: pe.Message}
		case plugin.CodeIncompatibleProtocol:
			return &metadata.ProviderError{Code: "plugin_protocol", Message: pe.Message}
		case plugin.CodeInternalError:
			return &metadata.ProviderError{Code: "plugin_error", Message: pe.Message}
		default:
			return &metadata.ProviderError{Code: "plugin_error", Message: pe.Message}
		}
	}
	return &metadata.ProviderError{Code: "plugin_error", Message: fmt.Sprintf("metadata plugin call failed: %v", err)}
}
