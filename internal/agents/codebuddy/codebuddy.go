// Package codebuddy reads the project transcripts shared by CodeBuddy Code
// and WorkBuddy. Only messages and explicitly typed tool records are indexed.
package codebuddy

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

func (Agent) Name() string    { return "codebuddy" }
func (Agent) Display() string { return "CodeBuddy Code" }
func (Agent) DefaultRoots(env agent.Env) []string {
	return []string{filepath.Join(env.Home, ".codebuddy", "projects")}
}
func (Agent) Remote() agent.Remote {
	return agent.Remote{Dirs: []string{".codebuddy/projects"}, Depth: 2, Names: []string{"*.jsonl"}}
}
func (Agent) Resume(id string) []string { return []string{"codebuddy", "--resume", id} }
func (Agent) Descend(dir string) bool   { return !strings.Contains(dir, "/") }

var transcript = regexp.MustCompile(`^[^/]+/[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\.jsonl$`)

func (Agent) Match(rel string) bool { return transcript.MatchString(rel) }

type record struct {
	Type         string
	Role         string
	Timestamp    json.RawMessage
	Cwd          string
	Content      json.RawMessage
	Output       json.RawMessage
	Arguments    json.RawMessage
	Name         string
	CallID       string
	Status       string
	Model        string
	IsMeta       bool
	ProviderData struct {
		Model            string
		RequestModelName string
	}
	Message struct {
		Usage struct {
			Input  int64 `json:"input_tokens"`
			Output int64 `json:"output_tokens"`
			Cached int64 `json:"cache_read_input_tokens"`
		}
	}
}

// Messages contain text blocks, while tool output can be a single block.
// Do not index provider metadata, reasoning signatures, or embedded images.
func text(raw json.RawMessage) string {
	if s := jsonl.Str(raw); s != "" {
		return s
	}
	parts := jsonl.Array(raw)
	if parts == nil {
		parts = []json.RawMessage{raw}
	}
	var lines []string
	for _, p := range parts {
		b := jsonl.Object(p)
		switch jsonl.Str(b["type"]) {
		case "text", "input_text", "output_text", "reasoning_text", "summary_text", "":
			if s := jsonl.Str(b["text"]); s != "" {
				lines = append(lines, s)
			}
		}
	}
	return strings.Join(lines, "\n")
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
		if oversize || json.Unmarshal(line, &rec) != nil {
			return nil
		}
		t := jsonl.Time(rec.Timestamp)
		m := model.Message{Time: t, Kind: model.KindText}
		switch rec.Type {
		case "message":
			switch rec.Role {
			case "user", "assistant":
				m.Role = rec.Role
			case "system", "developer":
				m.Role = model.RoleContext
			default:
				return nil
			}
			if rec.IsMeta {
				m.Role = model.RoleContext
			}
			m.Text = text(rec.Content)
		case "reasoning":
			m.Role, m.Text = model.RoleThinking, text(rec.Content)
		case "function_call", "function_call_result":
			m.Role, m.CallID, m.ToolName = model.RoleTool, rec.CallID, rec.Name
			if rec.Type == "function_call" {
				m.Kind, m.Text = model.KindToolCall, jsonl.Compact(rec.Arguments)
				if m.Text == "" {
					m.Text = "{}"
				}
			} else {
				m.Kind, m.Text = model.KindToolResult, text(rec.Output)
				if rec.Status == "failed" || rec.Status == "error" {
					m.Kind = model.KindError
				}
			}
		default:
			return nil
		}
		if rec.Cwd != "" {
			s.Workspace = rec.Cwd
		}
		if m.Role == model.RoleAssistant || m.Kind == model.KindToolCall {
			for _, name := range []string{rec.ProviderData.Model, rec.ProviderData.RequestModelName, rec.Model} {
				if name != "" {
					s.Model = name
					break
				}
			}
			u := rec.Message.Usage
			// CodeBuddy reports cached reads as a subset of input_tokens.
			s.Use(t, model.Usage{Input: max(0, u.Input-u.Cached), CacheRead: u.Cached, Output: u.Output})
		}
		s.Add(m)
		return nil
	})
	if err != nil {
		return model.Session{}, nil, n, false, err
	}
	next, err := json.Marshal(agent.SaveSessionState(s))
	return s, next, n, true, err
}
