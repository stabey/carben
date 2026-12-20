// Package model holds the agent-neutral shape of a parsed session.
package model

import (
	"strings"
	"time"
)

// Roles of a message.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleThinking  = "thinking"
	RoleTool      = "tool"
	RoleContext   = "context" // injected instructions, environment, system prompts
)

// Kinds of a message.
const (
	KindText       = "text"
	KindToolCall   = "tool_call"
	KindToolResult = "tool_result"
	KindImage      = "image"
	KindError      = "error"
	KindSummary    = "summary"
)

// Session is one conversation as an agent recorded it.
type Session struct {
	NativeID  string // the agent's own session id, used to resume it
	Title     string
	Workspace string // the working directory the agent ran in
	StartedAt time.Time
	UpdatedAt time.Time
	Model     string
	Tier      string // current service tier while parsing: "", "fast", "ultrafast", "flex"
	TokensIn  int64  // all input, cached or not; 0 when the source does not record it
	TokensOut int64
	Usage     []HourUsage // the tokens of TokensIn and TokensOut, by the hour they were spent
	ParentID  string      // native id of the session this one continues or forks, if any
	Subagent  string      // set when an agent started the session for itself: its role, e.g. "reviewer"
	Messages  []Message
}

// Usage counts the tokens of model calls. Input is the part not read from
// the cache.
type Usage struct {
	Input      int64
	CacheRead  int64
	CacheWrite int64
	Output     int64
}

// Add adds u to the counts.
func (c *Usage) Add(u Usage) {
	c.Input += u.Input
	c.CacheRead += u.CacheRead
	c.CacheWrite += u.CacheWrite
	c.Output += u.Output
}

// NormalizeTier maps provider-specific service_tier / speed strings to
// Carben's canonical pricing tier: "", "fast", "ultrafast", or "flex".
func NormalizeTier(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "fast", "priority":
		return "fast"
	case "ultrafast":
		return "ultrafast"
	case "flex":
		return "flex"
	default:
		return ""
	}
}

// HourUsage is the tokens a session spent in one hour with one model and tier.
type HourUsage struct {
	Hour  time.Time // start of the hour, UTC; zero when the source gave no time
	Model string
	Tier  string
	Usage
}

// Use records tokens the agent reported at t.
func (s *Session) Use(t time.Time, u Usage) {
	if u == (Usage{}) {
		return
	}
	s.TokensIn += u.Input + u.CacheRead + u.CacheWrite
	s.TokensOut += u.Output
	var h time.Time
	if !t.IsZero() {
		h = t.UTC().Truncate(time.Hour)
	}
	if n := len(s.Usage); n > 0 && s.Usage[n-1].Hour.Equal(h) && s.Usage[n-1].Model == s.Model && s.Usage[n-1].Tier == s.Tier {
		s.Usage[n-1].Add(u)
		return
	}
	s.Usage = append(s.Usage, HourUsage{Hour: h, Model: s.Model, Tier: s.Tier, Usage: u})
}

// Message is one block of a conversation.
type Message struct {
	Role     string
	Kind     string
	ToolName string
	// CallID ties a tool result to its call, within the session.
	CallID string
	Text   string
	Time   time.Time
}

// Touch widens the session's time range to include t.
func (s *Session) Touch(t time.Time) {
	if t.IsZero() {
		return
	}
	if s.StartedAt.IsZero() || t.Before(s.StartedAt) {
		s.StartedAt = t
	}
	if t.After(s.UpdatedAt) {
		s.UpdatedAt = t
	}
}

// Add appends a message, skipping empty text, and widens the time range.
func (s *Session) Add(m Message) {
	if m.Text == "" && m.Kind != KindImage {
		return
	}
	s.Touch(m.Time)
	s.Messages = append(s.Messages, m)
}

// FirstUserText returns the first user text, for sessions without a title.
func (s *Session) FirstUserText() string {
	for _, m := range s.Messages {
		if m.Role == RoleUser && m.Kind == KindText {
			return m.Text
		}
	}
	return ""
}
