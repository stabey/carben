package store

import "strings"

// Prompt points to one user turn, even outside the reader's loaded window.
type Prompt struct {
	Seq     int    `json:"seq"`
	Preview string `json:"preview"`
}

// Prompts returns only text turns, so inline images don't add duplicate stops.
func (s *Store) Prompts(sessionID int64) ([]Prompt, error) {
	rows, err := s.db.Query(`SELECT seq, text FROM messages
		WHERE session_id = ? AND role = 'user' AND kind = 'text' ORDER BY seq`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Prompt
	for rows.Next() {
		var seq int
		var v any
		if err := rows.Scan(&seq, &v); err != nil {
			return nil, err
		}
		text, err := unpack(v)
		if err != nil {
			return nil, err
		}
		preview, cut := clip(strings.TrimSpace(text), 384)
		if preview == "" {
			continue
		}
		if cut {
			preview += "…"
		}
		out = append(out, Prompt{Seq: seq, Preview: preview})
	}
	return out, rows.Err()
}
