package api

import (
	"errors"
	"hash/fnv"
	"net/http"
	"strings"

	"github.com/rafaelvieiras/tinyfin/internal/transcode"
)

// transcodeSpec builds a scheduler admission request for r. Owner is the
// authenticated user's ID (or a device-scoped label when an API key has no
// user), never a token or a secret; it only feeds per-owner fairness and
// telemetry (docs/23, docs/24).
func (s *Server) transcodeSpec(r *http.Request, key, itemID string, req transcode.Request) transcode.JobSpec {
	owner := "anonymous"
	device := caseInsensitiveQuery(r).Get("deviceid")
	if ac, ok := AuthFromContext(r.Context()); ok && ac != nil {
		if ac.User.ID != "" {
			owner = string(ac.User.ID)
		} else if ac.DeviceID != "" {
			owner = "device:" + ac.DeviceID
		}
		if device == "" {
			device = ac.DeviceID
		}
	}
	if owner == "anonymous" && device != "" {
		owner = "device:" + device
	}
	var reasons []string
	for _, part := range strings.Split(caseInsensitiveQuery(r).Get("transcodereasons"), ",") {
		if reason := strings.TrimSpace(part); reason != "" {
			reasons = append(reasons, reason)
		}
	}
	return transcode.JobSpec{
		Key:              key,
		Owner:            owner,
		DeviceID:         device,
		PlaySessionID:    caseInsensitiveQuery(r).Get("playsessionid"),
		ItemID:           itemID,
		TranscodeReasons: reasons,
		Request:          req,
	}
}

// writeTranscodeError maps a scheduler admission failure to 503 and other
// transcode errors to 500 (docs/23: capacity exhaustion is backpressure, not a
// server bug and never an eviction of another user's stream).
func writeTranscodeError(w http.ResponseWriter, err error) {
	if errors.Is(err, transcode.ErrBusy) {
		writeHLSFailure(w, http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusInternalServerError)
}

// lockJobKey serializes job lookup/start/replacement for one key across
// concurrent requests (an HLS init segment and its first media segment often
// arrive together). A striped mutex avoids an unbounded per-key map.
func (s *Server) lockJobKey(key string) func() {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	mu := &s.jobStripes[h.Sum32()%uint32(len(s.jobStripes))]
	mu.Lock()
	return mu.Unlock
}
