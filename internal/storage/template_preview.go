package storage

import "database/sql"

// templatePreviewsSchema is migration 10. One row is the small picture of one theme.
// The stylesheet stays in templates. light and dark are not given a preview.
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

// SaveTemplatePreview stores the swatch of one theme, replacing an older one.
// The image is the already-scaled JPEG. This does not read the stylesheet.
func (s *Store) SaveTemplatePreview(id string, p TemplatePreview) error {
	_, err := s.db.Exec(`INSERT INTO template_previews
		(template_id, color, ink, image, width, height, created_at)
		VALUES (?, ?, ?, ?, ?, ?, strftime('%s','now'))
		ON CONFLICT(template_id) DO UPDATE SET
			color=excluded.color, ink=excluded.ink, image=excluded.image,
			width=excluded.width, height=excluded.height, created_at=excluded.created_at`,
		id, p.Color, p.Ink, p.Image, p.Width, p.Height)
	return err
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
// light and dark are skipped. limit caps one pass so a sweep cannot decode
// every stylesheet without a bound.
func (s *Store) TemplatesMissingPreview(limit int) ([]string, error) {
	if limit < 1 {
		limit = 1
	}
	rows, err := s.db.Query(`SELECT t.id FROM templates t
		LEFT JOIN template_previews p ON p.template_id = t.id
		WHERE t.id NOT IN ('light', 'dark') AND p.template_id IS NULL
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
