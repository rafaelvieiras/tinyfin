package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
)

// newUserImageTestServer is newTestServer with a real data directory, which an
// upload needs (the picture is a file beside the database, not a row).
func newUserImageTestServer(t *testing.T) (*httptest.Server, *sqlite.Store) {
	t.Helper()
	st, err := sqlite.New(filepath.Join(t.TempDir(), "tinyfin.db"))
	if err != nil {
		t.Fatalf("sqlite.New: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	dataDir := t.TempDir()
	srv := startTestServer(t, st, Config{ServerName: "TestServer", DataDir: dataDir})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, st
}

// pngBytes is a solid 12x12 PNG, the picture most tests upload.
func pngBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 12, 12))
	for x := 0; x < 12; x++ {
		for y := 0; y < 12; y++ {
			img.Set(x, y, color.RGBA{R: 10, G: 120, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

// uploadUserImage posts a base64 picture to path with the given content type,
// under token, and returns the response.
func uploadUserImage(t *testing.T, url, path, token, contentType string, data []byte) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url+path, strings.NewReader(base64.StdEncoding.EncodeToString(data)))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", contentType)
	if token != "" {
		req.Header.Set("Authorization", `MediaBrowser Token="`+token+`"`)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// doUserImageReq issues a request with a token and returns the response.
func doUserImageReq(t *testing.T, method, url, token string, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", `MediaBrowser Token="`+token+`"`)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// testLoginToken signs a user in on a given device and answers the token.
func testLoginToken(t *testing.T, ts *httptest.Server, name, pw, deviceID string) string {
	t.Helper()
	code, res := loginAs(t, ts.URL, name, pw, deviceID)
	if code != http.StatusOK {
		t.Fatalf("login %q status = %d, want 200", name, code)
	}
	if res.AccessToken == "" {
		t.Fatalf("login %q returned no token", name)
	}
	return res.AccessToken
}

func TestUserImageUploadServeDelete(t *testing.T) {
	ts, st := newUserImageTestServer(t)
	admin := createTestAdminUser(t, st, "admin", "admin-pass")
	token := testLoginToken(t, ts, admin.Name, "admin-pass", "dev-admin")
	target := createTestUser(t, st, "bob", "bob-pass")

	png := pngBytes(t)
	if resp := uploadUserImage(t, ts.URL, "/UserImage?userId="+string(target.ID), token, "image/png", png); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("upload status = %d, want 204", resp.StatusCode)
	}

	// The user object advertises the picture, with a 32-hex tag (user.image.R1).
	userResp := doUserImageReq(t, http.MethodGet, ts.URL+"/Users/"+string(target.ID), token, nil)
	var user userDto
	if err := json.NewDecoder(userResp.Body).Decode(&user); err != nil {
		t.Fatalf("decoding user: %v", err)
	}
	if user.PrimaryImageTag == nil || len(*user.PrimaryImageTag) != 32 {
		t.Fatalf("PrimaryImageTag = %v, want 32 hex digits", user.PrimaryImageTag)
	}

	// Anonymous read, byte for byte (user.image.R2, R5).
	imgResp := doUserImageReq(t, http.MethodGet, ts.URL+"/UserImage?userId="+string(target.ID), "", nil)
	if imgResp.StatusCode != http.StatusOK {
		t.Fatalf("image status = %d, want 200", imgResp.StatusCode)
	}
	if ct := imgResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		t.Errorf("Content-Type = %q, want image/png", ct)
	}
	if cc := imgResp.Header.Get("Cache-Control"); cc != "public" {
		t.Errorf("Cache-Control = %q, want public", cc)
	}
	served, err := io.ReadAll(imgResp.Body)
	if err != nil {
		t.Fatalf("reading image: %v", err)
	}
	if !bytes.Equal(served, png) {
		t.Errorf("served %d bytes, want the uploaded %d", len(served), len(png))
	}

	// HEAD answers the same headers with no body.
	headResp := doUserImageReq(t, http.MethodHead, ts.URL+"/UserImage?userId="+string(target.ID), "", nil)
	if headResp.StatusCode != http.StatusOK {
		t.Fatalf("HEAD status = %d, want 200", headResp.StatusCode)
	}

	// Delete is idempotent and takes the tag with it (user.image.R7).
	if resp := doUserImageReq(t, http.MethodDelete, ts.URL+"/UserImage?userId="+string(target.ID), token, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", resp.StatusCode)
	}
	if resp := doUserImageReq(t, http.MethodGet, ts.URL+"/UserImage?userId="+string(target.ID), "", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("image after delete = %d, want 404", resp.StatusCode)
	}
	userResp = doUserImageReq(t, http.MethodGet, ts.URL+"/Users/"+string(target.ID), token, nil)
	var afterDelete userDto
	if err := json.NewDecoder(userResp.Body).Decode(&afterDelete); err != nil {
		t.Fatalf("decoding user: %v", err)
	}
	if afterDelete.PrimaryImageTag != nil {
		t.Errorf("PrimaryImageTag = %v after delete, want absent", *afterDelete.PrimaryImageTag)
	}
	if resp := doUserImageReq(t, http.MethodDelete, ts.URL+"/UserImage?userId="+string(target.ID), token, nil); resp.StatusCode != http.StatusNoContent {
		t.Errorf("second delete = %d, want 204", resp.StatusCode)
	}
}

func TestUserImageTagChangesOnEveryUpload(t *testing.T) {
	ts, st := newUserImageTestServer(t)
	admin := createTestAdminUser(t, st, "admin", "admin-pass")
	token := testLoginToken(t, ts, admin.Name, "admin-pass", "dev-admin")
	target := createTestUser(t, st, "bob", "bob-pass")
	png := pngBytes(t)

	tags := make([]string, 0, 2)
	for i := 0; i < 2; i++ {
		if resp := uploadUserImage(t, ts.URL, "/UserImage?userId="+string(target.ID), token, "image/png", png); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("upload %d status = %d, want 204", i, resp.StatusCode)
		}
		resp := doUserImageReq(t, http.MethodGet, ts.URL+"/Users/"+string(target.ID), token, nil)
		var user userDto
		if err := json.NewDecoder(resp.Body).Decode(&user); err != nil {
			t.Fatalf("decoding user: %v", err)
		}
		if user.PrimaryImageTag == nil {
			t.Fatal("PrimaryImageTag absent after upload")
		}
		tags = append(tags, *user.PrimaryImageTag)
	}
	if tags[0] == tags[1] {
		t.Errorf("tag did not change between two identical uploads: %q", tags[0])
	}
}

func TestUserImageCacheHeaders(t *testing.T) {
	ts, st := newUserImageTestServer(t)
	admin := createTestAdminUser(t, st, "admin", "admin-pass")
	token := testLoginToken(t, ts, admin.Name, "admin-pass", "dev-admin")
	if resp := uploadUserImage(t, ts.URL, "/UserImage", token, "image/png", pngBytes(t)); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("upload status = %d, want 204", resp.StatusCode)
	}

	resp := doUserImageReq(t, http.MethodGet, ts.URL+"/Users/"+string(admin.ID), token, nil)
	var user userDto
	if err := json.NewDecoder(resp.Body).Decode(&user); err != nil {
		t.Fatalf("decoding user: %v", err)
	}
	tag := *user.PrimaryImageTag

	imgResp := doUserImageReq(t, http.MethodGet, ts.URL+"/UserImage?userId="+string(admin.ID)+"&tag="+tag, "", nil)
	if cc := imgResp.Header.Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Errorf("Cache-Control = %q, want the immutable one", cc)
	}
	if et := imgResp.Header.Get("ETag"); et != `"`+tag+`"` {
		t.Errorf("ETag = %q, want %q", et, `"`+tag+`"`)
	}

	// A matching If-None-Match is not re-sent (user.image.R3).
	notModified := doUserImageReq(t, http.MethodGet, ts.URL+"/UserImage?userId="+string(admin.ID)+"&tag="+tag, "",
		map[string]string{"If-None-Match": `"` + tag + `"`})
	if notModified.StatusCode != http.StatusNotModified {
		t.Errorf("If-None-Match match = %d, want 304", notModified.StatusCode)
	}

	// A wrong tag is not checked against the picture.
	wrong := doUserImageReq(t, http.MethodGet, ts.URL+"/UserImage?userId="+string(admin.ID)+"&tag=0123456789abcdef0123456789abcdef", "", nil)
	if wrong.StatusCode != http.StatusOK {
		t.Errorf("wrong tag = %d, want 200", wrong.StatusCode)
	}
}

func TestUserImageFormatReencodes(t *testing.T) {
	ts, st := newUserImageTestServer(t)
	admin := createTestAdminUser(t, st, "admin", "admin-pass")
	token := testLoginToken(t, ts, admin.Name, "admin-pass", "dev-admin")
	if resp := uploadUserImage(t, ts.URL, "/UserImage", token, "image/png", pngBytes(t)); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("upload status = %d, want 204", resp.StatusCode)
	}

	jpgResp := doUserImageReq(t, http.MethodGet, ts.URL+"/UserImage?userId="+string(admin.ID)+"&format=jpg", "", nil)
	if ct := jpgResp.Header.Get("Content-Type"); ct != "image/jpeg" {
		t.Errorf("format=jpg Content-Type = %q, want image/jpeg", ct)
	}
	if _, _, err := image.Decode(jpgResp.Body); err != nil {
		t.Errorf("format=jpg body does not decode: %v", err)
	}

	// An unknown format is ignored, the stored PNG served unchanged.
	unknown := doUserImageReq(t, http.MethodGet, ts.URL+"/UserImage?userId="+string(admin.ID)+"&format=bogus", "", nil)
	if ct := unknown.Header.Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		t.Errorf("format=bogus Content-Type = %q, want image/png", ct)
	}
	body, err := io.ReadAll(unknown.Body)
	if err != nil {
		t.Fatalf("reading body: %v", err)
	}
	if _, _, err := image.Decode(bytes.NewReader(body)); err != nil {
		t.Errorf("format=bogus body does not decode: %v", err)
	}
}

func TestUserImageUploadValidation(t *testing.T) {
	ts, st := newUserImageTestServer(t)
	admin := createTestAdminUser(t, st, "admin", "admin-pass")
	token := testLoginToken(t, ts, admin.Name, "admin-pass", "dev-admin")
	target := createTestUser(t, st, "bob", "bob-pass")
	png := pngBytes(t)

	// user.image.R6: a body that is not an image is refused with the
	// reference's own message.
	resp := uploadUserImage(t, ts.URL, "/UserImage?userId="+string(target.ID), token, "text/plain", png)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("text/plain status = %d, want 400", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if got := strings.TrimSpace(string(body)); got != `"Incorrect ContentType."` {
		t.Errorf("body = %s, want the reference's message", got)
	}

	// Parameters are accepted.
	if resp := uploadUserImage(t, ts.URL, "/UserImage?userId="+string(target.ID), token, "image/png; charset=utf-8", png); resp.StatusCode != http.StatusNoContent {
		t.Errorf("content type with parameters = %d, want 204", resp.StatusCode)
	}

	// A body that is not base64 fails hard.
	badReq, err := http.NewRequest(http.MethodPost, ts.URL+"/UserImage?userId="+string(target.ID), strings.NewReader("not-base64!!"))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	badReq.Header.Set("Content-Type", "image/png")
	badReq.Header.Set("Authorization", `MediaBrowser Token="`+token+`"`)
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatalf("POST bad base64: %v", err)
	}
	defer badResp.Body.Close()
	if badResp.StatusCode != http.StatusInternalServerError {
		t.Errorf("bad base64 status = %d, want 500", badResp.StatusCode)
	}

	// An account with no picture and no user id, unauthenticated (R2).
	anon := doUserImageReq(t, http.MethodGet, ts.URL+"/UserImage", "", nil)
	if anon.StatusCode != http.StatusBadRequest {
		t.Errorf("anonymous with no userId = %d, want 400", anon.StatusCode)
	}
	// An unknown user is a 404.
	if resp := doUserImageReq(t, http.MethodGet, ts.URL+"/UserImage?userId=00000000000000000000000000000001", "", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown user = %d, want 404", resp.StatusCode)
	}
}

func TestUserImagePermissions(t *testing.T) {
	ts, st := newUserImageTestServer(t)
	admin := createTestAdminUser(t, st, "admin", "admin-pass")
	adminToken := testLoginToken(t, ts, admin.Name, "admin-pass", "dev-admin")
	alice := createTestUser(t, st, "alice", "alice-pass")
	aliceToken := testLoginToken(t, ts, alice.Name, "alice-pass", "dev-alice")
	png := pngBytes(t)

	// user.image.R8: a plain user may not write somebody else's picture.
	if resp := uploadUserImage(t, ts.URL, "/UserImage?userId="+string(admin.ID), aliceToken, "image/png", png); resp.StatusCode != http.StatusForbidden {
		t.Errorf("another user's picture = %d, want 403", resp.StatusCode)
	}
	// Their own is fine.
	if resp := uploadUserImage(t, ts.URL, "/UserImage", aliceToken, "image/png", png); resp.StatusCode != http.StatusNoContent {
		t.Errorf("own picture = %d, want 204", resp.StatusCode)
	}
	// An administrator may write anyone's.
	if resp := uploadUserImage(t, ts.URL, "/UserImage?userId="+string(alice.ID), adminToken, "image/png", png); resp.StatusCode != http.StatusNoContent {
		t.Errorf("admin writing another's = %d, want 204", resp.StatusCode)
	}

	// Without EnableUserPreferenceAccess the user cannot write their own
	// picture either, and the refusal is the reference's own message.
	setPolicy(t, st, alice.ID, func(p *userPolicyDto) { p.EnableUserPreferenceAccess = false })
	resp := uploadUserImage(t, ts.URL, "/UserImage", aliceToken, "image/png", png)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("own picture without preference access = %d, want 403", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "not allowed to update the image") {
		t.Errorf("body = %s, want the reference's refusal message", body)
	}
}

func TestUserImageLegacyRoutes(t *testing.T) {
	ts, st := newUserImageTestServer(t)
	admin := createTestAdminUser(t, st, "admin", "admin-pass")
	token := testLoginToken(t, ts, admin.Name, "admin-pass", "dev-admin")
	target := createTestUser(t, st, "bob", "bob-pass")
	path := "/Users/" + string(target.ID) + "/Images/Primary"

	// user.image.R9: the legacy upload is the same write.
	var jpg bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for x := 0; x < 16; x++ {
		for y := 0; y < 16; y++ {
			img.Set(x, y, color.RGBA{R: 200, G: 40, B: 10, A: 255})
		}
	}
	if err := jpeg.Encode(&jpg, img, nil); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	if resp := uploadUserImage(t, ts.URL, path, token, "image/jpeg", jpg.Bytes()); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("legacy upload status = %d, want 204", resp.StatusCode)
	}

	// And the legacy read serves it, anonymously.
	legacy := doUserImageReq(t, http.MethodGet, ts.URL+path, "", nil)
	if legacy.StatusCode != http.StatusOK {
		t.Fatalf("legacy read status = %d, want 200", legacy.StatusCode)
	}
	cfg, _, err := image.DecodeConfig(legacy.Body)
	if err != nil {
		t.Fatalf("decoding legacy image: %v", err)
	}
	if cfg.Width != 16 || cfg.Height != 16 {
		t.Errorf("legacy image = %dx%d, want 16x16", cfg.Width, cfg.Height)
	}

	// The indexed spelling addresses the same picture.
	indexed := doUserImageReq(t, http.MethodGet, ts.URL+path+"/0", "", nil)
	if indexed.StatusCode != http.StatusOK {
		t.Errorf("indexed legacy read = %d, want 200", indexed.StatusCode)
	}

	// The legacy delete removes it.
	if resp := doUserImageReq(t, http.MethodDelete, ts.URL+path, token, nil); resp.StatusCode != http.StatusNoContent {
		t.Errorf("legacy delete = %d, want 204", resp.StatusCode)
	}
	if resp := doUserImageReq(t, http.MethodGet, ts.URL+"/UserImage?userId="+string(target.ID), "", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("image after legacy delete = %d, want 404", resp.StatusCode)
	}
}
