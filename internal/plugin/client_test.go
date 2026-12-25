package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestHelperProcess is the plugin process used by the client tests. It runs
// only when the parent sets the helper environment variable.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("TINYFIN_PLUGIN_HELPER") != "1" {
		return
	}
	os.Exit(runHelperPlugin())
}

type helperConfig struct {
	Note          string `json:"note"`
	FailConfigure string `json:"fail_configure"`
}

func runHelperPlugin() int {
	var (
		stateMu    sync.Mutex
		configured helperConfig
		inFlight   int
		maxFlight  int
	)
	handler := HandlerFunc(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		switch method {
		case "pid":
			return map[string]any{"pid": os.Getpid()}, nil
		case "echo":
			var p struct {
				Value   string `json:"value"`
				DelayMS int    `json:"delay_ms"`
				Crash   bool   `json:"crash"`
				Panic   bool   `json:"panic"`
				Fail    string `json:"fail"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, err
			}
			if p.Crash {
				os.Exit(2)
			}
			if p.Panic {
				panic("helper plugin panic")
			}
			if p.Fail == "app" {
				return nil, &Error{Code: -32001, Message: "no match", Data: json.RawMessage(`{"detail":"x"}`)}
			}
			if p.Fail == "plain" {
				return nil, errors.New("boom")
			}
			if p.DelayMS > 0 {
				select {
				case <-time.After(time.Duration(p.DelayMS) * time.Millisecond):
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			stateMu.Lock()
			note := configured.Note
			stateMu.Unlock()
			return map[string]any{"value": p.Value, "note": note}, nil
		case "concurrent":
			var p struct {
				DelayMS int `json:"delay_ms"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, err
			}
			stateMu.Lock()
			inFlight++
			if inFlight > maxFlight {
				maxFlight = inFlight
			}
			stateMu.Unlock()
			time.Sleep(time.Duration(p.DelayMS) * time.Millisecond)
			stateMu.Lock()
			seen := maxFlight
			inFlight--
			stateMu.Unlock()
			return map[string]any{"max_in_flight": seen}, nil
		default:
			return nil, &Error{Code: CodeMethodNotFound, Message: "method not found"}
		}
	})

	err := Serve(context.Background(), ServeConfig{
		Name:    "helper",
		Version: "test",
		Configure: func(ctx context.Context, config json.RawMessage) error {
			var cfg helperConfig
			if len(config) > 0 {
				if err := json.Unmarshal(config, &cfg); err != nil {
					return err
				}
			}
			if cfg.FailConfigure != "" {
				return errors.New(cfg.FailConfigure)
			}
			stateMu.Lock()
			configured = cfg
			stateMu.Unlock()
			fmt.Fprintln(os.Stderr, "helper configured")
			return nil
		},
		Handler: handler,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "serve:", err)
		return 1
	}
	return 0
}

// safeBuffer is a concurrency-safe log sink for the stderr forwarder.
type safeBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	return len(p), nil
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

func helperClientConfig(t *testing.T, cfg json.RawMessage, out *safeBuffer) ClientConfig {
	t.Helper()
	env := append(os.Environ(), "TINYFIN_PLUGIN_HELPER=1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return ClientConfig{
		Path:           exe,
		Args:           []string{"-test.run=^TestHelperProcess$"},
		Env:            env,
		Config:         cfg,
		InitTimeout:    10 * time.Second,
		RestartBackoff: 5 * time.Millisecond,
		Stderr:         out,
	}
}

func startHelper(t *testing.T, cfg json.RawMessage) (*Client, *safeBuffer) {
	t.Helper()
	var stderr safeBuffer
	c, err := NewClient(context.Background(), helperClientConfig(t, cfg, &stderr))
	if err != nil {
		t.Fatalf("NewClient: %v (stderr %q)", err, stderr.String())
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, &stderr
}

func TestClientInitializeLookupAndClose(t *testing.T) {
	c, stderr := startHelper(t, json.RawMessage(`{"note":"configured-note"}`))
	if info := c.Info(); info.Name != "helper" || info.Version != "test" || info.Protocol != ProtocolVersion {
		t.Fatalf("Info = %+v", info)
	}
	var got struct {
		Value string `json:"value"`
		Note  string `json:"note"`
	}
	if err := c.Call(context.Background(), "echo", map[string]any{"value": "hello"}, &got); err != nil {
		t.Fatalf("Call: %v", err)
	}
	if got.Value != "hello" || got.Note != "configured-note" {
		t.Fatalf("got %+v", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(stderr.String(), "helper configured") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if c.Close() != nil {
		t.Fatal("Close failed")
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := c.Call(context.Background(), "echo", map[string]any{"value": "after"}, &got); !errors.Is(err, ErrClosed) {
		t.Fatalf("Call after Close = %v, want ErrClosed", err)
	}
}

func TestClientWritesStderrAndReportsRPCErrors(t *testing.T) {
	var stderr safeBuffer
	c, err := NewClient(context.Background(), helperClientConfig(t, json.RawMessage(`{}`), &stderr))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer c.Close()

	var got map[string]any
	err = c.Call(context.Background(), "echo", map[string]any{"fail": "app"}, &got)
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != -32001 || pe.Message != "no match" || string(pe.Data) != `{"detail":"x"}` {
		t.Fatalf("app error = %v (%+v)", err, pe)
	}
	err = c.Call(context.Background(), "echo", map[string]any{"fail": "plain"}, &got)
	if !errors.As(err, &pe) || pe.Code != CodeInternalError {
		t.Fatalf("plain error = %v (%+v), want internal error", err, pe)
	}
	if !strings.Contains(stderr.String(), "helper configured") {
		t.Fatalf("stderr = %q, want plugin log line", stderr.String())
	}
}

func TestClientCancellationReturnsPromptlyAndKeepsPluginAlive(t *testing.T) {
	c, _ := startHelper(t, json.RawMessage(`{}`))
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	var got map[string]any
	err := c.Call(ctx, "echo", map[string]any{"value": "slow", "delay_ms": 5000}, &got)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Call = %v, want DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Call took %v after deadline", elapsed)
	}
	var ok struct {
		Value string `json:"value"`
	}
	if err := c.Call(context.Background(), "echo", map[string]any{"value": "after-cancel"}, &ok); err != nil {
		t.Fatalf("Call after cancel: %v", err)
	}
	if ok.Value != "after-cancel" {
		t.Fatalf("got %+v", ok)
	}
}

func TestClientMultiplexesConcurrentCalls(t *testing.T) {
	c, _ := startHelper(t, json.RawMessage(`{}`))
	const n = 8
	var wg sync.WaitGroup
	results := make([]int, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var got struct {
				MaxInFlight int `json:"max_in_flight"`
			}
			errs[i] = c.Call(context.Background(), "concurrent", map[string]any{"delay_ms": 120}, &got)
			results[i] = got.MaxInFlight
		}(i)
	}
	wg.Wait()
	for i := range results {
		if errs[i] != nil {
			t.Fatalf("call %d: %v", i, errs[i])
		}
	}
	maxSeen := 0
	for _, v := range results {
		if v > maxSeen {
			maxSeen = v
		}
	}
	if maxSeen < 2 {
		t.Fatalf("max simultaneous lookups = %d, want >= 2 (calls were serialized)", maxSeen)
	}
}

func TestClientCrashIsolatedAndRestarts(t *testing.T) {
	c, _ := startHelper(t, json.RawMessage(`{}`))
	var first struct {
		PID int `json:"pid"`
	}
	if err := c.Call(context.Background(), "pid", nil, &first); err != nil {
		t.Fatalf("pid: %v", err)
	}
	var dummy map[string]any
	err := c.Call(context.Background(), "echo", map[string]any{"crash": true}, &dummy)
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != CodeTransport {
		t.Fatalf("crash Call = %v, want transport error", err)
	}
	time.Sleep(30 * time.Millisecond)
	var second struct {
		PID int `json:"pid"`
	}
	if err := c.Call(context.Background(), "pid", nil, &second); err != nil {
		t.Fatalf("pid after crash: %v", err)
	}
	if second.PID == first.PID {
		t.Fatalf("plugin pid did not change after crash: %d", second.PID)
	}
}

func TestClientInitializeFailures(t *testing.T) {
	var stderr safeBuffer
	cfg := helperClientConfig(t, json.RawMessage(`{}`), &stderr)
	cfg.ProtocolVersion = 2
	_, err := NewClient(context.Background(), cfg)
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != CodeIncompatibleProtocol {
		t.Fatalf("protocol mismatch error = %v, want CodeIncompatibleProtocol", err)
	}

	cfg = helperClientConfig(t, json.RawMessage(`{"fail_configure":"missing key"}`), &stderr)
	_, err = NewClient(context.Background(), cfg)
	if !errors.As(err, &pe) || pe.Code != CodeInitializeFailed || !strings.Contains(pe.Message, "missing key") {
		t.Fatalf("configure error = %v, want CodeInitializeFailed with message", err)
	}

	cfg = helperClientConfig(t, json.RawMessage(`{}`), &stderr)
	cfg.Path = "/nonexistent/tinyfin-plugin-helper"
	if _, err := NewClient(context.Background(), cfg); err == nil {
		t.Fatal("NewClient with missing executable succeeded")
	}
}

func TestClientStatusAndRestart(t *testing.T) {
	c, _ := startHelper(t, json.RawMessage(`{}`))
	status := c.Status()
	if !status.Running || status.Info.Name != "helper" || status.Info.Protocol != ProtocolVersion {
		t.Fatalf("initial status = %+v", status)
	}
	if status.Restarts != 0 || status.LastError != "" || status.StartedAt.IsZero() {
		t.Fatalf("initial status counters = %+v", status)
	}
	var first struct {
		PID int `json:"pid"`
	}
	if err := c.Call(context.Background(), "pid", nil, &first); err != nil {
		t.Fatalf("pid: %v", err)
	}

	// Crash the child and observe the failed status.
	var dummy map[string]any
	if err := c.Call(context.Background(), "echo", map[string]any{"crash": true}, &dummy); err == nil {
		t.Fatal("crash call succeeded")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		status = c.Status()
		if !status.Running && status.LastError != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("status after crash = %+v", status)
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Restart replaces the process immediately, resets the error and counts
	// the successful start as a restart.
	if err := c.Restart(context.Background()); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	status = c.Status()
	if !status.Running || status.Restarts != 1 || status.LastError != "" {
		t.Fatalf("status after restart = %+v", status)
	}
	var second struct {
		PID int `json:"pid"`
	}
	if err := c.Call(context.Background(), "pid", nil, &second); err != nil {
		t.Fatalf("pid after restart: %v", err)
	}
	if second.PID == first.PID {
		t.Fatalf("pid did not change: %d", first.PID)
	}

	if err := c.Restart(context.Background()); err != nil {
		t.Fatalf("second Restart: %v", err)
	}
	if status = c.Status(); status.Restarts != 2 {
		t.Fatalf("restarts after second restart = %d, want 2", status.Restarts)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := c.Restart(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("Restart after Close = %v, want ErrClosed", err)
	}
	if status = c.Status(); status.Running || status.LastError == "" {
		t.Fatalf("status after Close = %+v", status)
	}
}
