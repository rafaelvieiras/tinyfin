package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

const installedPluginColumns = `id, name, version, developer, description, category, image_url,
	repository, repository_url, changelog, executable_path, checksum, enabled, installed_at, updated_at`

func scanInstalledPlugin(rs rowScanner) (storage.InstalledPlugin, error) {
	var (
		p       storage.InstalledPlugin
		enabled int
	)
	if err := rs.Scan(&p.ID, &p.Name, &p.Version, &p.Developer, &p.Description, &p.Category,
		&p.ImageURL, &p.Repository, &p.RepositoryURL, &p.Changelog, &p.ExecutablePath,
		&p.Checksum, &enabled, &p.InstalledAt, &p.UpdatedAt); err != nil {
		return storage.InstalledPlugin{}, err
	}
	p.Enabled = enabled != 0
	return p, nil
}

func (s *Store) ListInstalledPlugins(ctx context.Context) ([]storage.InstalledPlugin, error) {
	rows, err := s.ex.QueryContext(ctx, `SELECT `+installedPluginColumns+` FROM installed_plugins ORDER BY id ASC`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: listing installed plugins: %w", err)
	}
	defer rows.Close()
	var out []storage.InstalledPlugin
	for rows.Next() {
		p, err := scanInstalledPlugin(rows)
		if err != nil {
			return nil, fmt.Errorf("sqlite: scanning installed plugin: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out == nil {
		out = []storage.InstalledPlugin{}
	}
	return out, nil
}

func (s *Store) GetInstalledPlugin(ctx context.Context, id string) (storage.InstalledPlugin, bool, error) {
	row := s.ex.QueryRowContext(ctx, `SELECT `+installedPluginColumns+` FROM installed_plugins WHERE id = ?`, id)
	p, err := scanInstalledPlugin(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return storage.InstalledPlugin{}, false, nil
		}
		return storage.InstalledPlugin{}, false, fmt.Errorf("sqlite: getting installed plugin %q: %w", id, err)
	}
	return p, true, nil
}

func (s *Store) UpsertInstalledPlugin(ctx context.Context, p storage.InstalledPlugin) error {
	enabled := 0
	if p.Enabled {
		enabled = 1
	}
	now := p.InstalledAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	updated := p.UpdatedAt
	if updated.IsZero() {
		updated = now
	}
	if _, err := s.exec(ctx, `INSERT INTO installed_plugins
		(id, name, version, developer, description, category, image_url, repository, repository_url,
		 changelog, executable_path, checksum, enabled, installed_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name, version = excluded.version, developer = excluded.developer,
			description = excluded.description, category = excluded.category, image_url = excluded.image_url,
			repository = excluded.repository, repository_url = excluded.repository_url,
			changelog = excluded.changelog, executable_path = excluded.executable_path,
			checksum = excluded.checksum, enabled = excluded.enabled,
			installed_at = excluded.installed_at, updated_at = excluded.updated_at`,
		p.ID, p.Name, p.Version, p.Developer, p.Description, p.Category, p.ImageURL,
		p.Repository, p.RepositoryURL, p.Changelog, p.ExecutablePath, p.Checksum,
		enabled, now, updated); err != nil {
		return fmt.Errorf("sqlite: upserting installed plugin %q: %w", p.ID, err)
	}
	return nil
}

func (s *Store) DeleteInstalledPlugin(ctx context.Context, id string) error {
	res, err := s.exec(ctx, `DELETE FROM installed_plugins WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("sqlite: deleting installed plugin %q: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("sqlite: checking deleted installed plugin %q: %w", id, err)
	}
	if n == 0 {
		return fmt.Errorf("sqlite: installed plugin %q: %w", id, storage.ErrPluginNotFound)
	}
	return nil
}
