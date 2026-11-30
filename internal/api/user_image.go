// user_image.go implements an account's profile picture: GET/HEAD /UserImage
// (anonymous, a client draws it from an <img src>), POST/DELETE /UserImage, and
// the legacy /Users/{userId}/Images/{imageType} family jellyfin-web still calls
// from its own profile page (docs/contract/specs/user-image.md).
//
// The picture is a file on disk plus a row in user_images (storage.UserImage),
// the same pointer-not-payload split item and person pictures use. Its tag is
// written fresh on every upload, even of identical bytes: measured on the
// reference server, three uploads of one PNG produced three different tags, and
// a client that re-uploads a picture has to see the new one.
package api

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gen2brain/webp"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// userImageDirName is the directory under the configured data directory that
// holds uploaded profile pictures, one file per account.
const userImageDirName = "user-images"

// userImagePath is where an account's picture lives. The extension follows the
// upload's Content-Type; an upload of a different type overwrites the same base
// name with the new extension (the reference server leaves the old file behind
// instead — a difference with no wire effect, since only the row's Path is ever
// read).
func (s *Server) userImagePath(userID storage.UserID, ext string) string {
	return filepath.Join(s.cfg.DataDir, userImageDirName, string(userID)+ext)
}

// handleUserImage serves GET and HEAD /UserImage and the legacy
// /Users/{userId}/Images/{imageType}[/{imageIndex}] forms. The route is
// anonymous: without a credential a userId is required (400, a bare JSON string
// message), and any userId is accepted — a user picture has no visibility rule
// on the reference server either (user.image.R2).
func (s *Server) handleUserImage(w http.ResponseWriter, r *http.Request) {
	rawID := r.PathValue("userId")
	if rawID == "" {
		rawID = caseInsensitiveQuery(r).Get("userid")
	}
	if rawID == "" {
		ac, ok := AuthFromContext(r.Context())
		if !ok || ac == nil || !ac.Authenticated || ac.IsAPIKey {
			// user.image.R2: the reference answers this one with a quoted string,
			// not a problem document.
			writeJSON(w, http.StatusBadRequest, "UserId is required if unauthenticated")
			return
		}
		rawID = string(ac.User.ID)
	}

	id, ok := parseUserGUID(rawID)
	if !ok {
		writeInvalidID(w, "userId", rawID)
		return
	}

	img, found, err := s.store.GetUserImage(r.Context(), id)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if !found || img.Path == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	file, err := os.Open(img.Path)
	if err != nil {
		// A row whose file is gone is answered as "no picture" rather than a
		// 500: an out-of-band delete costs a placeholder, not a broken page.
		w.WriteHeader(http.StatusNotFound)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	// user.image.R3: a request that names a tag is cacheable forever, with that
	// tag as the ETag — http.ServeContent then answers a matching If-None-Match
	// with 304, which is what the reference does (quoted or not).
	if tag := caseInsensitiveQuery(r).Get("tag"); tag != "" {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("ETag", quoteETag(tag))
	} else {
		w.Header().Set("Cache-Control", "public")
	}

	// user.image.R4: a known requested format the stored file is not already in
	// is re-encoded; an unknown one is ignored and the stored bytes served.
	storedType := contentTypeForPath(img.Path)
	if want := formatOfQuery(caseInsensitiveQuery(r).Get("format")); want != "" && want != storedType {
		if data, encodedType, ok := reencodeUserImage(file, want); ok {
			w.Header().Set("Content-Type", encodedType)
			http.ServeContent(w, r, "", info.ModTime(), bytes.NewReader(data))
			return
		}
	}

	w.Header().Set("Content-Type", storedType)
	http.ServeContent(w, r, "", info.ModTime(), file)
}

// handleUserImageUpload serves POST /UserImage and the legacy
// /Users/{userId}/Images/{imageType}[/{imageIndex}] forms. The body is the
// picture base64-encoded, with its own type in Content-Type (user.image.R6).
func (s *Server) handleUserImageUpload(w http.ResponseWriter, r *http.Request) {
	target, ok := s.userImageTarget(w, r, "update")
	if !ok {
		return
	}

	contentType := r.Header.Get("Content-Type")
	ext, known := userImageExtension(contentType)
	if !known {
		writeJSON(w, http.StatusBadRequest, "Incorrect ContentType.")
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(body)))
	if err != nil {
		// The reference fails a body that is not base64 hard (500), rather than
		// treating it as raw bytes.
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	path := s.userImagePath(target.ID, ext)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	width, height := imageDimensions(data)
	if err := s.store.UpsertUserImage(r.Context(), storage.UserImage{
		UserID: target.ID,
		Path:   path,
		Tag:    randomID(),
		Width:  width,
		Height: height,
		Size:   int64(len(data)),
	}); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleUserImageDelete serves DELETE /UserImage and the legacy forms. It is
// idempotent (204 with no picture) and 404 for an account that does not exist
// (user.image.R7).
func (s *Server) handleUserImageDelete(w http.ResponseWriter, r *http.Request) {
	target, ok := s.userImageTarget(w, r, "delete")
	if !ok {
		return
	}

	img, found, err := s.store.GetUserImage(r.Context(), target.ID)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if found && img.Path != "" {
		// A file that is already gone is not a reason to keep the row: the
		// route's answer is about the picture, not the file.
		_ = os.Remove(img.Path)
	}
	if err := s.store.DeleteUserImage(r.Context(), target.ID); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// userImageTarget resolves the account a write addresses and enforces who may
// write it (user.image.R8): an administrator may act on anyone, a
// non-administrator only on themselves and only while EnableUserPreferenceAccess
// is true. verb picks the reference's own refusal text.
func (s *Server) userImageTarget(w http.ResponseWriter, r *http.Request, verb string) (storage.User, bool) {
	ac, _ := AuthFromContext(r.Context())
	rawID := r.PathValue("userId")
	if rawID == "" {
		rawID = caseInsensitiveQuery(r).Get("userid")
	}

	targetID := ac.User.ID
	if rawID != "" {
		id, ok := parseUserGUID(rawID)
		if !ok {
			writeInvalidID(w, "userId", rawID)
			return storage.User{}, false
		}
		targetID = id
	}

	target, err := s.store.GetUser(r.Context(), targetID)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return storage.User{}, false
	}

	if target.ID != ac.User.ID && !ac.User.IsAdministrator {
		w.WriteHeader(http.StatusForbidden)
		return storage.User{}, false
	}
	if !ac.User.IsAdministrator && !storedUserPolicy(target).EnableUserPreferenceAccess {
		writeJSON(w, http.StatusForbidden, "User is not allowed to "+verb+" the image.")
		return storage.User{}, false
	}
	return target, true
}

// userImageExtension maps an upload's Content-Type to the file extension the
// picture is stored under, and reports whether the type is one the reference
// accepts at all (user.image.R6).
func userImageExtension(contentType string) (string, bool) {
	mediaType, _, _ := strings.Cut(contentType, ";")
	mediaType = strings.TrimSpace(strings.ToLower(mediaType))
	if !strings.HasPrefix(mediaType, "image/") {
		return "", false
	}
	switch mediaType {
	case "image/png":
		return ".png", true
	case "image/jpeg", "image/jpg":
		return ".jpg", true
	case "image/webp":
		return ".webp", true
	case "image/gif":
		return ".gif", true
	case "image/bmp":
		return ".bmp", true
	case "image/svg+xml":
		return ".svg", true
	}
	return "", false
}

// contentTypeForPath is the content type a stored picture is served with.
func contentTypeForPath(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".bmp":
		return "image/bmp"
	}
	return "application/octet-stream"
}

// formatOfQuery maps a ?format= value to the format name an encode step
// understands, or "" when the value is not one this route honors (user.image.R4
// — an unknown value is ignored, not refused).
func formatOfQuery(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "jpg", "jpeg":
		return "image/jpeg"
	case "png":
		return "image/png"
	case "webp":
		return "image/webp"
	case "gif":
		return "image/gif"
	}
	return ""
}

// reencodeUserImage decodes the stored picture and encodes it in want. It
// reports false when the picture cannot be decoded (the caller then serves the
// stored bytes, which is what the reference effectively does for a file it
// cannot process).
func reencodeUserImage(file io.ReadSeeker, want string) ([]byte, string, bool) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, "", false
	}
	src, _, err := image.Decode(file)
	if err != nil {
		return nil, "", false
	}
	var buf bytes.Buffer
	switch want {
	case "image/png":
		err = png.Encode(&buf, src)
	case "image/webp":
		err = webp.Encode(&buf, src, webp.Options{Quality: 90, Method: 4})
	case "image/gif":
		err = gif.Encode(&buf, src, nil)
	default:
		err = jpeg.Encode(&buf, src, &jpeg.Options{Quality: 90})
	}
	if err != nil {
		return nil, "", false
	}
	return buf.Bytes(), want, true
}

// quoteETag writes a tag as an HTTP entity tag. A tag already quoted is left
// alone, so the header is never double-quoted.
func quoteETag(tag string) string {
	if strings.HasPrefix(tag, "\"") {
		return tag
	}
	return fmt.Sprintf("%q", tag)
}
