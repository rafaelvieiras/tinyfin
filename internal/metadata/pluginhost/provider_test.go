package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/metadata"
	"github.com/rafaelvieiras/tinyfin/internal/metadata/pluginwire"
	"github.com/rafaelvieiras/tinyfin/internal/plugin"
)

func TestHelperProcess(t *testing.T) {
	if os.Getenv("TINYFIN_PLUGINHOST_HELPER") != "1" {
		return
	}
	os.Exit(runHelper())
}

func runHelper() int {
	var suffix string
	handler := plugin.HandlerFunc(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		if method != "lookup" {
			return nil, &plugin.Error{Code: plugin.CodeMethodNotFound, Message: "method not found"}
		}
		var q metadata.Query
		if err := json.Unmarshal(params, &q); err != nil {
			return nil, err
		}
		switch q.Title {
		case "crash":
			os.Exit(3)
		case "notfound":
			return nil, &plugin.Error{Code: pluginwire.CodeNotFound, Message: "not found"}
		case "rate":
			data, _ := json.Marshal(pluginwire.ProviderErrorData{Code: "rate_limited", Message: "slow down"})
			return nil, &plugin.Error{Code: pluginwire.CodeProviderError, Message: "rate_limited: slow down", Data: data}
		case "plain":
			return nil, errors.New("plain failure")
		case "slow":
			select {
			case <-time.After(5 * time.Second):
				return metadata.Result{Title: "too late"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return metadata.Result{
			Title:           fmt.Sprintf("Plugin: %s%s", q.Title, suffix),
			Overview:        "Series=" + q.SeriesTitle,
			Genres:          []string{"Action"},
			ExternalIDs:     map[string]string{"Tmdb": "603"},
			Images:          []metadata.Image{{Kind: "Primary", URL: "https://example.test/poster.jpg"}},
			People:          []metadata.Person{{Name: "Lead", Role: "Hero", Type: "Actor", TMDBID: 1}},
			CommunityRating: 7.5,
		}, nil
	})
	err := plugin.Serve(context.Background(), plugin.ServeConfig{
		Name:    "metadata-helper",
		Version: "test",
		Configure: func(ctx context.Context, config json.RawMessage) error {
			var cfg struct {
				Suffix        string `json:"suffix"`
				FailConfigure string `json:"fail_configure"`
			}
			if len(config) > 0 {
				if err := json.Unmarshal(config, &cfg); err != nil {
					return err
				}
			}
			if cfg.FailConfigure != "" {
				return errors.New(cfg.FailConfigure)
			}
			suffix = cfg.Suffix
			return nil
		},
		Handler: handler,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func openHelper(t *testing.T, config string) *Provider {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	p, err := Open(ctx, Options{
		Path:           exe,
		Args:           []string{"-test.run=^TestHelperProcess$"},
		Env:            append(os.Environ(), "TINYFIN_PLUGINHOST_HELPER=1"),
		Config:         json.RawMessage(config),
		RestartBackoff: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func TestProviderLookupRoundTrip(t *testing.T) {
	p := openHelper(t, `{"suffix":"!"}`)
	res, err := p.Lookup(context.Background(), metadata.Query{
		Kind: metadata.KindMovie, Title: "The Matrix", Year: 1999,
	})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if res.Title != "Plugin: The Matrix!" {
		t.Fatalf("Title = %q", res.Title)
	}
	if res.ExternalIDs["Tmdb"] != "603" || len(res.Images) != 1 || len(res.People) != 1 {
		t.Fatalf("Result = %+v", res)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestProviderMapsNotFoundAndProviderErrors(t *testing.T) {
	p := openHelper(t, `{}`)
	_, err := p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "notfound"})
	if !errors.Is(err, metadata.ErrNotFound) {
		t.Fatalf("notfound err = %v, want ErrNotFound", err)
	}
	_, err = p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "rate"})
	var pe *metadata.ProviderError
	if !errors.As(err, &pe) || pe.Code != "rate_limited" || pe.Message != "slow down" {
		t.Fatalf("provider error = %v (%+v)", err, pe)
	}
	_, err = p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "plain"})
	if !errors.As(err, &pe) || pe.Code != "plugin_error" {
		t.Fatalf("plain error = %v (%+v), want plugin_error", err, pe)
	}
}

func TestProviderContextDeadlineAndCancel(t *testing.T) {
	p := openHelper(t, `{}`)
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := p.Lookup(ctx, metadata.Query{Kind: metadata.KindMovie, Title: "slow"})
	var pe *metadata.ProviderError
	if !errors.As(err, &pe) || pe.Code != "deadline_exceeded" {
		t.Fatalf("deadline err = %v (%+v)", err, pe)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("deadline took %v", time.Since(start))
	}
	canceled, cancelCanceled := context.WithCancel(context.Background())
	cancelCanceled()
	_, err = p.Lookup(canceled, metadata.Query{Kind: metadata.KindMovie, Title: "ok"})
	if !errors.As(err, &pe) || pe.Code != "canceled" {
		t.Fatalf("canceled err = %v (%+v)", err, pe)
	}
}

func TestProviderCrashIsolatedAndRestart(t *testing.T) {
	p := openHelper(t, `{}`)
	_, err := p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "crash"})
	var pe *metadata.ProviderError
	if !errors.As(err, &pe) || pe.Code != "plugin_transport" {
		t.Fatalf("crash err = %v (%+v), want plugin_transport", err, pe)
	}
	time.Sleep(30 * time.Millisecond)
	res, err := p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "after-crash"})
	if err != nil || res.Title != "Plugin: after-crash" {
		t.Fatalf("after crash = %+v, %v", res, err)
	}
}

func TestProviderStartupFailureAndFailedProvider(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	_, err = Open(context.Background(), Options{
		Path:   exe,
		Args:   []string{"-test.run=^TestHelperProcess$"},
		Env:    append(os.Environ(), "TINYFIN_PLUGINHOST_HELPER=1"),
		Config: json.RawMessage(`{"fail_configure":"missing key"}`),
	})
	var pe *metadata.ProviderError
	if !errors.As(err, &pe) || pe.Code != "plugin_initialize" || !strings.Contains(pe.Message, "missing key") {
		t.Fatalf("Open config error = %v (%+v), want plugin_initialize", err, pe)
	}
	failed := Failed(err)
	_, err = failed.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "x"})
	if !errors.As(err, &pe) || pe.Code != "plugin_unavailable" {
		t.Fatalf("Failed lookup = %v (%+v), want plugin_unavailable", err, pe)
	}
	if closer, ok := failed.(interface{ Close() error }); ok {
		if err := closer.Close(); err != nil {
			t.Fatalf("Failed.Close: %v", err)
		}
	}
}

func TestProviderStatusAndRestart(t *testing.T) {
	p := openHelper(t, `{}`)
	status := p.Status()
	if !status.Running || status.Info.Name != "metadata-helper" || status.Restarts != 0 || status.LastError != "" {
		t.Fatalf("initial status = %+v", status)
	}
	_, err := p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "crash"})
	var pe *metadata.ProviderError
	if !errors.As(err, &pe) || pe.Code != "plugin_transport" {
		t.Fatalf("crash error = %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		status = p.Status()
		if !status.Running && status.LastError != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("status after crash = %+v", status)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := p.Restart(context.Background()); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	status = p.Status()
	if !status.Running || status.Restarts != 1 || status.LastError != "" {
		t.Fatalf("status after restart = %+v", status)
	}
	res, err := p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "after-restart"})
	if err != nil || res.Title != "Plugin: after-restart" {
		t.Fatalf("lookup after restart = %+v, %v", res, err)
	}
}

func TestFailedProviderStatus(t *testing.T) {
	failed := Failed(errors.New("startup broke"))
	st, ok := failed.(interface{ Status() plugin.Status })
	if !ok {
		t.Fatal("Failed provider does not expose Status")
	}
	status := st.Status()
	if status.Running || !strings.Contains(status.LastError, "startup broke") {
		t.Fatalf("failed status = %+v", status)
	}
}
