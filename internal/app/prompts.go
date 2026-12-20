package app

import "github.com/stabey/carben/internal/store"

// Prompts lists the jump targets in the chat outline.
func (l *Library) Prompts(sessionID int64) ([]store.Prompt, error) {
	st, err := l.store()
	if err != nil {
		return nil, err
	}
	return st.Prompts(sessionID)
}
