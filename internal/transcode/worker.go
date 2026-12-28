package transcode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Capacity is a worker's advertised budget in abstract units. It is per
// worker, never a process-wide job count: adding a worker adds capacity
// (docs/23-transcode-scheduler.md, D24). A negative CPU or GPU value means
// unlimited for that dimension (tests and explicit operators only).
type Capacity struct {
	CPU int `json:"cpu"`
	GPU int `json:"gpu"`
}

// Cost is the estimated resource cost of one job. Every job charges one CPU
// unit; jobs whose request selects a hardware encoder or decoder also charge
// one GPU unit (docs/23's capacity model).
type Cost struct {
	CPU int `json:"cpu"`
	GPU int `json:"gpu"`
}

// EstimateCost returns the scheduler cost of req. A job that selects a
// hardware encoder or decoder through the request's Encoding settings costs
// CPU=1, GPU=1; software/copied/audio-only jobs cost CPU=1, GPU=0. The GPU
// charge is made from the configured path at admission, before the per-job
// host check can fall back to software, so a hardware-capable request never
// bypasses the GPU budget; CPU is still charged for every job so a software
// fallback stays accounted for. Resolution/codec/HDR weighted costs can extend
// this function and worker capacities without changing the scheduler API.
func EstimateCost(req Request) Cost {
	cost := Cost{CPU: 1}
	if _, ok := hardwareEncodeSelection(req); ok {
		cost.GPU = 1
		return cost
	}
	if _, ok := hardwareDecodeSelection(req); ok {
		cost.GPU = 1
	}
	return cost
}

// DefaultCPUCapacity returns the default per-worker CPU capacity: the host's
// CPU count, at least one. A zero flag value means this default; a negative
// explicit value disables the limit for that dimension.
func DefaultCPUCapacity() int {
	n := runtime.NumCPU()
	if n < 1 {
		n = 1
	}
	return n
}

// Worker is one transcode worker backend: the embedded local Manager or a
// remote HTTP worker (docs/23). The scheduler only depends on this interface.
type Worker interface {
	ID() string
	Capacity() Capacity
	// Start launches key with req on this worker. The returned Job exposes
	// the same file/status methods for local and remote workers.
	Start(ctx context.Context, key string, req Request) (*Job, error)
	Stop(key string)
	Healthy(ctx context.Context) error
}

// LocalWorker adapts the in-process Manager to Worker. It is what makes the
// single-binary default unchanged: no network, no secret, no extra process.
type LocalWorker struct {
	id  string
	mgr *Manager
	cap Capacity
}

// NewLocalWorker wraps mgr as a worker with the given capacity.
func NewLocalWorker(id string, mgr *Manager, capacity Capacity) *LocalWorker {
	if id == "" {
		id = "local"
	}
	return &LocalWorker{id: id, mgr: mgr, cap: capacity}
}

func (w *LocalWorker) ID() string         { return w.id }
func (w *LocalWorker) Kind() string       { return "local" }
func (w *LocalWorker) Capacity() Capacity { return w.cap }
func (w *LocalWorker) Start(ctx context.Context, key string, req Request) (*Job, error) {
	return w.mgr.Start(ctx, key, req)
}
func (w *LocalWorker) Stop(key string)               { w.mgr.Stop(key) }
func (w *LocalWorker) Healthy(context.Context) error { return nil }
func (w *LocalWorker) AddOnStopped(fn func(string))  { w.mgr.AddOnStopped(fn) }

// RemoteWorker is an HTTP client for a worker process running the protocol in
// internal/transcode/worker_server.go.
type RemoteWorker struct {
	id      string
	baseURL string
	secret  string
	client  *http.Client
	cap     Capacity
}

// NewRemoteWorker contacts baseURL's capacity endpoint and builds a worker.
// baseURL is the worker's root address (e.g. http://worker-host:8097); empty
// or unreachable endpoints return an error so the operator sees a bad list at
// startup. client may be nil; a dedicated transport with a bounded response
// header timeout is created in that case.
func NewRemoteWorker(baseURL, secret string, client *http.Client) (*RemoteWorker, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return nil, fmt.Errorf("transcode: empty worker url")
	}
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("transcode: invalid worker url %q", baseURL)
	}
	if client == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.ResponseHeaderTimeout = 10 * time.Second
		client = &http.Client{Transport: tr}
	}
	w := &RemoteWorker{baseURL: baseURL, secret: secret, client: client}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := w.newRequest(ctx, http.MethodGet, "/internal/transcode/v1/capacity", nil, "")
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("transcode: worker %s: %w", baseURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("transcode: worker %s: capacity HTTP %d", baseURL, resp.StatusCode)
	}
	var out capacityResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("transcode: worker %s: decode capacity: %w", baseURL, err)
	}
	w.id = out.ID
	if w.id == "" {
		w.id = u.Host
	}
	w.cap = out.Capacity
	return w, nil
}

func (w *RemoteWorker) ID() string         { return w.id }
func (w *RemoteWorker) Kind() string       { return "remote" }
func (w *RemoteWorker) Capacity() Capacity { return w.cap }

func (w *RemoteWorker) newRequest(ctx context.Context, method, path string, body []byte, contentType string) (*http.Request, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, w.baseURL+path, rd)
	if err != nil {
		return nil, err
	}
	if w.secret != "" {
		req.Header.Set("Authorization", "Bearer "+w.secret)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return req, nil
}

func (w *RemoteWorker) Start(ctx context.Context, key string, req Request) (*Job, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	u := "/internal/transcode/v1/jobs/" + url.PathEscape(key)
	hreq, err := w.newRequest(ctx, http.MethodPost, u, body, "application/json")
	if err != nil {
		return nil, err
	}
	resp, err := w.client.Do(hreq)
	if err != nil {
		return nil, fmt.Errorf("transcode: worker %s start %s: %w", w.id, key, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return nil, startHTTPError(resp)
	}
	return newRemoteJob(w.baseURL, w.secret, w.client, req, key), nil
}

func (w *RemoteWorker) Stop(key string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := w.newRequest(ctx, http.MethodDelete, "/internal/transcode/v1/jobs/"+url.PathEscape(key), nil, "")
	if err != nil {
		return
	}
	resp, err := w.client.Do(req)
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
}

func startHTTPError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	msg := strings.TrimSpace(string(b))
	if msg == "" {
		msg = strconv.Itoa(resp.StatusCode)
	}
	return fmt.Errorf("worker start: HTTP %d: %s", resp.StatusCode, msg)
}

func (w *RemoteWorker) Healthy(ctx context.Context) error {
	req, err := w.newRequest(ctx, http.MethodGet, "/internal/transcode/v1/capacity", nil, "")
	if err != nil {
		return err
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("worker %s capacity HTTP %d", w.id, resp.StatusCode)
	}
	return nil
}
