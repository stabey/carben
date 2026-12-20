// Package opencode reads local session tables and explicit JSON exports.
package opencode

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/jsonl"
	"github.com/stabey/carben/internal/model"
)

type Agent struct{}

func (Agent) Name() string    { return "opencode" }
func (Agent) Display() string { return "OpenCode" }
func (Agent) DefaultRoots(env agent.Env) []string {
	return []string{filepath.Join(env.Home, ".carben", "opencode")}
}
func (Agent) Remote() agent.Remote {
	return agent.Remote{Dirs: []string{".carben/opencode"}, Depth: 1, Names: []string{"ses_*.json"}}
}
func (Agent) Resume(id string) []string { return []string{"opencode", "--session", id} }
func (Agent) Descend(dir string) bool   { return dir == "" }

var sessionID = regexp.MustCompile(`^ses_[a-zA-Z0-9_-]+$`)

func (Agent) Match(rel string) bool {
	id, ok := strings.CutSuffix(rel, ".json")
	return ok && sessionID.MatchString(id)
}

type times struct{ Created, Updated, Completed json.RawMessage }
type header struct {
	ID, Title, ParentID, Directory string
	Location                       struct{ Directory string }
	Time                           times
}
type tokens struct {
	Input, Output, Reasoning int64
	Cache                    struct{ Read, Write int64 }
}
type part struct {
	Type, Text, Tool, Name, CallID, ID string
	Synthetic, Ignored                 bool
	Time                               times
	State                              struct {
		Status, Output string
		Input, Error   json.RawMessage
		Content        []struct{ Type, Text string }
	}
}

// v1 wraps each message in info and parts. v2 stores a typed message
// with user text or assistant content directly on the record.
type message struct {
	Info *struct {
		Role, ModelID string
		Tokens        tokens
		Time          times
	}
	Parts      []part
	Type, Text string
	Model      struct{ ID string }
	Tokens     tokens
	Content    []part
	Time       times
}

var errExport = errors.New("invalid OpenCode session export")

func (Agent) Parse(f agent.File, r io.Reader) ([]model.Session, error) {
	// PowerShell's UTF-8 output may start with a byte order mark.
	br := bufio.NewReader(r)
	if prefix, _ := br.Peek(3); string(prefix) == "\xef\xbb\xbf" {
		br.Discard(3)
	}
	d := json.NewDecoder(br)
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil, errExport
	}
	var s model.Session
	var info header
	var messages bool
	for d.More() {
		name, err := d.Token()
		if err != nil {
			return nil, errExport
		}
		switch name {
		case "info":
			if d.Decode(&info) != nil {
				return nil, errExport
			}
		case "messages":
			if token, err := d.Token(); messages || err != nil || token != json.Delim('[') {
				return nil, errExport
			}
			messages = true
			for d.More() {
				var m message
				if d.Decode(&m) != nil {
					return nil, errExport
				}
				m.apply(&s)
			}
			if _, err := d.Token(); err != nil {
				return nil, errExport
			}
		default:
			var skip json.RawMessage
			if d.Decode(&skip) != nil {
				return nil, errExport
			}
		}
	}
	if _, err := d.Token(); err != nil || !messages || !sessionID.MatchString(info.ID) || f.Rel != info.ID+".json" {
		return nil, errExport
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errExport
	}
	s.NativeID, s.Title, s.ParentID = info.ID, info.Title, info.ParentID
	s.Workspace = info.Location.Directory
	if s.Workspace == "" {
		s.Workspace = info.Directory
	}
	s.Touch(jsonl.Time(info.Time.Created))
	s.Touch(jsonl.Time(info.Time.Updated))
	return []model.Session{s}, nil
}

func (m *message) apply(s *model.Session) {
	if v := m.Info; v != nil {
		applyMessage(s, jsonl.Time(v.Time.Created), v.Role, v.ModelID, v.Tokens, m.Parts)
		return
	}
	t := jsonl.Time(m.Time.Created)
	if m.Type == "user" {
		s.Add(model.Message{Role: model.RoleUser, Kind: model.KindText, Time: t, Text: m.Text})
		return
	}
	applyMessage(s, t, m.Type, m.Model.ID, m.Tokens, m.Content)
}

// Both storage generations and exported transcripts use the same blocks.
func applyMessage(s *model.Session, t time.Time, role, name string, u tokens, parts []part) {
	switch role {
	case "user":
	case "assistant":
		if name != "" {
			s.Model = name
		}
		s.Use(t, model.Usage{Input: u.Input, CacheRead: u.Cache.Read, CacheWrite: u.Cache.Write, Output: u.Output + u.Reasoning})
	default:
		return
	}
	for _, p := range parts {
		if p.Ignored {
			continue
		}
		switch p.Type {
		case "text", "reasoning":
			r := role
			if p.Synthetic {
				r = model.RoleContext
			} else if p.Type == "reasoning" {
				r = model.RoleThinking
			}
			s.Add(model.Message{Role: r, Kind: model.KindText, Time: t, Text: p.Text})
		case "tool":
			p.tool(s, t)
		}
	}
}

func (p *part) tool(s *model.Session, t time.Time) {
	if created := jsonl.Time(p.Time.Created); !created.IsZero() {
		t = created
	}
	name, id := p.Tool, p.CallID
	if name == "" {
		name = p.Name
	}
	if id == "" {
		id = p.ID
	}
	m := model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: name, CallID: id, Time: t, Text: jsonl.Compact(p.State.Input)}
	if m.Text == "" {
		m.Text = "{}"
	}
	s.Add(m)
	if done := jsonl.Time(p.Time.Completed); !done.IsZero() {
		m.Time = done
	}
	m.Kind, m.Text = model.KindToolResult, p.State.Output
	if p.State.Status == "error" {
		m.Kind = model.KindError
		m.Text = jsonl.Str(p.State.Error)
		if m.Text == "" {
			m.Text = jsonl.Str(jsonl.Object(p.State.Error)["message"])
		}
	}
	if m.Text == "" {
		var lines []string
		for _, v := range p.State.Content {
			if v.Type == "text" {
				lines = append(lines, v.Text)
			}
		}
		m.Text = strings.Join(lines, "\n")
	}
	s.Add(m)
}
