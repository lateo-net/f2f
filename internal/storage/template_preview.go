package storage

import (
	"database/sql"
	"errors"
)

// templatePreviewsSchema is migration 10. One row is the small picture of one theme.
// The stylesheet stays in templates. Shipped appearances are not given a preview.
const templatePreviewsSchema = `
CREATE TABLE IF NOT EXISTS template_previews (
	template_id TEXT PRIMARY KEY,
	color TEXT NOT NULL DEFAULT '',
	ink TEXT NOT NULL DEFAULT '',
	image TEXT NOT NULL DEFAULT '',
	width INTEGER NOT NULL DEFAULT 0,
	height INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);
`

// TemplatePreview is the stored swatch of one theme.
// Image is a JPEG data URL. Width and Height are that file's pixel size.
type TemplatePreview struct {
	Color  string
	Ink    string
	Image  string
	Width  int
	Height int
}

// ErrTemplateChanged reports that a preview builder used an older template
// version than the one currently stored.
var ErrTemplateChanged = errors.New("template version changed")

// SaveTemplatePreview stores the swatch of one theme, replacing an older one.
// It is retained for callers that already hold the current template; new
// builders use SaveTemplatePreviewVersion to reject stale work.
func (s *Store) SaveTemplatePreview(id string, p TemplatePreview) error {
	return s.saveTemplatePreview(id, -1, p)
}

// SaveTemplatePreviewVersion installs a swatch only if the template still has
// expectedVersion. The check and upsert share one transaction, so a concurrent
// save cannot be overwritten by an older CSS-derived preview.
func (s *Store) SaveTemplatePreviewVersion(id string, expectedVersion int64, p TemplatePreview) error {
	return s.saveTemplatePreview(id, expectedVersion, p)
}

// saveTemplatePreview implements the version check. A negative expected version
// means that the caller does not have a version stamp and uses the current row.
func (s *Store) saveTemplatePreview(id string, expectedVersion int64, p TemplatePreview) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var currentVersion int64
	if err := tx.QueryRow(`SELECT version FROM templates WHERE id = ?`, id).Scan(&currentVersion); err != nil {
		if err == sql.ErrNoRows {
			return sql.ErrNoRows
		}
		return err
	}
	if expectedVersion >= 0 && currentVersion != expectedVersion {
		return ErrTemplateChanged
	}
	if _, err := tx.Exec(`INSERT INTO template_previews
		(template_id, color, ink, image, width, height, created_at, template_version)
		VALUES (?, ?, ?, ?, ?, ?, strftime('%s','now'), ?)
		ON CONFLICT(template_id) DO UPDATE SET
			color=excluded.color, ink=excluded.ink, image=excluded.image,
			width=excluded.width, height=excluded.height, created_at=excluded.created_at,
			template_version=excluded.template_version`,
		id, p.Color, p.Ink, p.Image, p.Width, p.Height, currentVersion); err != nil {
		return err
	}
	return tx.Commit()
}

// GetTemplatePreviewSource returns the stylesheet and version from one row.
// Building from this pair prevents mixing CSS from one save with a version
// from another.
func (s *Store) GetTemplatePreviewSource(id string) (css string, version int64, err error) {
	err = s.db.QueryRow(`SELECT css, version FROM templates WHERE id = ?`, id).Scan(&css, &version)
	if err == sql.ErrNoRows {
		return "", 0, sql.ErrNoRows
	}
	return css, version, err
}

// GetTemplatePreview returns the stored swatch. ok is false when the theme has none.
func (s *Store) GetTemplatePreview(id string) (TemplatePreview, bool, error) {
	var p TemplatePreview
	err := s.db.QueryRow(`SELECT color, ink, image, width, height FROM template_previews WHERE template_id = ?`, id).
		Scan(&p.Color, &p.Ink, &p.Image, &p.Width, &p.Height)
	if err == sql.ErrNoRows {
		return TemplatePreview{}, false, nil
	}
	if err != nil {
		return TemplatePreview{}, false, err
	}
	return p, true, nil
}

// DeleteTemplatePreview removes the swatch of one theme. A missing row is success.
func (s *Store) DeleteTemplatePreview(id string) error {
	_, err := s.db.Exec(`DELETE FROM template_previews WHERE template_id = ?`, id)
	return err
}

// TemplatesMissingPreview lists uploaded themes that have no swatch yet.
// Shipped appearances are skipped. limit caps one pass so a sweep cannot decode
// every stylesheet without a bound.
func (s *Store) TemplatesMissingPreview(limit int) ([]string, error) {
	if limit < 1 {
		limit = 1
	}
	rows, err := s.db.Query(`SELECT t.id FROM templates t
		LEFT JOIN template_previews p ON p.template_id = t.id
		WHERE t.id NOT IN (`+builtinTemplateSQL()+`) AND p.template_id IS NULL
		ORDER BY t.created_at
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
