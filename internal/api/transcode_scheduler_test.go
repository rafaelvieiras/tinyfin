package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/transcode"
)

func TestTranscodeSpecUsesUserOrDeviceWithoutSecrets(t *testing.T) {
	s := &Server{}
	req := httptest.NewRequest(http.MethodGet, "/Videos/x/main.m3u8?PlaySessionId=ps-1&DeviceId=dev-1&ApiKey=super-secret&TranscodeReasons=AudioCodecNotSupported,%20VideoCodecNotSupported,,", nil)
	req = req.WithContext(contextWithAuth(req.Context(), &AuthContext{User: storage.User{ID: "user-1"}, Token: "super-secret"}))
	spec := s.transcodeSpec(req, "job-key", "item-1", transcode.Request{})
	if spec.Owner != "user-1" || spec.DeviceID != "dev-1" || spec.PlaySessionID != "ps-1" || spec.Key != "job-key" || spec.ItemID != "item-1" ||
		len(spec.TranscodeReasons) != 2 || spec.TranscodeReasons[0] != "AudioCodecNotSupported" || spec.TranscodeReasons[1] != "VideoCodecNotSupported" {
		t.Fatalf("spec = %+v", spec)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/Videos/x/main.m3u8?PlaySessionId=ps-2&DeviceId=dev-2", nil)
	req2 = req2.WithContext(contextWithAuth(req2.Context(), &AuthContext{IsAPIKey: true, DeviceID: "dev-2", Token: "api-key-secret"}))
	spec2 := s.transcodeSpec(req2, "job-key-2", "item-2", transcode.Request{})
	if spec2.Owner != "device:dev-2" || spec2.DeviceID != "dev-2" {
		t.Fatalf("api-key spec = %+v", spec2)
	}
}

func TestTranscodeBusyMapsTo503(t *testing.T) {
	w := httptest.NewRecorder()
	writeTranscodeError(w, fmt.Errorf("%w: queue timeout", transcode.ErrBusy))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("busy status = %d, want 503", w.Code)
	}
	w2 := httptest.NewRecorder()
	writeTranscodeError(w2, errors.New("ffmpeg failed"))
	if w2.Code != http.StatusInternalServerError {
		t.Fatalf("other error status = %d, want 500", w2.Code)
	}
}
