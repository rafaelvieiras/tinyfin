package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
	"github.com/rafaelvieiras/tinyfin/internal/transcode"
)

func TestHLSJobKeyFollowsDeviceAndSession(t *testing.T) {
	q := func(s string) url.Values { v, _ := url.ParseQuery(s); return v }
	base := "mediasourceid=a&videocodec=h264"
	k0 := hlsJobKey("item", q(base))
	k1 := hlsJobKey("item", q(base+"&deviceid=d&playsessionid=p"))
	k2 := hlsJobKey("item", q(base+"&deviceid=d&playsessionid=p&videobitrate=1"))
	k3 := hlsJobKey("item", q(base+"&deviceid=d&playsessionid=P"))
	k4 := hlsJobKey("item", q(base+"&deviceid=e&playsessionid=p"))
	seen := map[string]bool{}
	for _, k := range []string{k0, k1, k2, k3, k4} {
		if seen[k] {
			t.Fatalf("two requests share the key %s", k)
		}
		seen[k] = true
	}
	if k1 != hlsJobKey("item", q(base+"&playsessionid=p&deviceid=d")) {
		t.Fatal("the order of the parameters changes the key")
	}
}

func TestKillEncodingsStopsTheSessionOnly(t *testing.T) {
	sh, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "ffmpeg.sh")
	if err := os.WriteFile(script, []byte("#!"+sh+"\nlast=\"${!#}\"\ntouch \"$last\"\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := &Server{transcode: testAPIScheduler(t, transcode.Config{FFmpegPath: script, WorkDir: dir})}
	req := transcode.Request{InputPath: "/dev/null", VideoCodec: "copy", AudioCodec: "copy", Container: "ts"}
	for _, k := range []string{"job-a", "job-b", "job-c"} {
		if _, err := s.transcode.Start(context.Background(), k, req); err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		for _, k := range []string{"job-a", "job-b", "job-c"} {
			s.transcode.Stop(k)
		}
	}()
	s.noteHLSEncoding("job-a", url.Values{"playsessionid": {"PsOne"}})
	s.noteHLSEncoding("job-b", url.Values{"playsessionid": {"psone"}})
	s.noteHLSEncoding("job-c", url.Values{"playsessionid": {"other"}})
	r := httptest.NewRequest("GET", "/Videos/x/stream?PlaySessionId=PSONE", nil)
	ctx, release := s.trackProgressiveEncoding(r)
	defer release()

	if n := s.killEncodings("psONE"); n != 3 {
		t.Fatalf("stopped %d encodes, want 3", n)
	}
	for k, want := range map[string]bool{"job-a": false, "job-b": false, "job-c": true} {
		if _, ok := s.transcode.Get(k); ok != want {
			t.Errorf("job %s present = %v, want %v", k, ok, want)
		}
	}
	if ctx.Err() == nil {
		t.Error("the progressive stream of the session is still running")
	}
	if n := s.killEncodings("psone"); n != 0 {
		t.Errorf("a second kill stopped %d encodes, want 0", n)
	}
}

func TestDeleteActiveEncodingsValidation(t *testing.T) {
	s := &Server{transcode: testAPIScheduler(t, transcode.Config{})}
	for _, c := range []struct {
		query string
		want  int
	}{
		{"", http.StatusBadRequest},
		{"?DeviceId=d", http.StatusBadRequest},
		{"?PlaySessionId=p", http.StatusBadRequest},
		{"?DeviceId=%20&PlaySessionId=p", http.StatusBadRequest},
		{"?deviceid=d&playsessionid=p", http.StatusNoContent},
	} {
		w := httptest.NewRecorder()
		s.handleDeleteActiveEncodings(w, httptest.NewRequest("DELETE", "/Videos/ActiveEncodings"+c.query, nil))
		if w.Code != c.want {
			t.Errorf("%q: status %d, want %d", c.query, w.Code, c.want)
		}
	}
}

// A stopped play session must end its HLS job immediately, not leave the
// encoder running until the idle window (or a later request): the report
// carries the PlaySessionId the encode was started under, while the job key
// is derived from the item, device, session and stream parameters.
func TestStoppedReportStopsThePlaySessionEncodings(t *testing.T) {
	sh, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found")
	}
	scriptDir := t.TempDir()
	script := filepath.Join(scriptDir, "ffmpeg.sh")
	if err := os.WriteFile(script, []byte("#!"+sh+"\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	st, err := sqlite.New(filepath.Join(dir, "tinyfin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := startTestServer(t, st, Config{ServerName: "TestServer", DataDir: t.TempDir(), TranscodeFFmpegPath: script})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	user := createTestUser(t, st, "stopper", "pw")
	token := loginToken(t, ts.URL, user.Name, "pw")

	key := "item-ps-stop"
	req := transcode.Request{InputPath: "/dev/null", VideoCodec: "copy", AudioCodec: "copy", Container: "ts"}
	if _, err := srv.transcode.Start(context.Background(), key, req); err != nil {
		t.Fatal(err)
	}
	srv.noteHLSEncoding(key, url.Values{"playsessionid": {"ps-stop"}})
	srv.encMu.Lock()
	srv.hlsSessions = map[string]string{"item|ps-stop": key}
	srv.encMu.Unlock()

	body := `{"ItemId":"00000000000000000000000000000000","PlaySessionId":"ps-stop","PositionTicks":0}`
	r, err := http.NewRequest(http.MethodPost, ts.URL+"/Sessions/Playing/Stopped", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "MediaBrowser Token="+token)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("Stopped status = %d, want 204", resp.StatusCode)
	}
	if _, ok := srv.transcode.Get(key); ok {
		t.Fatal("the stopped play session's HLS job is still running")
	}
	srv.encMu.Lock()
	_, stillNoted := srv.encodings.hls[key]
	srv.encMu.Unlock()
	if stillNoted {
		t.Fatal("the stopped job is still in the active-encoding map")
	}
	srv.encMu.Lock()
	_, stillSession := srv.hlsSessions["item|ps-stop"]
	srv.encMu.Unlock()
	if stillSession {
		t.Fatal("the stopped job is still in the HLS session map")
	}
}

// Stopping a job directly (including the idle watchdog path) forgets the
// bookkeeping the API keeps for it; otherwise every abandoned play session
// leaves a map entry behind for the life of the process.
func TestStoppingJobForgetsItsActiveEncoding(t *testing.T) {
	sh, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found")
	}
	script := filepath.Join(t.TempDir(), "ffmpeg.sh")
	if err := os.WriteFile(script, []byte("#!"+sh+"\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := sqlite.New(filepath.Join(t.TempDir(), "tinyfin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := startTestServer(t, st, Config{ServerName: "TestServer", DataDir: t.TempDir(), TranscodeFFmpegPath: script})
	key := "item-idle"
	req := transcode.Request{InputPath: "/dev/null", VideoCodec: "copy", AudioCodec: "copy", Container: "ts"}
	if _, err := srv.transcode.Start(context.Background(), key, req); err != nil {
		t.Fatal(err)
	}
	srv.noteHLSEncoding(key, url.Values{"playsessionid": {"ps-idle"}})
	srv.encMu.Lock()
	srv.hlsSessions = map[string]string{"item|ps-idle": key}
	srv.encMu.Unlock()

	srv.transcode.Stop(key)

	srv.encMu.Lock()
	_, noted := srv.encodings.hls[key]
	srv.encMu.Unlock()
	if noted {
		t.Error("encoding map entry survived Stop")
	}
	srv.encMu.Lock()
	_, session := srv.hlsSessions["item|ps-idle"]
	srv.encMu.Unlock()
	if session {
		t.Error("HLS session entry survived Stop")
	}
}

// Audio HLS jobs run through the same scheduler and must be bookkept under
// their play session just like video HLS jobs, or DELETE
// /Videos/ActiveEncodings and POST /Sessions/Playing/Stopped answer 204 while
// the encoder keeps running until its idle timeout.
func TestAudioHLSJobIsBookkeptAndStoppedBySession(t *testing.T) {
	sh, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found")
	}
	script := filepath.Join(t.TempDir(), "ffmpeg.sh")
	body := "#!" + sh + "\n" +
		"if [ \"$1\" = \"-hide_banner\" ] && [ \"$2\" = \"-encoders\" ]; then\n" +
		"  printf 'Encoders:\\n A....D aac                  AAC\\n A....D libopus              Opus\\n'\n" +
		"  exit 0\n" +
		"fi\n" +
		"if [ \"$1\" = \"-hide_banner\" ] && [ \"$2\" = \"-hwaccels\" ]; then exit 0; fi\n" +
		"if [ \"$1\" = \"-hide_banner\" ] && [ \"$2\" = \"-decoders\" ]; then exit 0; fi\n" +
		"exec sleep 30\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := sqlite.New(filepath.Join(t.TempDir(), "tinyfin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := &Server{store: st, transcode: testAPIScheduler(t, transcode.Config{FFmpegPath: script, WorkDir: t.TempDir()})}
	req := httptest.NewRequest(http.MethodGet, "/Audio/audio-1/main.m3u8?PlaySessionId=ps-audio&SegmentContainer=ts", nil)
	q := caseInsensitiveQuery(req)
	item := storage.Item{ID: storage.ItemID("audio-1"), Type: storage.ItemTypeAudio, Path: "/dev/null"}
	target := audioTargets["aac"]
	br := 128000
	job, err := srv.ensureAudioJob(req, item, target, br, q)
	if err != nil {
		t.Fatalf("ensureAudioJob: %v", err)
	}
	if job == nil {
		t.Fatal("ensureAudioJob returned a nil job")
	}
	key := audioJobKey(item.ID, target, br)
	srv.encMu.Lock()
	ps := srv.encodings.hls[key]
	sessionKey := srv.hlsSessions[string(item.ID)+"|ps-audio"]
	srv.encMu.Unlock()
	if ps != "ps-audio" {
		t.Fatalf("active encoding session = %q, want ps-audio", ps)
	}
	if sessionKey != key {
		t.Fatalf("hls session key = %q, want %q", sessionKey, key)
	}
	if n := srv.killEncodings("PS-AUDIO"); n != 1 {
		t.Fatalf("killEncodings stopped %d encodes, want 1", n)
	}
	if _, ok := srv.transcode.Get(key); ok {
		t.Fatal("audio HLS job is still running after its play session was stopped")
	}
}

// testAPIScheduler builds a scheduler around a local manager for tests that
// exercise Server methods without NewServer.
func testAPIScheduler(t *testing.T, cfg transcode.Config) *transcode.Scheduler {
	t.Helper()
	m := transcode.New(cfg)
	sched := transcode.NewScheduler(transcode.SchedulerConfig{
		Workers:      []transcode.Worker{transcode.NewLocalWorker("local", m, transcode.Capacity{CPU: -1})},
		MaxPerUser:   -1,
		QueueTimeout: time.Second,
		IdleAfter:    -1,
		LocalManager: m,
	})
	t.Cleanup(sched.Close)
	return sched
}
