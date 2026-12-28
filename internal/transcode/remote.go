package transcode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// remoteJob is the client-side handle of a job running on a remote worker
// (docs/23-transcode-scheduler.md). The worker owns the process and files;
// this side exposes the same Job methods as a local job by proxying status,
// playlist and segment requests.
type remoteJob struct {
	baseURL string
	secret  string
	client  *http.Client
	ext     string

	statusMu  sync.Mutex
	statusAt  time.Time
	status    remoteStatus
	statusExt string
	statusErr error
}

type remoteStatus struct {
	SessionID string `json:"sessionId"`
	Done      bool   `json:"done"`
	Error     string `json:"error"`
	Written   int    `json:"written"`
}

const remoteStatusTTL = 75 * time.Millisecond

func newRemoteJob(baseURL, secret string, client *http.Client, req Request, key string) *Job {
	ext := req.Container
	if ext == "" {
		ext = "ts"
	}
	job := &Job{
		sessionID:      key,
		startNumber:    req.StartNumber,
		startTicks:     req.StartTimeTicks,
		segmentSeconds: req.SegmentSeconds,
		throttleDelay:  req.ThrottleDelaySeconds,
		ext:            ext,
		clientTicks:    req.StartTimeTicks,
		lastRequest:    time.Now(),
		remote: &remoteJob{
			baseURL: strings.TrimRight(baseURL, "/"),
			secret:  secret,
			client:  client,
			ext:     ext,
		},
	}
	return job
}

func (j *Job) remoteURL(suffix string) string {
	return j.remote.baseURL + "/internal/transcode/v1" + suffix
}

func jobPath(key string) string {
	return url.PathEscape(key)
}

func (r *remoteJob) request(ctx context.Context, method, path string, body []byte, contentType string) (*http.Request, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, path, rd)
	if err != nil {
		return nil, err
	}
	if r.secret != "" {
		req.Header.Set("Authorization", "Bearer "+r.secret)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return req, nil
}

func (r *remoteJob) statusRequest(j *Job, ext string) (remoteStatus, error) {
	if ext == "" {
		ext = r.ext
	}
	r.statusMu.Lock()
	if !r.statusAt.IsZero() && r.statusExt == ext && time.Since(r.statusAt) < remoteStatusTTL {
		st, err := r.status, r.statusErr
		r.statusMu.Unlock()
		return st, err
	}
	r.statusMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	u := j.remoteURL("/jobs/" + jobPath(j.sessionID) + "/status?ext=" + url.QueryEscape(ext))
	req, err := r.request(ctx, http.MethodGet, u, nil, "")
	if err != nil {
		return remoteStatus{}, err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		r.cacheStatus(ext, remoteStatus{}, err)
		return remoteStatus{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("worker status %s: HTTP %d", j.sessionID, resp.StatusCode)
		r.cacheStatus(ext, remoteStatus{}, err)
		return remoteStatus{}, err
	}
	var st remoteStatus
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&st); err != nil {
		r.cacheStatus(ext, remoteStatus{}, err)
		return remoteStatus{}, err
	}
	r.cacheStatus(ext, st, nil)
	return st, nil
}

func (r *remoteJob) cacheStatus(ext string, st remoteStatus, err error) {
	r.statusMu.Lock()
	r.status = st
	r.statusExt = ext
	r.statusErr = err
	r.statusAt = time.Now()
	r.statusMu.Unlock()
}

func (r *remoteJob) done(j *Job) bool {
	st, err := r.statusRequest(j, r.ext)
	if err != nil {
		return true
	}
	return st.Done
}

func (r *remoteJob) err(j *Job) error {
	st, err := r.statusRequest(j, r.ext)
	if err != nil {
		return err
	}
	if st.Done && st.Error != "" {
		return errors.New(st.Error)
	}
	return nil
}

func (r *remoteJob) written(j *Job, ext string) int {
	st, err := r.statusRequest(j, ext)
	if err != nil {
		return -1
	}
	return st.Written
}

func (r *remoteJob) readPlaylist(j *Job) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := r.request(ctx, http.MethodGet, j.remoteURL("/jobs/"+jobPath(j.sessionID)+"/playlist"), nil, "")
	if err != nil {
		return nil, err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return nil, os.ErrNotExist
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("worker playlist %s: HTTP %d", j.sessionID, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

func (r *remoteJob) fileSize(j *Job, name string) (int64, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	u := j.remoteURL("/jobs/" + jobPath(j.sessionID) + "/files/" + url.PathEscape(name))
	req, err := r.request(ctx, http.MethodHead, u, nil, "")
	if err != nil {
		return 0, false
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return 0, false
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(resp.Header.Get("Content-Length")), 10, 64)
	if err != nil || n < 0 {
		return 0, true
	}
	return n, true
}

func (r *remoteJob) serveFile(w http.ResponseWriter, req *http.Request, j *Job, name string) error {
	u := j.remoteURL("/jobs/" + jobPath(j.sessionID) + "/files/" + url.PathEscape(name))
	ctx := req.Context()
	out, err := http.NewRequestWithContext(ctx, req.Method, u, nil)
	if err != nil {
		return err
	}
	if r.secret != "" {
		out.Header.Set("Authorization", "Bearer "+r.secret)
	}
	for _, h := range []string{"Range", "If-Range", "If-None-Match", "If-Modified-Since"} {
		if v := req.Header.Get(h); v != "" {
			out.Header.Set(h, v)
		}
	}
	resp, err := r.client.Do(out)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if req.Method == http.MethodHead {
		return nil
	}
	_, _ = io.Copy(w, resp.Body)
	return nil
}

func (r *remoteJob) touch(j *Job) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := r.request(ctx, http.MethodPost, j.remoteURL("/jobs/"+jobPath(j.sessionID)+"/touch"), nil, "")
	if err != nil {
		return
	}
	resp, err := r.client.Do(req)
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
}

func (r *remoteJob) watch(j *Job, ticks int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]int64{"clientTicks": ticks})
	req, err := r.request(ctx, http.MethodPost, j.remoteURL("/jobs/"+jobPath(j.sessionID)+"/watch"), body, "application/json")
	if err != nil {
		return
	}
	resp, err := r.client.Do(req)
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
}
