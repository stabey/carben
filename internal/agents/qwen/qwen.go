// Package qwen reads Qwen Code chat records, not runtime or history sidecars.
package qwen

import (
	"encoding/json"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/jsonl"
	"github.com/stabey/carben/internal/model"
)

type Agent struct{}

func (Agent) Name() string    { return "qwen" }
func (Agent) Display() string { return "Qwen Code" }
func (Agent) DefaultRoots(env agent.Env) []string {
	return []string{filepath.Join(env.Home, ".qwen", "projects")}
}
func (Agent) Remote() agent.Remote {
	return agent.Remote{Dirs: []string{".qwen/projects"}, Depth: 3, Names: []string{"*.jsonl"}}
}
func (Agent) Resume(id string) []string { return []string{"qwen", "--resume", id} }
func (Agent) Descend(dir string) bool {
	_, sub, ok := strings.Cut(dir, "/")
	return !ok || sub == "chats"
}

var transcript = regexp.MustCompile(`^[^/]+/chats/[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\.jsonl$`)

func (Agent) Match(rel string) bool { return transcript.MatchString(rel) }

type part struct {
	Text         string
	Thought      bool
	FunctionCall *struct {
		ID, Name string
		Args     json.RawMessage
	}
	FunctionResponse *struct {
		ID, Name string
		Response json.RawMessage
	}
}
type record struct {
	Type, Subtype, Cwd, Model string
	Timestamp                 json.RawMessage
	SystemPayload             struct{ CustomTitle, ParentSessionID string }
	Message                   struct{ Parts []part }
	UsageMetadata             struct{ PromptTokenCount, CachedContentTokenCount, CandidatesTokenCount, ThoughtsTokenCount int64 }
}

func (a Agent) Parse(f agent.File, r io.Reader) ([]model.Session, error) {
	s, _, _, _, err := a.ParseDelta(f, r, 0, nil, true)
	if err != nil {
		return nil, err
	}
	return []model.Session{s}, nil
}

func (Agent) ParseDelta(f agent.File, r io.Reader, offset int64, prev []byte, allowEOF bool) (model.Session, []byte, int64, bool, error) {
	id := strings.TrimSuffix(path.Base(f.Rel), ".jsonl")
	s := model.Session{NativeID: id}
	if offset > 0 {
		var state agent.SessionState
		if json.Unmarshal(prev, &state) != nil || state.NativeID != id {
			return s, nil, 0, false, nil
		}
		s = state.Restore()
	}
	n, err := jsonl.EachComplete(r, allowEOF, func(line []byte, oversize bool) error {
		var rec record
		if !oversize && json.Unmarshal(line, &rec) == nil {
			rec.apply(&s)
		}
		return nil
	})
	if err != nil {
		return model.Session{}, nil, n, false, err
	}
	next, err := json.Marshal(agent.SaveSessionState(s))
	return s, next, n, true, err
}

func (rec *record) apply(s *model.Session) {
	t := jsonl.Time(rec.Timestamp)
	role := model.RoleUser
	switch rec.Type {
	case "system":
		switch rec.Subtype {
		case "custom_title":
			s.Title = rec.SystemPayload.CustomTitle
		case "parent_session":
			s.ParentID = rec.SystemPayload.ParentSessionID
		}
		return
	case "user":
		if rec.Subtype != "" && rec.Subtype != "mid_turn_user_message" {
			role = model.RoleContext
		}
	case "assistant":
		role = model.RoleAssistant
		if rec.Model != "" {
			s.Model = rec.Model
		}
		u := rec.UsageMetadata
		s.Use(t, model.Usage{Input: max(0, u.PromptTokenCount-u.CachedContentTokenCount), CacheRead: u.CachedContentTokenCount, Output: u.CandidatesTokenCount + u.ThoughtsTokenCount})
	case "tool_result":
		role = model.RoleTool
	default:
		return
	}
	if rec.Cwd != "" {
		s.Workspace = rec.Cwd
	}
	for _, p := range rec.Message.Parts {
		m := model.Message{Time: t, Role: role, Kind: model.KindText, Text: p.Text}
		switch {
		case p.FunctionCall != nil:
			c := p.FunctionCall
			m.Role, m.Kind, m.CallID, m.ToolName, m.Text = model.RoleTool, model.KindToolCall, c.ID, c.Name, jsonl.Compact(c.Args)
			if m.Text == "" {
				m.Text = "{}"
			}
		case p.FunctionResponse != nil:
			c := p.FunctionResponse
			m.Role, m.Kind, m.CallID, m.ToolName = model.RoleTool, model.KindToolResult, c.ID, c.Name
			obj := jsonl.Object(c.Response)
			if failure := jsonl.Compact(obj["error"]); failure != "" {
				m.Kind, m.Text = model.KindError, failure
			} else if output, ok := obj["output"]; ok {
				m.Text = jsonl.Compact(output)
			} else {
				m.Text = jsonl.Compact(c.Response)
			}
		case p.Thought:
			m.Role = model.RoleThinking
		case role == model.RoleTool:
			m.Kind = model.KindToolResult
		}
		s.Add(m)
	}
}
