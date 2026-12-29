package api

import (
	"io"
	"net/http"

	"github.com/rafaelvieiras/tinyfin/internal/bandwidth"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// mediaCountingWriter counts bytes written to a successful media response
// without changing a single byte, header or status. Error responses
// (status >= 400) are never attributed to a play session. It implements
// http.Flusher and Unwrap so streaming responses and http.ResponseController
// keep working, and ReadFrom copies through Write so progress is counted
// incrementally instead of only at the end of a multi-minute stream.
type mediaCountingWriter struct {
	http.ResponseWriter
	tracker     *bandwidth.Tracker
	meta        bandwidth.Meta
	status      int
	wroteHeader bool
}

func (w *mediaCountingWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.status = code
		w.wroteHeader = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *mediaCountingWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.count(n)
	return n, err
}

func (w *mediaCountingWriter) ReadFrom(r io.Reader) (int64, error) {
	buf := make([]byte, 32*1024)
	var total int64
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			wn, werr := w.Write(buf[:n])
			total += int64(wn)
			if werr != nil {
				return total, werr
			}
			if wn < n {
				return total, io.ErrShortWrite
			}
		}
		if rerr != nil {
			if rerr == io.EOF {
				return total, nil
			}
			return total, rerr
		}
	}
}

func (w *mediaCountingWriter) count(n int) {
	if n <= 0 || w.tracker == nil {
		return
	}
	status := w.status
	if !w.wroteHeader {
		status = http.StatusOK
	}
	if status < 200 || status >= 400 {
		return
	}
	w.tracker.Add(w.meta, n)
}

func (w *mediaCountingWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *mediaCountingWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// mediaMeta identifies the stream behind r for the bandwidth tracker. It
// prefers the request's PlaySessionId, falls back to the authenticated
// device id, and never reads or records credential values, paths or IPs.
func (s *Server) mediaMeta(r *http.Request, itemID storage.ItemID, kind string) bandwidth.Meta {
	q := caseInsensitiveQuery(r)
	meta := bandwidth.Meta{
		PlaySessionID: q.Get("playsessionid"),
		DeviceID:      q.Get("deviceid"),
		ItemID:        string(itemID),
		Kind:          kind,
	}
	if ac, ok := AuthFromContext(r.Context()); ok && ac != nil {
		if meta.DeviceID == "" {
			meta.DeviceID = ac.DeviceID
		}
		if ac.User.ID != "" {
			meta.Owner = string(ac.User.ID)
		}
	}
	return meta
}

// trackMedia wraps w so the bytes it successfully serves are attributed to
// the request's bandwidth session. The returned writer is only added around
// the media body itself (never around auth/validation or error responses).
func (s *Server) trackMedia(w http.ResponseWriter, r *http.Request, itemID storage.ItemID, kind string) http.ResponseWriter {
	if s == nil || s.bandwidth == nil {
		return w
	}
	return &mediaCountingWriter{
		ResponseWriter: w,
		tracker:        s.bandwidth,
		meta:           s.mediaMeta(r, itemID, kind),
	}
}
