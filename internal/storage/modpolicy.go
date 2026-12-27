package storage

// GetModPolicy reads the community level, community prompt, and administrator
// prompt from one SQLite statement. A single statement gives callers one
// consistent snapshot even when another process changes a policy between
// requests. adminDefault is used only when the administrator row is absent.
func (s *Store) GetModPolicy(cid, adminDefault string) (level, communityPrompt, adminPrompt string, err error) {
	level = "off"
	adminPrompt = adminDefault
	rows, err := s.db.Query(`SELECT key, value FROM settings WHERE key IN (?, ?, ?)`,
		"mod_"+cid, "modprompt_"+cid, "mod_prompt")
	if err != nil {
		return "", "", "", err
	}
	defer rows.Close()
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return "", "", "", err
		}
		switch key {
		case "mod_" + cid:
			level = value
		case "modprompt_" + cid:
			communityPrompt = value
		case "mod_prompt":
			adminPrompt = value
		}
	}
	if err := rows.Err(); err != nil {
		return "", "", "", err
	}
	return level, communityPrompt, adminPrompt, nil
}

// SetCommunityModPolicy replaces the level and prompt in one SQLite statement.
// A failure cannot leave the new level paired with the old prompt.
func (s *Store) SetCommunityModPolicy(cid, level, prompt string) error {
	_, err := s.db.Exec(`INSERT INTO settings (key, value) VALUES (?, ?), (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		"mod_"+cid, level, "modprompt_"+cid, prompt)
	return err
}
