package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// ensureSearchKeys fills the stored folded keys of rows written before they
// existed (migration 0067). The fold is a Go function, so SQL cannot compute
// it: the columns are added empty and filled here, once, at startup, in one
// transaction — a process killed half-way leaves them empty and the next start
// picks them up again, so the catalog is never left searchable-by-accident.
//
// It is a no-op on a store whose rows were all written by the current code,
// where the existence checks below answer false and cost one scan of a
// single small column.
func (s *Store) ensureSearchKeys(ctx context.Context) error {
	// The fill is recorded, not inferred: a name made only of punctuation
	// folds to an empty key, so "no row has an empty key" is never true and
	// asking it would re-walk the catalog on every start (migration 0069).
	var done string
	err := s.ex.QueryRowContext(ctx, `SELECT value FROM store_state WHERE key = ?`, searchKeysFilledKey).Scan(&done)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("sqlite: reading the search-key state: %w", err)
	}
	var needItems, needNames bool
	if err := s.ex.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM items WHERE name_key = '' AND name <> '')`).Scan(&needItems); err != nil {
		return fmt.Errorf("sqlite: checking item search keys: %w", err)
	}
	if err := s.ex.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM named_items WHERE search_key = '' AND name <> '')`).Scan(&needNames); err != nil {
		return fmt.Errorf("sqlite: checking name search keys: %w", err)
	}
	return s.withTx(ctx, func(ex dbtx) error {
		if needItems {
			if err := fillItemSearchKeys(ctx, ex); err != nil {
				return err
			}
		}
		if needNames {
			if err := fillNamedSearchKeys(ctx, ex); err != nil {
				return err
			}
		}
		// recorded inside the same transaction as the rows it describes: a
		// process killed before the commit leaves no marker and the next
		// start fills again
		if _, err := ex.ExecContext(ctx,
			`INSERT INTO store_state (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
			searchKeysFilledKey, time.Now().UTC().Format(time.RFC3339)); err != nil {
			return fmt.Errorf("sqlite: recording the search-key fill: %w", err)
		}
		return nil
	})
}

// searchKeysFilledKey is the store_state row that says the folded search keys
// of this database have been filled (migration 0069).
const searchKeysFilledKey = "search_keys_filled"

// fillItemSearchKeys rewrites name_key and original_title_key of every item
// that has none.
func fillItemSearchKeys(ctx context.Context, ex dbtx) error {
	rows, err := ex.QueryContext(ctx, `SELECT id, name, COALESCE(original_title, '') FROM items WHERE name_key = '' AND name <> ''`)
	if err != nil {
		return fmt.Errorf("sqlite: reading items for search keys: %w", err)
	}
	type row struct {
		id       storage.ItemID
		nameKey  string
		titleKey string
	}
	var batch []row
	for rows.Next() {
		var id, name, title string
		if err := rows.Scan(&id, &name, &title); err != nil {
			rows.Close()
			return fmt.Errorf("sqlite: reading items for search keys: %w", err)
		}
		batch = append(batch, row{id: storage.ItemID(id), nameKey: storage.SearchKey(name), titleKey: storage.SearchKey(title)})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("sqlite: reading items for search keys: %w", err)
	}
	rows.Close()
	for _, r := range batch {
		if _, err := ex.ExecContext(ctx, `UPDATE items SET name_key = ?, original_title_key = ? WHERE id = ?`,
			r.nameKey, r.titleKey, string(r.id)); err != nil {
			return fmt.Errorf("sqlite: writing item search keys: %w", err)
		}
	}
	return nil
}

// fillNamedSearchKeys rewrites search_key of every name that has none.
func fillNamedSearchKeys(ctx context.Context, ex dbtx) error {
	rows, err := ex.QueryContext(ctx, `SELECT id, name FROM named_items WHERE search_key = '' AND name <> ''`)
	if err != nil {
		return fmt.Errorf("sqlite: reading names for search keys: %w", err)
	}
	type row struct{ id, key string }
	var batch []row
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return fmt.Errorf("sqlite: reading names for search keys: %w", err)
		}
		batch = append(batch, row{id: id, key: storage.SearchKey(name)})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("sqlite: reading names for search keys: %w", err)
	}
	rows.Close()
	for _, r := range batch {
		if _, err := ex.ExecContext(ctx, `UPDATE named_items SET search_key = ? WHERE id = ?`, r.key, r.id); err != nil {
			return fmt.Errorf("sqlite: writing name search keys: %w", err)
		}
	}
	return nil
}
