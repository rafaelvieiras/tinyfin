package sqlite

import (
	"context"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// An account with no picture is (zero, false, nil) — the caller has to be able to
// tell "no avatar" from "no such account".
func TestUserImageMissing(t *testing.T) {
	st := openTestStore(t)
	img, ok, err := st.GetUserImage(context.Background(), "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("GetUserImage: %v", err)
	}
	if ok {
		t.Errorf("GetUserImage reported a picture for an account that has none: %+v", img)
	}
}

// The row round-trips as written, and a second write replaces it (one picture
// per account, so user_id is the whole identity).
func TestUserImageUpsertReplaces(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	id := storage.UserID("0123456789abcdef0123456789abcdef")

	first := storage.UserImage{UserID: id, Path: "/data/user-images/a.png", Tag: "11111111111111111111111111111111", Width: 12, Height: 12, Size: 80}
	if err := st.UpsertUserImage(ctx, first); err != nil {
		t.Fatalf("UpsertUserImage: %v", err)
	}
	got, ok, err := st.GetUserImage(ctx, id)
	if err != nil || !ok {
		t.Fatalf("GetUserImage: %v, found=%v", err, ok)
	}
	if got != first {
		t.Errorf("GetUserImage = %+v, want %+v", got, first)
	}

	second := storage.UserImage{UserID: id, Path: "/data/user-images/a.jpg", Tag: "22222222222222222222222222222222", Width: 16, Height: 16, Size: 200}
	if err := st.UpsertUserImage(ctx, second); err != nil {
		t.Fatalf("UpsertUserImage (second): %v", err)
	}
	got, ok, err = st.GetUserImage(ctx, id)
	if err != nil || !ok {
		t.Fatalf("GetUserImage after replace: %v, found=%v", err, ok)
	}
	if got != second {
		t.Errorf("GetUserImage = %+v, want the second picture %+v", got, second)
	}
}

// Deleting is idempotent: a picture that is not there is not an error.
func TestUserImageDeleteIsIdempotent(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	id := storage.UserID("0123456789abcdef0123456789abcdef")

	if err := st.UpsertUserImage(ctx, storage.UserImage{UserID: id, Path: "/data/user-images/a.png", Tag: "11111111111111111111111111111111"}); err != nil {
		t.Fatalf("UpsertUserImage: %v", err)
	}
	if err := st.DeleteUserImage(ctx, id); err != nil {
		t.Fatalf("DeleteUserImage: %v", err)
	}
	if _, ok, err := st.GetUserImage(ctx, id); err != nil || ok {
		t.Errorf("GetUserImage after delete: found=%v err=%v", ok, err)
	}
	if err := st.DeleteUserImage(ctx, id); err != nil {
		t.Errorf("second DeleteUserImage: %v", err)
	}
}
