package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

const mediaSegmentColumns = `id, item_id, type, start_ticks, end_ticks, provider`

func scanMediaSegment(rs rowScanner) (storage.MediaSegment, error) {
	var m storage.MediaSegment
	if err := rs.Scan(&m.ID, &m.ItemID, &m.Type, &m.StartTicks, &m.EndTicks, &m.Provider); err != nil {
		return storage.MediaSegment{}, err
	}
	return m, nil
}

func (s *Store) listMediaSegments(ctx context.Context, itemID storage.ItemID, provider string) ([]storage.MediaSegment, error) {
	query := `SELECT ` + mediaSegmentColumns + ` FROM media_segments WHERE item_id = ?`
	args := []any{string(itemID)}
	if provider != "" {
		query += ` AND provider = ?`
		args = append(args, provider)
	}
	query += ` ORDER BY start_ticks ASC, id ASC`
	rows, err := s.ex.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: listing media segments: %w", err)
	}
	defer rows.Close()
	out := []storage.MediaSegment{}
	for rows.Next() {
		m, err := scanMediaSegment(rows)
		if err != nil {
			return nil, fmt.Errorf("sqlite: scanning media segment: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) ListMediaSegments(ctx context.Context, itemID storage.ItemID) ([]storage.MediaSegment, error) {
	return s.listMediaSegments(ctx, itemID, "")
}

func (s *Store) ListMediaSegmentsForProvider(ctx context.Context, itemID storage.ItemID, provider string) ([]storage.MediaSegment, error) {
	return s.listMediaSegments(ctx, itemID, provider)
}

func (s *Store) ReplaceMediaSegments(ctx context.Context, itemID storage.ItemID, provider string, segments []storage.MediaSegment) error {
	return s.withTx(ctx, func(tx dbtx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM media_segments WHERE item_id = ? AND provider = ?`, string(itemID), provider); err != nil {
			return fmt.Errorf("sqlite: deleting media segments: %w", err)
		}
		for _, m := range segments {
			if m.ID == "" {
				m.ID = newID()
			}
			m.ItemID = itemID
			src := m.Provider
			if src == "" {
				src = provider
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO media_segments (id, item_id, type, start_ticks, end_ticks, provider) VALUES (?, ?, ?, ?, ?, ?)`,
				m.ID, string(itemID), int(m.Type), m.StartTicks, m.EndTicks, src); err != nil {
				return fmt.Errorf("sqlite: inserting media segment: %w", err)
			}
		}
		return nil
	})
}

func (s *Store) ItemHasMediaSegments(ctx context.Context, itemID storage.ItemID) (bool, error) {
	var one int
	err := s.ex.QueryRowContext(ctx, `SELECT 1 FROM media_segments WHERE item_id = ? LIMIT 1`, string(itemID)).Scan(&one)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("sqlite: checking media segments: %w", err)
	}
	return true, nil
}
