// Package cursor reads Cursor's per-project text transcripts. The workspace
// slug is lossy, so it must not be converted into a shell path.
package cursor

import (
	"encoding/json"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agents/claude"
	"github.com/stabey/carben/internal/jsonl"
	"github.com/stabey/carben/internal/model"
)

type Agent struct{}

func (Agent) Name() string    { return "cursor" }
func (Agent) Display() string { return "Cursor" }
func (Agent) DefaultRoots(env agent.Env) []string {
	return []string{filepath.Join(env.Home, ".cursor", "projects")}
}
func (Agent) Remote() agent.Remote {
	return agent.Remote{Dirs: []string{".cursor/projects"}, Depth: 4, Names: []string{"*.jsonl"}}
}

// Editor transcript IDs are not necessarily Cursor CLI chat IDs.
func (Agent) Resume(string) []string { return nil }

var uuid = regexp.MustCompile(`^[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}$`)

func (Agent) Descend(dir string) bool {
	p := strings.Split(dir, "/")
	return len(p) == 1 || p[1] == "agent-transcripts" && (len(p) == 2 || len(p) == 3 && uuid.MatchString(p[2]))
}
func (a Agent) Match(rel string) bool {
	dir, name := path.Split(rel)
	id, ok := strings.CutSuffix(name, ".jsonl")
	parent := strings.TrimSuffix(dir, "/")
	return ok && uuid.MatchString(id) && a.Descend(parent) && strings.Contains(parent, "/") && (path.Base(parent) == "agent-transcripts" || path.Base(parent) == id)
}

type record struct {
	Type, Role, Cwd string
	Timestamp       json.RawMessage
	Message         struct {
		Role, Model string
		Content     json.RawMessage
	}
}

// A timestamp often appears only on the user's prompt. Untimed replies
// belong to that turn. Older transcripts have no time information at all.
func (Agent) Parse(f agent.File, r io.Reader) ([]model.Session, error) {
	s := model.Session{NativeID: strings.TrimSuffix(path.Base(f.Rel), ".jsonl")}
	var last time.Time
	err := jsonl.Each(r, func(line []byte, oversize bool) error {
		var rec record
		if oversize || json.Unmarshal(line, &rec) != nil {
			return nil
		}
		role := rec.Role
		if role == "" {
			role = rec.Message.Role
		}
		if role == "" {
			role = rec.Type
		}
		if role != "user" && role != "assistant" {
			return nil
		}
		if rec.Cwd != "" {
			s.Workspace = rec.Cwd
		}
		if rec.Message.Model != "" {
			s.Model = rec.Message.Model
		}
		t := jsonl.Time(rec.Timestamp)
		start := len(s.Messages)
		claude.AddContent(&s, role, false, rec.Message.Content, t)
		for i := start; i < len(s.Messages); i++ {
			m := &s.Messages[i]
			if role == "user" && m.Kind == model.KindText {
				if stamp, ok := tag(m.Text, "timestamp"); ok && t.IsZero() {
					t = parseStamp(stamp)
				}
				if query, ok := tag(m.Text, "user_query"); ok {
					m.Role, m.Text = model.RoleUser, query
				}
			}
			if !t.IsZero() {
				last = t
			}
			m.Time = last
			s.Touch(last)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if s.UpdatedAt.IsZero() {
		s.Touch(f.Modified)
	}
	return []model.Session{s}, nil
}

func tag(s, name string) (string, bool) {
	_, body, ok := strings.Cut(s, "<"+name+">")
	if !ok {
		return "", false
	}
	value, _, ok := strings.Cut(body, "</"+name+">")
	return strings.TrimSpace(value), ok
}

var stampPattern = regexp.MustCompile(`^(.+) \(UTC([+-])(\d{1,2})(?::(\d{2}))?\)$`)

func parseStamp(raw string) time.Time {
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	p := stampPattern.FindStringSubmatch(raw)
	if p == nil {
		return time.Time{}
	}
	h, _ := strconv.Atoi(p[3])
	m, _ := strconv.Atoi(p[4])
	if h > 14 || m >= 60 {
		return time.Time{}
	}
	offset := (h*60 + m) * 60
	if p[2] == "-" {
		offset = -offset
	}
	t, _ := time.ParseInLocation("Monday, Jan 2, 2006, 3:04 PM", p[1], time.FixedZone("", offset))
	return t.UTC()
}
