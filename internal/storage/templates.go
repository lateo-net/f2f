package storage

import (
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/templates"
)

// SaveTemplate inserts one theme or replaces its page.
// The author label is kept once it is set. A later save fills it only when
// that label is empty. The user who uploaded the theme is stored separately.
func (s *Store) SaveTemplate(id, name, html, css, author, lang string) error {
	_, err := s.db.Exec(`INSERT INTO templates (id, name, html, css, author, preferred_lang, created_at)
		VALUES (?, ?, ?, ?, ?, ?, strftime('%s','now'))
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, html=excluded.html, css=excluded.css,
			created_at=excluded.created_at,
			author=CASE WHEN templates.author IS NULL OR templates.author = '' THEN excluded.author ELSE templates.author END`,
		id, name, html, css, author, lang)
	return err
}

// NoteTemplateUploader records the peer who signed an upload, once.
// A later upload does not replace that peer. A value that is not a peer id
// is refused, so a display name cannot be stored as the user.
func (s *Store) NoteTemplateUploader(id, peer string) error {
	if !templateUploaderID(peer) {
		return fmt.Errorf("uploader")
	}
	_, err := s.db.Exec(`UPDATE templates SET uploader = ?
		WHERE id = ? AND (uploader IS NULL OR uploader = '')`, peer, id)
	return err
}

// templateUploaderID reports whether peer is a hex peer id.
func templateUploaderID(peer string) bool {
	return protocol.ValidPeerID(peer)
}

// ListTemplates returns metadata for all global templates, newest first.
// created_at is the unix time of the last accepted save of that row.
func (s *Store) ListTemplates() ([]map[string]string, error) {
	rows, err := s.db.Query(`SELECT id, name, author, preferred_lang, created_at, uploader FROM templates ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]string
	for rows.Next() {
		var id, name, author, lang, uploader string
		var created int64
		if err := rows.Scan(&id, &name, &author, &lang, &created, &uploader); err != nil {
			continue
		}
		out = append(out, map[string]string{
			"id": id, "name": name, "author": author, "preferred_lang": lang,
			"created_at": strconv.FormatInt(created, 10), "uploader": uploader,
		})
	}
	return out, nil
}

// DeleteTemplate removes one uploaded appearance, its preview, its reports, and its history.
// The caller must refuse a built-in id before calling this.
// A duplicate drop uses this path, so those rows must not stay after the theme is gone.
func (s *Store) DeleteTemplate(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM templates WHERE id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM template_previews WHERE template_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM template_reports WHERE template_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM template_history WHERE template_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// RenameTemplate stores the capitalized label of a template that is kept.
func (s *Store) RenameTemplate(id, name string) error {
	_, err := s.db.Exec(`UPDATE templates SET name = ? WHERE id = ?`, name, id)
	return err
}

// TemplateExists reports whether a template id is already stored.
func (s *Store) TemplateExists(id string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM templates WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

// NoteTemplateUpload records one accepted theme upload.
// op is add when id is new, and update when that same id is saved again.
// Only the id, the time, and that word are stored. An older stylesheet is
// deleted by the duplicate cleanup, and this list must not bring it back.
// The upload past TemplateHistoryCap drops the oldest line of that name.
func (s *Store) NoteTemplateUpload(name, id, op string, when int64) error {
	name = templates.CapitalizeName(name)
	if name == "" {
		return nil
	}
	if !templates.ValidTemplateID(id) || !templates.ValidUploadOp(op) {
		return fmt.Errorf("template history: invalid upload")
	}
	if when <= 0 {
		when = time.Now().Unix()
	}
	if _, err := s.db.Exec(`INSERT INTO template_history (name, created_at, template_id, op) VALUES (?, ?, ?, ?)`,
		name, when, id, op); err != nil {
		return err
	}
	return s.trimTemplateHistory(name)
}

// ListTemplateHistory returns uploads, newest first, at most
// TemplateHistoryCap per capitalized name.
// A theme that is stored but missing from the history table still yields
// one add line, so the tooltip is not empty after an upgrade.
func (s *Store) ListTemplateHistory() (map[string][]templates.Upload, error) {
	rows, err := s.db.Query(`SELECT name, template_id, op, created_at FROM template_history ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]templates.Upload{}
	seen := map[string]bool{}
	for rows.Next() {
		var name, id, op string
		var created int64
		if err := rows.Scan(&name, &id, &op, &created); err != nil {
			return nil, err
		}
		name = templates.CapitalizeName(name)
		if name == "" || created <= 0 || !templates.ValidTemplateID(id) {
			continue
		}
		if !templates.ValidUploadOp(op) {
			op = "add"
		}
		seen[id] = true
		if len(out[name]) >= templates.TemplateHistoryCap {
			continue
		}
		out[name] = append(out[name], templates.Upload{ID: id, At: created, Op: op})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.addCurrentTemplates(out, seen); err != nil {
		return nil, err
	}
	for name, list := range out {
		sort.Slice(list, func(i, j int) bool {
			if list[i].At != list[j].At {
				return list[i].At > list[j].At
			}
			return list[i].ID > list[j].ID
		})
		if len(list) > templates.TemplateHistoryCap {
			list = list[:templates.TemplateHistoryCap]
		}
		out[name] = list
	}
	return out, nil
}

// addCurrentTemplates appends one add line for each stored theme that has
// no history row yet. light and dark are skipped.
func (s *Store) addCurrentTemplates(out map[string][]templates.Upload, seen map[string]bool) error {
	rows, err := s.db.Query(`SELECT id, name, created_at FROM templates WHERE id NOT IN ('light', 'dark')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		var created sql.NullInt64
		if err := rows.Scan(&id, &name, &created); err != nil {
			return err
		}
		name = templates.CapitalizeName(name)
		if name == "" || !created.Valid || created.Int64 <= 0 || !templates.ValidTemplateID(id) || seen[id] {
			continue
		}
		seen[id] = true
		out[name] = append(out[name], templates.Upload{ID: id, At: created.Int64, Op: "add"})
	}
	return rows.Err()
}

// seedTemplateHistory copies the current save time of each uploaded theme.
// light and dark are rewritten at every server start, so they are not uploads.
// Names are capitalized so "asimov" and "Asimov" share one history.
func (s *Store) seedTemplateHistory() error {
	rows, err := s.db.Query(`SELECT name, created_at FROM templates WHERE id NOT IN ('light', 'dark')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type stamp struct {
		name string
		at   int64
	}
	var items []stamp
	for rows.Next() {
		var name string
		var created sql.NullInt64
		if err := rows.Scan(&name, &created); err != nil {
			return err
		}
		name = templates.CapitalizeName(name)
		if name == "" || !created.Valid || created.Int64 <= 0 {
			continue
		}
		items = append(items, stamp{name, created.Int64})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, it := range items {
		key := it.name + "\x00" + strconv.FormatInt(it.at, 10)
		if seen[key] {
			continue
		}
		seen[key] = true
		// A retry of this migration must not record the same save twice.
		if _, err := s.db.Exec(`INSERT INTO template_history (name, created_at)
			SELECT ?, ? WHERE NOT EXISTS (
				SELECT 1 FROM template_history WHERE name = ? AND created_at = ?
			)`, it.name, it.at, it.name, it.at); err != nil {
			return err
		}
	}
	names := map[string]bool{}
	for _, it := range items {
		if names[it.name] {
			continue
		}
		names[it.name] = true
		if err := s.trimTemplateHistory(it.name); err != nil {
			return err
		}
	}
	return nil
}

// upgradeTemplateHistory adds the template id and the add/update word to a
// history table created before those columns existed, then fills them from
// the themes already stored.
func (s *Store) upgradeTemplateHistory() error {
	has, err := s.tableHasColumn("template_history", "template_id")
	if err != nil {
		return err
	}
	if !has {
		if _, err := s.db.Exec(`ALTER TABLE template_history ADD COLUMN template_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
		if _, err := s.db.Exec(`ALTER TABLE template_history ADD COLUMN op TEXT NOT NULL DEFAULT 'add'`); err != nil {
			return err
		}
	}
	return s.backfillTemplateHistory()
}

// backfillTemplateHistory copies the current theme id onto history rows that
// only had a time, matching the name and that time. A stored theme with no
// history row gets one add line.
func (s *Store) backfillTemplateHistory() error {
	type theme struct {
		id   string
		name string
		at   int64
	}
	rows, err := s.db.Query(`SELECT id, name, created_at FROM templates WHERE id NOT IN ('light', 'dark')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var themes []theme
	byStamp := map[string]string{}
	for rows.Next() {
		var id, name string
		var created sql.NullInt64
		if err := rows.Scan(&id, &name, &created); err != nil {
			return err
		}
		name = templates.CapitalizeName(name)
		if name == "" || !created.Valid || created.Int64 <= 0 || !templates.ValidTemplateID(id) {
			continue
		}
		themes = append(themes, theme{id, name, created.Int64})
		byStamp[name+"\x00"+strconv.FormatInt(created.Int64, 10)] = id
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	hist, err := s.db.Query(`SELECT id, name, template_id, created_at FROM template_history`)
	if err != nil {
		return err
	}
	type fill struct {
		rowID int64
		id    string
	}
	var fills []fill
	known := map[string]bool{}
	for hist.Next() {
		var rowID int64
		var name, templateID string
		var created int64
		if err := hist.Scan(&rowID, &name, &templateID, &created); err != nil {
			hist.Close()
			return err
		}
		if templates.ValidTemplateID(templateID) {
			known[templateID] = true
			continue
		}
		name = templates.CapitalizeName(name)
		id := byStamp[name+"\x00"+strconv.FormatInt(created, 10)]
		if !templates.ValidTemplateID(id) {
			continue
		}
		fills = append(fills, fill{rowID, id})
		known[id] = true
	}
	err = hist.Err()
	hist.Close()
	if err != nil {
		return err
	}
	for _, f := range fills {
		if _, err := s.db.Exec(`UPDATE template_history SET template_id = ?, op = 'add' WHERE id = ?`, f.id, f.rowID); err != nil {
			return err
		}
	}
	names := map[string]bool{}
	for _, t := range themes {
		names[t.name] = true
		if known[t.id] {
			continue
		}
		if _, err := s.db.Exec(`INSERT INTO template_history (name, created_at, template_id, op) VALUES (?, ?, ?, 'add')`,
			t.name, t.at, t.id); err != nil {
			return err
		}
	}
	for name := range names {
		if err := s.trimTemplateHistory(name); err != nil {
			return err
		}
	}
	return nil
}

// trimTemplateHistory keeps the newest TemplateHistoryCap times of one name.
func (s *Store) trimTemplateHistory(name string) error {
	_, err := s.db.Exec(`DELETE FROM template_history WHERE name = ? AND id NOT IN (
		SELECT id FROM template_history WHERE name = ? ORDER BY created_at DESC, id DESC LIMIT ?
	)`, name, name, templates.TemplateHistoryCap)
	return err
}

// GetTemplate returns one stored theme.
func (s *Store) GetTemplate(id string) (name, html, css, lang string, err error) {
	err = s.db.QueryRow(`SELECT name, html, css, preferred_lang FROM templates WHERE id = ?`, id).
		Scan(&name, &html, &css, &lang)
	return
}
