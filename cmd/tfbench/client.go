package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// redactor removes tokens, temporary filesystem paths and any accidental URLs
// from error and note strings before they can reach the result document.
type redactor struct {
	mu      sync.RWMutex
	secrets []string
	paths   []string
}

var urlPattern = regexp.MustCompile(`https?://[^\s"']+`)

func (r *redactor) addSecret(s string) {
	if s == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.secrets = append(r.secrets, s)
	// Longest first so a longer token containing a shorter one is replaced
	// whole before the shorter fragment.
	sort.Slice(r.secrets, func(i, j int) bool { return len(r.secrets[i]) > len(r.secrets[j]) })
}

func (r *redactor) addPath(p string) {
	if p == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.paths = append(r.paths, p)
	sort.Slice(r.paths, func(i, j int) bool { return len(r.paths[i]) > len(r.paths[j]) })
}

func (r *redactor) clean(s string) string {
	if s == "" {
		return ""
	}
	r.mu.RLock()
	secrets := append([]string(nil), r.secrets...)
	paths := append([]string(nil), r.paths...)
	r.mu.RUnlock()
	for _, p := range paths {
		if p != "" {
			s = strings.ReplaceAll(s, p, "<tmp>")
		}
	}
	for _, sec := range secrets {
		if sec != "" {
			s = strings.ReplaceAll(s, sec, "<redacted>")
		}
	}
	s = urlPattern.ReplaceAllString(s, "<url>")
	return s
}

// runStats is the per-scenario request recorder and counter holder. It is
// safe for concurrent use.
type runStats struct {
	mu          sync.Mutex
	records     []RequestRecord
	admits      int
	queued      int
	queueWaitMs float64
	status503   int
	bytes       int64
	requests    int
}

func (s *runStats) record(req RequestRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, req)
	s.requests++
	s.bytes += req.Bytes
	if req.Status == http.StatusServiceUnavailable {
		s.status503++
	}
}

func (s *runStats) noteAdmission() {
	s.mu.Lock()
	s.admits++
	s.mu.Unlock()
}

func (s *runStats) noteQueuedWait(d time.Duration) {
	s.mu.Lock()
	s.queued++
	s.queueWaitMs += msFloat(d)
	s.mu.Unlock()
}

func (s *runStats) snapshot() []RequestRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]RequestRecord, len(s.records))
	copy(out, s.records)
	return out
}

func (s *runStats) apply(m *Metrics) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m.RequestsTotal = s.requests
	m.BytesTransferred = s.bytes
	m.Status503Count = s.status503
	m.Admissions = s.admits
	m.QueuedRequests = s.queued
	m.QueueWaitMs = s.queueWaitMs
}

// httpResponse is one completed HTTP request with server-independent timing.
type httpResponse struct {
	Status      int
	Body        []byte
	Bytes       int64
	Duration    time.Duration
	StartedAt   time.Time
	FirstByteAt time.Time
	CompletedAt time.Time
}

type benchClient struct {
	baseURL  string
	deviceID string
	token    string
	http     *http.Client
	timeout  time.Duration
	stats    *runStats
	redactor *redactor
}

func newBenchClient(baseURL, deviceID string, timeout time.Duration, stats *runStats, red *redactor) *benchClient {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	tr := &http.Transport{
		Proxy:                 nil, // never route loopback benchmark traffic through an environment proxy
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: timeout,
	}
	return &benchClient{
		baseURL:  strings.TrimRight(baseURL, "/"),
		deviceID: deviceID,
		http:     &http.Client{Transport: tr, Timeout: timeout},
		timeout:  timeout,
		stats:    stats,
		redactor: red,
	}
}

func (c *benchClient) authHeader() string {
	parts := []string{
		fmt.Sprintf(`Client="%s"`, benchClientName),
		`Device="Tfbench"`,
		fmt.Sprintf(`DeviceId="%s"`, c.deviceID),
		fmt.Sprintf(`Version="%s"`, benchClientVer),
	}
	if c.token != "" {
		parts = append(parts, fmt.Sprintf(`Token="%s"`, c.token))
	}
	return "MediaBrowser " + strings.Join(parts, ", ")
}

// login authenticates through /Users/AuthenticateByName. The request and the
// returned token are never recorded in the result document; the token is
// registered with the redactor so later error text cannot leak it.
func (c *benchClient) login(ctx context.Context, username, password string) error {
	body, err := json.Marshal(map[string]string{"Username": username, "Pw": password})
	if err != nil {
		return err
	}
	resp, err := c.do(ctx, http.MethodPost, c.baseURL+"/Users/AuthenticateByName", body, "", "", false)
	if err != nil {
		return fmt.Errorf("authenticate as %s: %w", username, err)
	}
	if resp.Status != http.StatusOK {
		return fmt.Errorf("authenticate as %s: HTTP %d", username, resp.Status)
	}
	var out struct {
		AccessToken string `json:"AccessToken"`
	}
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return fmt.Errorf("authenticate as %s: invalid response", username)
	}
	if out.AccessToken == "" {
		return fmt.Errorf("authenticate as %s: empty token", username)
	}
	c.token = out.AccessToken
	if c.redactor != nil {
		c.redactor.addSecret(c.token)
	}
	return nil
}

// do executes one request. If record is true it is added to the scenario
// request log. kind and label are synthetic classification values; target
// must be an absolute URL or a path beginning with "/".
func (c *benchClient) do(ctx context.Context, method, target string, body []byte, label, kind string, record bool) (*httpResponse, error) {
	abs := target
	if strings.HasPrefix(target, "/") {
		abs = c.baseURL + target
	}
	reqCtx := ctx
	var cancel context.CancelFunc
	if c.timeout > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, abs, reader)
	if err != nil {
		err = fmt.Errorf("build request: %s", c.cleanError(err))
		c.recordResult(record, label, kind, 0, 0, time.Now(), time.Time{}, time.Now(), err)
		return nil, err
	}
	req.Header.Set("Authorization", c.authHeader())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		err = fmt.Errorf("transport error: %s", c.cleanError(err))
		c.recordResult(record, label, kind, 0, 0, start, time.Time{}, time.Now(), err)
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var firstByte time.Time
	var buf bytes.Buffer
	var total int64
	tmp := make([]byte, 32*1024)
	for {
		n, rerr := resp.Body.Read(tmp)
		if n > 0 {
			if firstByte.IsZero() {
				firstByte = time.Now()
			}
			total += int64(n)
			if buf.Len() < 64<<20 {
				buf.Write(tmp[:n])
			}
		}
		if rerr != nil {
			if rerr == io.EOF {
				break
			}
			err = fmt.Errorf("read response: %s", c.cleanError(rerr))
			completed := time.Now()
			c.recordResult(record, label, kind, resp.StatusCode, total, start, firstByte, completed, err)
			return nil, err
		}
	}
	completed := time.Now()
	res := &httpResponse{
		Status:      resp.StatusCode,
		Body:        buf.Bytes(),
		Bytes:       total,
		Duration:    completed.Sub(start),
		StartedAt:   start,
		FirstByteAt: firstByte,
		CompletedAt: completed,
	}
	c.recordResult(record, label, kind, res.Status, total, start, firstByte, completed, nil)
	return res, nil
}

func (c *benchClient) recordResult(record bool, label, kind string, status int, bytes int64, start, firstByte, completed time.Time, err error) {
	if !record {
		return
	}
	dur := completed.Sub(start)
	rec := RequestRecord{
		Label:      label,
		Kind:       kind,
		Status:     status,
		DurationMs: msFloat(dur),
		Bytes:      bytes,
	}
	if err != nil {
		rec.Error = c.cleanError(err)
	}
	c.stats.record(rec)
}

func (c *benchClient) cleanError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if c.redactor != nil {
		msg = c.redactor.clean(msg)
	} else {
		msg = urlPattern.ReplaceAllString(msg, "<url>")
	}
	return msg
}

// resolveURL resolves a relative reference (a playlist line or TranscodingUrl)
// against base. It returns an absolute URL string for the next request.
func resolveURL(base, ref string) (string, error) {
	if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") {
		return ref, nil
	}
	b, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("parse base URL: %w", err)
	}
	r, err := url.Parse(ref)
	if err != nil {
		return "", fmt.Errorf("parse playlist reference: %w", err)
	}
	return b.ResolveReference(r).String(), nil
}

// parsePlaylistURIs returns the non-comment, non-empty lines of an HLS
// playlist (variant URIs from a master playlist, media URIs from a media
// playlist) trimmed of surrounding whitespace.
func parsePlaylistURIs(body []byte) []string {
	var out []string
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, line)
	}
	return out
}
