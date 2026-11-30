package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// GetUserImage answers UserImageStore.GetUserImage. An account with no picture
// is (zero, false, nil) — not an error — so the caller can tell "no avatar" from
// "no such account".
func (s *Store) GetUserImage(ctx context.Context, userID storage.UserID) (storage.UserImage, bool, error) {
	const query = `SELECT user_id, path, tag, width, height, size FROM user_images WHERE user_id = ?`

	var img storage.UserImage
	var id string
	err := s.ex.QueryRowContext(ctx, query, string(userID)).
		Scan(&id, &img.Path, &img.Tag, &img.Width, &img.Height, &img.Size)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return storage.UserImage{}, false, nil
		}
		return storage.UserImage{}, false, fmt.Errorf("sqlite: querying image of user %q: %w", userID, err)
	}
	img.UserID = storage.UserID(id)
	return img, true, nil
}

// UpsertUserImage answers UserImageStore.UpsertUserImage: the whole row, which
// is what an upload writes.
func (s *Store) UpsertUserImage(ctx context.Context, img storage.UserImage) error {
	const query = `INSERT INTO user_images (user_id, path, tag, width, height, size) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET
			path=excluded.path, tag=excluded.tag, width=excluded.width,
			height=excluded.height, size=excluded.size`
	if _, err := s.exec(ctx, query, string(img.UserID), img.Path, img.Tag, img.Width, img.Height, img.Size); err != nil {
		return fmt.Errorf("sqlite: upserting image of user %q: %w", img.UserID, err)
	}
	return nil
}

// DeleteUserImage answers UserImageStore.DeleteUserImage. Deleting a row that is
// not there is a no-op, not an error: the route is idempotent.
func (s *Store) DeleteUserImage(ctx context.Context, userID storage.UserID) error {
	if _, err := s.exec(ctx, `DELETE FROM user_images WHERE user_id = ?`, string(userID)); err != nil {
		return fmt.Errorf("sqlite: deleting image of user %q: %w", userID, err)
	}
	return nil
}
