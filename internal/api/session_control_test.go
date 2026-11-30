package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/coder/websocket"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// TestCanControlSession is session.control.R1's matrix: an API key and an
// ownerless session are always controllable, the caller's own account (primary
// or attached) is, and anyone else needs EnableRemoteControlOfOtherUsers.
func TestCanControlSession(t *testing.T) {
	apiKeyCaller := &AuthContext{IsAPIKey: true, Authenticated: true}
	plainCaller := func(withFlag bool) *AuthContext {
		return &AuthContext{
			Authenticated: true,
			User:          userWithPolicy(t, "22222222222222222222222222222222", withFlag),
		}
	}
	attached := sessionSummary{
		id:              "session-1",
		userID:          "44444444444444444444444444444444",
		deviceID:        "dev-1",
		additionalUsers: []sessionUserDto{{UserID: "22222222222222222222222222222222", UserName: "me"}},
	}
	own := sessionSummary{id: "session-2", userID: "22222222222222222222222222222222", deviceID: "dev-2"}
	somebodyElse := sessionSummary{id: "session-3", userID: "33333333333333333333333333333333", deviceID: "dev-3"}
	ownerless := sessionSummary{id: "session-4", deviceID: "dev-4"}

	s := &Server{}
	cases := []struct {
		name   string
		caller *AuthContext
		target sessionSummary
		want   bool
	}{
		{"api key may drive anybody", apiKeyCaller, somebodyElse, true},
		{"a session with no user is free to drive", plainCaller(false), ownerless, true},
		{"the caller's own session", plainCaller(false), own, true},
		{"a session the caller is attached to", plainCaller(false), attached, true},
		{"somebody else's session without the flag", plainCaller(false), somebodyElse, false},
		{"somebody else's session with the flag", plainCaller(true), somebodyElse, true},
	}
	for _, c := range cases {
		if got := s.canControlSession(c.caller, c.target); got != c.want {
			t.Errorf("%s: canControlSession = %v, want %v", c.name, got, c.want)
		}
	}
}

// userWithPolicy builds the minimum storage.User canControlSession reads.
func userWithPolicy(t *testing.T, id string, remoteControl bool) storage.User {
	t.Helper()
	policy := `{"IsHidden":false,"EnableRemoteControlOfOtherUsers":false}`
	if remoteControl {
		policy = `{"IsHidden":false,"EnableRemoteControlOfOtherUsers":true}`
	}
	return storage.User{ID: storage.UserID(id), Name: "me", Policy: policy}
}

// TestSessionCommandEnumParsing covers the command names a route accepts and the
// ones it refuses (session.control.R5, R8, R11).
func TestSessionCommandEnumParsing(t *testing.T) {
	if got, ok := canonicalGeneralCommand("volumeup"); !ok || got != "VolumeUp" {
		t.Errorf("canonicalGeneralCommand(volumeup) = %q, %v; want VolumeUp, true", got, ok)
	}
	if _, ok := canonicalGeneralCommand("NotACommand"); ok {
		t.Error("an unknown general command was accepted")
	}
	if got, ok := canonicalPlaystateCommand("seek"); !ok || got != "Seek" {
		t.Errorf("canonicalPlaystateCommand(seek) = %q, %v; want Seek, true", got, ok)
	}
	// An absent play command is PlayNow, the enum's own zero value.
	if got, ok := canonicalPlayCommand(""); !ok || got != "PlayNow" {
		t.Errorf("canonicalPlayCommand(\"\") = %q, %v; want PlayNow, true", got, ok)
	}
	if got, ok := canonicalPlayCommand("PlayShuffle"); !ok || got != "PlayShuffle" {
		t.Errorf("canonicalPlayCommand(PlayShuffle) = %q, %v", got, ok)
	}
	if _, ok := canonicalPlayCommand("Bogus"); ok {
		t.Error("an unknown play command was accepted")
	}
}

// TestParseGUIDList covers the collection binder behavior the play route relies
// on: comma-separated and repeated values, malformed entries dropped.
func TestParseGUIDList(t *testing.T) {
	a := "0123456789abcdef0123456789abcdef"
	b := "fedcba9876543210fedcba9876543210"
	got := parseGUIDList([]string{a + "," + b, "not-a-guid", "", b})
	want := []string{a, b, b}
	if len(got) != len(want) {
		t.Fatalf("parseGUIDList = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("parseGUIDList[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestSessionControlDeliversFrames drives the routes end to end: a second
// account holds a socket, the administrator addresses its session, and the frame
// the client receives is asserted (session.control.R4-R11).
func TestSessionControlDeliversFrames(t *testing.T) {
	ts, st, _ := newSocketTestServer(t)
	admin := createTestAdminUser(t, st, "admin", "admin-pass")
	adminToken := testLoginToken(t, ts, admin.Name, "admin-pass", "dev-admin")
	alice := createTestUser(t, st, "alice", "alice-pass")
	aliceToken := testLoginToken(t, ts, alice.Name, "alice-pass", "dev-alice")

	conn := dialSocket(t, ts, aliceToken)
	sessionID := sessionIDForDevice(t, ts, adminToken, "dev-alice")

	// A message reaches the socket as a DisplayMessage command with the
	// all-zero controlling id.
	if code, _ := sessionRequest(t, ts, adminToken, http.MethodPost, "/Sessions/"+sessionID+"/Message",
		map[string]string{"Text": "hello", "Header": "Heads up"}); code != http.StatusNoContent {
		t.Fatalf("message status = %d, want 204", code)
	}
	frame := readSocketMessageOfType(t, conn, "GeneralCommand")
	assertFrameData(t, frame, map[string]any{
		"Name":              "DisplayMessage",
		"ControllingUserId": zeroUserIDHex,
	}, map[string]any{"Header": "Heads up", "Text": "hello"})

	// A bare command carries the caller's own account.
	if code, _ := sessionRequest(t, ts, adminToken, http.MethodPost, "/Sessions/"+sessionID+"/Command/VolumeUp", nil); code != http.StatusNoContent {
		t.Fatalf("command status = %d, want 204", code)
	}
	frame = readSocketMessageOfType(t, conn, "GeneralCommand")
	assertFrameData(t, frame, map[string]any{
		"Name":              "VolumeUp",
		"ControllingUserId": string(admin.ID),
	}, map[string]any{})

	// Playstate: a seek carries its position.
	if code, _ := sessionRequest(t, ts, adminToken, http.MethodPost, "/Sessions/"+sessionID+"/Playing/Seek?seekPositionTicks=12345678", nil); code != http.StatusNoContent {
		t.Fatalf("seek status = %d, want 204", code)
	}
	frame = readSocketMessageOfType(t, conn, "Playstate")
	data := decodeFrameData(t, frame)
	if data["Command"] != "Seek" {
		t.Errorf("Command = %v, want Seek", data["Command"])
	}
	if got, ok := data["SeekPositionTicks"].(float64); !ok || int64(got) != 12345678 {
		t.Errorf("SeekPositionTicks = %v, want 12345678", data["SeekPositionTicks"])
	}

	// Play with no resolvable ids pushes an empty array, never null.
	if code, _ := sessionRequest(t, ts, adminToken, http.MethodPost, "/Sessions/"+sessionID+"/Playing?playCommand=PlayNow&itemIds=", nil); code != http.StatusNoContent {
		t.Fatalf("play status = %d, want 204", code)
	}
	frame = readSocketMessageOfType(t, conn, "Play")
	data = decodeFrameData(t, frame)
	ids, ok := data["ItemIds"].([]any)
	if !ok || len(ids) != 0 {
		t.Errorf("ItemIds = %v, want an empty array", data["ItemIds"])
	}
	if data["PlayCommand"] != "PlayNow" {
		t.Errorf("PlayCommand = %v, want PlayNow", data["PlayCommand"])
	}
}

// TestSessionControlPermissions covers the refusal paths over HTTP: a plain
// account may not drive another account's session, an unknown session is a 404
// with the reference's own text, and an empty message body is a 400.
func TestSessionControlPermissions(t *testing.T) {
	ts, st, _ := newSocketTestServer(t)
	admin := createTestAdminUser(t, st, "admin", "admin-pass")
	adminToken := testLoginToken(t, ts, admin.Name, "admin-pass", "dev-admin")
	alice := createTestUser(t, st, "alice", "alice-pass")
	aliceToken := testLoginToken(t, ts, alice.Name, "alice-pass", "dev-alice")
	createTestUser(t, st, "bob", "bob-pass")

	adminSession := sessionIDForDevice(t, ts, adminToken, "dev-admin")

	if code, _ := sessionRequest(t, ts, aliceToken, http.MethodPost, "/Sessions/"+adminSession+"/Message",
		map[string]string{"Text": "not mine"}); code != http.StatusForbidden {
		t.Errorf("plain user driving another session = %d, want 403", code)
	}

	code, body := sessionRequest(t, ts, adminToken, http.MethodPost, "/Sessions/deadbeefdeadbeefdeadbeefdeadbeef/Message",
		map[string]string{"Text": "x"})
	if code != http.StatusNotFound {
		t.Errorf("unknown session = %d, want 404", code)
	}
	if string(bytes.TrimSpace(body)) != "Error processing request." {
		t.Errorf("unknown session body = %q, want the reference's own text", body)
	}

	if code, _ := sessionRequest(t, ts, adminToken, http.MethodPost, "/Sessions/"+adminSession+"/Message",
		map[string]string{"Header": "no text"}); code != http.StatusBadRequest {
		t.Errorf("message with no text = %d, want 400", code)
	}

	// The session's own user cannot be attached to it, and cannot be removed.
	if code, _ := sessionRequest(t, ts, adminToken, http.MethodPost, "/Sessions/"+adminSession+"/User/"+string(admin.ID), nil); code != http.StatusBadRequest {
		t.Errorf("attaching the primary user = %d, want 400", code)
	}
	if code, _ := sessionRequest(t, ts, adminToken, http.MethodDelete, "/Sessions/"+adminSession+"/User/"+string(admin.ID), nil); code != http.StatusBadRequest {
		t.Errorf("removing the primary user = %d, want 400", code)
	}

	// A non-administrator may not attach somebody else, even to their own
	// session (session.control.R13).
	aliceSession := sessionIDForDevice(t, ts, adminToken, "dev-alice")
	bob := createTestUser(t, st, "carol", "carol-pass")
	if code, _ := sessionRequest(t, ts, aliceToken, http.MethodPost, "/Sessions/"+aliceSession+"/User/"+string(bob.ID), nil); code != http.StatusForbidden {
		t.Errorf("plain user attaching another account = %d, want 403", code)
	}
}

// TestAdditionalUsersRoundTrip attaches and detaches an account and reads the
// list back through GET /Sessions (session.control.R12).
func TestAdditionalUsersRoundTrip(t *testing.T) {
	ts, st, _ := newSocketTestServer(t)
	admin := createTestAdminUser(t, st, "admin", "admin-pass")
	adminToken := testLoginToken(t, ts, admin.Name, "admin-pass", "dev-admin")
	alice := createTestUser(t, st, "alice", "alice-pass")
	testLoginToken(t, ts, alice.Name, "alice-pass", "dev-alice")
	bob := createTestUser(t, st, "bob", "bob-pass")

	aliceSession := sessionIDForDevice(t, ts, adminToken, "dev-alice")
	if code, _ := sessionRequest(t, ts, adminToken, http.MethodPost, "/Sessions/"+aliceSession+"/User/"+string(bob.ID), nil); code != http.StatusNoContent {
		t.Fatalf("attach = %d, want 204", code)
	}

	sessions := getSessions(t, ts, adminToken)
	attached := sessions[aliceSession].AdditionalUsers
	if len(attached) != 1 || attached[0].UserID != string(bob.ID) || attached[0].UserName != "bob" {
		t.Fatalf("AdditionalUsers = %+v, want bob", attached)
	}

	if code, _ := sessionRequest(t, ts, adminToken, http.MethodDelete, "/Sessions/"+aliceSession+"/User/"+string(bob.ID), nil); code != http.StatusNoContent {
		t.Fatalf("detach = %d, want 204", code)
	}
	if got := getSessions(t, ts, adminToken)[aliceSession].AdditionalUsers; len(got) != 0 {
		t.Errorf("AdditionalUsers after detach = %+v, want empty", got)
	}
}

// sessionIDForDevice resolves the tracked session id of one device by asking
// GET /Sessions as an administrator.
func sessionIDForDevice(t *testing.T, ts *httptest.Server, adminToken, deviceID string) string {
	t.Helper()
	for id, s := range getSessions(t, ts, adminToken) {
		if s.DeviceID == deviceID {
			return id
		}
	}
	t.Fatalf("no session for device %q", deviceID)
	return ""
}

// getSessions reads GET /Sessions into a map keyed by session id.
func getSessions(t *testing.T, ts *httptest.Server, adminToken string) map[string]sessionInfoDto {
	t.Helper()
	code, body := sessionRequest(t, ts, adminToken, http.MethodGet, "/Sessions", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /Sessions = %d, want 200", code)
	}
	var list []sessionInfoDto
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decoding sessions: %v", err)
	}
	out := make(map[string]sessionInfoDto, len(list))
	for _, s := range list {
		out[s.ID] = s
	}
	return out
}

// sessionRequest issues a request with a token and answers status and body.
func sessionRequest(t *testing.T, ts *httptest.Server, token, method, path string, body map[string]string) (int, []byte) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshaling body: %v", err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, ts.URL+path, reader)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", `MediaBrowser Token="`+token+`"`)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading body: %v", err)
	}
	return resp.StatusCode, raw
}

// readSocketMessageOfType reads frames until one of the wanted type arrives,
// skipping the keep-alive handshake the connection starts with.
func readSocketMessageOfType(t *testing.T, conn *websocket.Conn, want string) wsOutbound {
	t.Helper()
	for i := 0; i < 10; i++ {
		frame := readSocketMessage(t, conn)
		if frame.MessageType == want {
			return frame
		}
	}
	t.Fatalf("no %s frame arrived", want)
	return wsOutbound{}
}

// decodeFrameData decodes a frame's Data member as a map.
func decodeFrameData(t *testing.T, frame wsOutbound) map[string]any {
	t.Helper()
	raw, err := json.Marshal(frame.Data)
	if err != nil {
		t.Fatalf("re-marshaling frame data: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decoding frame data: %v", err)
	}
	return out
}

// assertFrameData checks the frame's top-level members and its Arguments.
func assertFrameData(t *testing.T, frame wsOutbound, want map[string]any, wantArgs map[string]any) {
	t.Helper()
	data := decodeFrameData(t, frame)
	for k, v := range want {
		if data[k] != v {
			t.Errorf("frame %s = %v, want %v", k, data[k], v)
		}
	}
	args, ok := data["Arguments"].(map[string]any)
	if !ok {
		t.Fatalf("frame Arguments = %v, want an object", data["Arguments"])
	}
	if len(args) != len(wantArgs) {
		t.Errorf("frame Arguments = %v, want %v", args, wantArgs)
	}
	for k, v := range wantArgs {
		if args[k] != v {
			t.Errorf("frame Arguments.%s = %v, want %v", k, args[k], v)
		}
	}
}
