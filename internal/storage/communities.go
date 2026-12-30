package storage

import (
	"database/sql"
	"errors"
	"fmt"

	"f2f/internal/protocol"
)

// ErrCommunityNotFound distinguishes an unknown community from an approved one
// whose creator role is currently empty.
var ErrCommunityNotFound = errors.New("community not found")

// ErrCommunityAlreadyMigrated distinguishes a non-empty public community key
// from an unknown community during a legacy key migration.
var ErrCommunityAlreadyMigrated = errors.New("community key is already migrated")

// ErrCommunityCreatorChanged means that the persisted creator no longer matches
// the peer authorized for a conditional community update.
var ErrCommunityCreatorChanged = errors.New("community creator changed")

// ErrCommunityRotateTooSoon means that the 32-day minimum since creation or
// the previous rotation has not elapsed.
var ErrCommunityRotateTooSoon = errors.New("community secret rotation too soon")

// ErrCommunityRotateConflict means that the stored generation or public key
// changed before this rotation could be written.
var ErrCommunityRotateConflict = errors.New("community secret rotation conflict")

// CommunityRotation is the public rotation state of one community.
// RekeyBlob is opaque ciphertext. The server never stores the secret.
type CommunityRotation struct {
	Creator     string
	PublicKey   string
	PreviousKey string
	Generation  int
	CreatedAt   int64
	RotatedAt   int64
	RekeyBlob   []byte
	WallEpoch   int
}

// GetCreator returns the stored moderator of one community.
func (s *Store) GetCreator(cid string) (string, error) {
	var creator string
	err := s.db.QueryRow(`SELECT creator FROM communities WHERE id = ?`, cid).Scan(&creator)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return creator, err
}

// GetCommunity loads the persisted creator and public community key.
// ErrCommunityNotFound means that no approved community row exists.
func (s *Store) GetCommunity(cid string) (creator, publicKey string, err error) {
	err = s.db.QueryRow(`SELECT creator, community_public_key FROM communities WHERE id = ?`, cid).Scan(&creator, &publicKey)
	if err == sql.ErrNoRows {
		return "", "", ErrCommunityNotFound
	}
	return creator, publicKey, err
}

// GetCommunityRotation loads the creator, both public keys, the generation,
// and the opaque rekey blob. ErrCommunityNotFound means that no approved
// community row exists.
func (s *Store) GetCommunityRotation(cid string) (CommunityRotation, error) {
	var st CommunityRotation
	var previous sql.NullString
	var created, rotated sql.NullInt64
	var blob []byte
	err := s.db.QueryRow(`SELECT creator, community_public_key, previous_community_key,
		secret_generation, created_at, rotated_at, rekey_blob, wall_epoch
		FROM communities WHERE id = ?`, cid).Scan(
		&st.Creator, &st.PublicKey, &previous, &st.Generation, &created, &rotated, &blob, &st.WallEpoch)
	if err == sql.ErrNoRows {
		return CommunityRotation{}, ErrCommunityNotFound
	}
	if err != nil {
		return CommunityRotation{}, err
	}
	st.PreviousKey = previous.String
	st.CreatedAt = created.Int64
	st.RotatedAt = rotated.Int64
	st.RekeyBlob = blob
	return st, nil
}

// RotateCommunitySecret replaces the current public key, keeps the previous
// key for one grace period, stores the opaque rekey blob, and increments the
// generation. The update succeeds only when the persisted creator, current
// key, and generation still match, and the 32-day minimum has elapsed.
func (s *Store) RotateCommunitySecret(cid, expectedCreator, expectedKey, newKey string, expectedGeneration int, rekey []byte, now int64) error {
	if len(rekey) == 0 || len(rekey) > protocol.RekeyBlobMax {
		return fmt.Errorf("invalid rekey blob")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var creator, publicKey string
	var generation int
	var created, rotated sql.NullInt64
	err = tx.QueryRow(`SELECT creator, community_public_key, secret_generation, created_at, rotated_at
		FROM communities WHERE id = ?`, cid).Scan(&creator, &publicKey, &generation, &created, &rotated)
	if err == sql.ErrNoRows {
		return ErrCommunityNotFound
	}
	if err != nil {
		return err
	}
	if creator != expectedCreator {
		return ErrCommunityCreatorChanged
	}
	if publicKey != expectedKey || generation != expectedGeneration {
		return ErrCommunityRotateConflict
	}
	if !protocol.SecretRotateDue(created.Int64, rotated.Int64, now) {
		return ErrCommunityRotateTooSoon
	}
	result, err := tx.Exec(`UPDATE communities SET previous_community_key = community_public_key,
		community_public_key = ?, secret_generation = secret_generation + 1,
		rotated_at = ?, rekey_blob = ?
		WHERE id = ? AND creator = ? AND community_public_key = ? AND secret_generation = ?`,
		newKey, now, rekey, cid, expectedCreator, expectedKey, expectedGeneration)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrCommunityRotateConflict
	}
	return tx.Commit()
}

// CreateCommunity inserts an approved community atomically.
// A duplicate identifier is rejected instead of modifying an existing community.
func (s *Store) CreateCommunity(cid, creator, publicKey string) error {
	_, err := s.db.Exec(`INSERT INTO communities (id, creator, community_public_key, created_at)
		VALUES (?, ?, ?, strftime('%s','now'))`, cid, creator, publicKey)
	return err
}

// SetCommunityPublicKey installs a public key only while the stored key is
// empty. The conditional UPDATE makes creator migration atomic: a concurrent
// request cannot replace a key installed after this request was checked.
// The caller must still authorize the persisted creator.
func (s *Store) SetCommunityPublicKey(cid, publicKey string) error {
	result, err := s.db.Exec(`UPDATE communities SET community_public_key = ?
		WHERE id = ? AND community_public_key = ''`, publicKey, cid)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		var existing string
		err := s.db.QueryRow(`SELECT community_public_key FROM communities WHERE id = ?`, cid).Scan(&existing)
		if err == sql.ErrNoRows {
			return ErrCommunityNotFound
		}
		if err != nil {
			return err
		}
		if existing != "" {
			return ErrCommunityAlreadyMigrated
		}
	}
	return nil
}

// MigrateCommunityPublicKey installs a legacy key only while the persisted
// creator is expectedCreator and the key is still empty. The conditional UPDATE
// closes the cross-process role-transfer window that an in-memory check alone
// cannot close.
func (s *Store) MigrateCommunityPublicKey(cid, expectedCreator, publicKey string) error {
	result, err := s.db.Exec(`UPDATE communities SET community_public_key = ?
		WHERE id = ? AND creator = ? AND community_public_key = ''`, publicKey, cid, expectedCreator)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 0 {
		return nil
	}
	var creator, existing string
	err = s.db.QueryRow(`SELECT creator, community_public_key FROM communities WHERE id = ?`, cid).Scan(&creator, &existing)
	if err == sql.ErrNoRows {
		return ErrCommunityNotFound
	}
	if err != nil {
		return err
	}
	if existing != "" {
		return ErrCommunityAlreadyMigrated
	}
	if creator != expectedCreator {
		return ErrCommunityCreatorChanged
	}
	return errors.New("community key migration did not update a row")
}

// SetCreator stores the moderator of one already-approved community.
// It deliberately does not insert a missing row: creation goes through
// CreateCommunity, which also records the public community key. Returning
// ErrCommunityNotFound makes an accidental unapproved community fail closed.
func (s *Store) SetCreator(cid, peerID string) error {
	result, err := s.db.Exec(`UPDATE communities SET creator = ? WHERE id = ?`, peerID, cid)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		var exists int
		err = s.db.QueryRow(`SELECT 1 FROM communities WHERE id = ?`, cid).Scan(&exists)
		if err == sql.ErrNoRows {
			return ErrCommunityNotFound
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// SetCreatorExpected changes the moderator only if the persisted creator is
// still expectedCreator. It closes the cross-process check/write window for
// transfers and first claims without weakening the approved-row requirement.
func (s *Store) SetCreatorExpected(cid, expectedCreator, peerID string) error {
	result, err := s.db.Exec(`UPDATE communities SET creator = ? WHERE id = ? AND creator = ?`, peerID, cid, expectedCreator)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 0 {
		return nil
	}
	var current string
	err = s.db.QueryRow(`SELECT creator FROM communities WHERE id = ?`, cid).Scan(&current)
	if err == sql.ErrNoRows {
		return ErrCommunityNotFound
	}
	if err != nil {
		return err
	}
	if current != expectedCreator {
		return ErrCommunityCreatorChanged
	}
	if current == peerID {
		return nil
	}
	return errors.New("community creator update did not change a row")
}

// IsBanned reports whether one peer is banned from a community.
func (s *Store) IsBanned(cid, peerID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM bans WHERE community_id = ? AND peer_id = ?`, cid, peerID).Scan(&n)
	return n > 0, err
}

// Ban records one peer ban.
func (s *Store) Ban(cid, peerID string) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO bans (community_id, peer_id, banned_at) VALUES (?, ?, strftime('%s','now'))`, cid, peerID)
	return err
}

// Unban removes one peer ban.
func (s *Store) Unban(cid, peerID string) error {
	_, err := s.db.Exec(`DELETE FROM bans WHERE community_id = ? AND peer_id = ?`, cid, peerID)
	return err
}

// GetSettingE returns one stored setting, or def only when the key is absent.
// Database errors are returned so security-sensitive callers can fail closed.
func (s *Store) GetSettingE(key, def string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return def, nil
	}
	if err != nil {
		return "", err
	}
	return v, nil
}

// GetSetting returns one stored setting, or def when it is absent. New
// security-sensitive callers should use GetSettingE instead of hiding errors.
func (s *Store) GetSetting(key, def string) string {
	v, err := s.GetSettingE(key, def)
	if err != nil {
		return def
	}
	return v
}

// SetSetting stores one setting.
func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// LoadBans returns the banned peers of one community.
func (s *Store) LoadBans(cid string) (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT peer_id FROM bans WHERE community_id = ?`, cid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		m[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return m, nil
}

// CommunityInfo is the public metadata shown by the admin `ls` command.
// It deliberately contains no community secret or public key material.
type CommunityInfo struct {
	ID        string `json:"id"`
	Creator   string `json:"creator,omitempty"`
	CreatedAt int64  `json:"created_at"`
}

// ListCommunities returns persisted community metadata in stable order.
func (s *Store) ListCommunities() ([]CommunityInfo, error) {
	rows, err := s.db.Query(`SELECT id, creator, created_at FROM communities ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CommunityInfo, 0)
	for rows.Next() {
		var row CommunityInfo
		var creator sql.NullString
		var created sql.NullInt64
		if err := rows.Scan(&row.ID, &creator, &created); err != nil {
			return nil, err
		}
		row.Creator = creator.String
		row.CreatedAt = created.Int64
		out = append(out, row)
	}
	return out, rows.Err()
}

// DeleteCommunity removes one community and all community-scoped rows in one
// immediate transaction. The caller is responsible for checking active peers
// and for coordinating the in-memory server state; this method only performs
// the durable deletion.
func (s *Store) DeleteCommunity(cid string) error {
	if !protocol.ValidCommunityID(cid) {
		return fmt.Errorf("invalid community id")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var found int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM communities WHERE id = ?`, cid).Scan(&found); err != nil {
		return err
	}
	if found == 0 {
		return ErrCommunityNotFound
	}
	// Child rows are deleted before the community row itself. Table names are
	// fixed identifiers, never request input.
	tables := []string{
		"bans",
		"file_indexes",
		"walls",
		"wall_records",
		"wall_bans",
		"hooks",
		"hook_events",
		"community_items",
		"community_item_reports",
		"community_item_responses",
	}
	for _, table := range tables {
		if _, err := tx.Exec(`DELETE FROM `+table+` WHERE community_id = ?`, cid); err != nil {
			return err
		}
	}
	// Settings keys embed the community ID in a few features. The ID is a
	// fixed-length hexadecimal value, so this cannot match another community.
	if _, err := tx.Exec(`DELETE FROM settings WHERE key LIKE '%' || ? || '%'`, cid); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM communities WHERE id = ?`, cid); err != nil {
		return err
	}
	return tx.Commit()
}
