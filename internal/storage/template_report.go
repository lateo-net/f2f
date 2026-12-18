package storage

import (
	"database/sql"
	"errors"
)

// templateReportsSchema is migration 9. One row is one member reporting one theme.
// The stylesheet is not copied here. A theme with no row cannot be deleted by a moderator.
const templateReportsSchema = `
CREATE TABLE IF NOT EXISTS template_reports (
	template_id TEXT NOT NULL,
	peer_id TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	PRIMARY KEY (template_id, peer_id)
);
CREATE INDEX IF NOT EXISTS template_reports_by_time ON template_reports (created_at);
`

// TemplateReportCap is how many distinct members are stored for one theme.
// Further reports still leave the theme reported. They are not inserted.
const TemplateReportCap = 32

// TemplateReportListCap is how many report lines a moderator read returns.
const TemplateReportListCap = 50

// ErrTemplateNotReported is returned when a delete finds no report for that theme.
var ErrTemplateNotReported = errors.New("not reported")

// TemplateReport is one stored report joined with the theme name.
// Uploader is the peer who signed the upload. The author label is not included.
type TemplateReport struct {
	ID       string
	Name     string
	Peer     string
	Uploader string
	At       int64
}

// NoteTemplateReport records one member's report of one theme.
// A repeat by the same member is kept as the first time. Past the cap, the
// call still succeeds and stores nothing: the theme is already reported.
func (s *Store) NoteTemplateReport(id, peer string, when int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM template_reports WHERE template_id = ? AND peer_id = ?`, id, peer).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		return tx.Commit()
	}
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM template_reports WHERE template_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n >= TemplateReportCap {
		return tx.Commit()
	}
	if _, err := tx.Exec(`INSERT INTO template_reports (template_id, peer_id, created_at) VALUES (?, ?, ?)`, id, peer, when); err != nil {
		return err
	}
	return tx.Commit()
}

// PeerIsCreator reports whether this peer is stored as the creator of any community.
func (s *Store) PeerIsCreator(peerID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM communities WHERE creator = ?`, peerID).Scan(&n)
	return n > 0, err
}

// TemplateHasReport reports whether at least one member reported this theme.
func (s *Store) TemplateHasReport(id string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM template_reports WHERE template_id = ?`, id).Scan(&n)
	return n > 0, err
}

// ListReportedTemplateIDs returns themes that have at least one report.
// light and dark are never included. The list is capped so a flood stays small.
func (s *Store) ListReportedTemplateIDs() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT template_id FROM template_reports
		WHERE template_id NOT IN ('light', 'dark')
		ORDER BY template_id LIMIT 256`)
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

// ListTemplateReports returns the newest report lines, with the theme name
// and the peer who signed the upload. A theme that is no longer stored
// is omitted. The author label and the stylesheet are not read.
func (s *Store) ListTemplateReports() ([]TemplateReport, error) {
	rows, err := s.db.Query(`SELECT r.template_id, t.name, r.peer_id, t.uploader, r.created_at
		FROM template_reports r
		JOIN templates t ON t.id = r.template_id
		WHERE t.id NOT IN ('light', 'dark')
		ORDER BY r.created_at DESC, r.template_id
		LIMIT ?`, TemplateReportListCap)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TemplateReport
	for rows.Next() {
		var row TemplateReport
		if err := rows.Scan(&row.ID, &row.Name, &row.Peer, &row.Uploader, &row.At); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ClearTemplateReports drops every stored report of one theme and keeps the theme.
// A theme that is not stored is sql.ErrNoRows. Zero reports is still a success,
// so a second ignore does not fail. light and dark are refused by the caller.
func (s *Store) ClearTemplateReports(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM templates WHERE id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	if _, err := tx.Exec(`DELETE FROM template_reports WHERE template_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// RemoveReportedTemplate deletes one theme that has at least one report.
// The report rows and the history lines of that id go with it.
// A theme with no report is left in place.
func (s *Store) RemoveReportedTemplate(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var name string
	err = tx.QueryRow(`SELECT name FROM templates WHERE id = ?`, id).Scan(&name)
	if err == sql.ErrNoRows {
		return sql.ErrNoRows
	}
	if err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM template_reports WHERE template_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrTemplateNotReported
	}
	if _, err := tx.Exec(`DELETE FROM template_reports WHERE template_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM template_history WHERE template_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM templates WHERE id = ?`, id); err != nil {
		return err
	}
	// The preview is only useful with the theme. Leaving it would show a
	// picture for an id the server no longer serves.
	if _, err := tx.Exec(`DELETE FROM template_previews WHERE template_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}
