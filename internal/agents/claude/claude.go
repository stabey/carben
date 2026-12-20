// Package claude reads the sessions of Claude Code.
//
// Layout: ~/.claude/projects/<encoded cwd>/<session id>.jsonl, one session
// per file. Sub-agent transcripts under <session id>/subagents/ are not read.
//
// Records are told apart by "type":
//
//   - user and assistant: {sessionId, cwd, timestamp, isMeta, isSidechain,
//     message: {id, role, content, model, usage}}. content is a string or a
//     list of blocks: text, thinking, tool_use {name, input}, tool_result
//     {content, is_error}, image, and server tools (server_tool_use,
//     *_tool_result). A reply is written one block per record, each
//     repeating the reply's usage; usage counts once per message.id.
//     Meta user records and text that starts with a tag such as
//     <command-name> or <system-reminder> are context, not the user's words.
//     Sidechain records belong to sub-agents and are skipped.
//   - custom-title {customTitle}: the title the user gave; the last wins.
//   - Everything else (attachments, api-request*, file-history-*, modes…) is
//     bookkeeping and is skipped.
//
// A resumed session's file starts with a copy of the earlier session's
// records under the earlier sessionId, then continues under its own, which
// is the file's name. The whole file is one session, named by the file.
package claude

import (
	"encoding/json"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/jsonl"
	"github.com/stabey/carben/internal/model"
)

type Agent struct{}

func (Agent) Name() string    { return "claude" }
func (Agent) Display() string { return "Claude Code" }

func (Agent) DefaultRoots(env agent.Env) []string {
	home := filepath.Join(env.Home, ".claude")
	if v := env.Getenv("CLAUDE_CONFIG_DIR"); v != "" {
		home = v
	}
	return []string{filepath.Join(home, "projects")}
}

func (Agent) Descend(relDir string) bool { return relDir == "" || !strings.Contains(relDir, "/") }

func (Agent) Match(rel string) bool {
	dir, name := path.Split(rel)
	dir = strings.TrimSuffix(dir, "/")
	return dir != "" && !strings.Contains(dir, "/") && strings.HasSuffix(name, ".jsonl")
}

func (Agent) Resume(id string) []string { return []string{"claude", "--resume", id} }

func (Agent) Remote() agent.Remote {
	return agent.Remote{
		Dirs:  []string{".claude/projects"},
		Depth: 2,
		Names: []string{"*.jsonl"},
	}
}

type record struct {
	Type        string          `json:"type"`
	SessionID   string          `json:"sessionId"`
	Cwd         string          `json:"cwd"`
	Timestamp   json.RawMessage `json:"timestamp"`
	IsMeta      bool            `json:"isMeta"`
	IsSidechain bool            `json:"isSidechain"`
	CustomTitle string          `json:"customTitle"`
	Message     *struct {
		ID      string          `json:"id"`
		Role    string          `json:"role"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
		Usage   *struct {
			Input       int64  `json:"input_tokens"`
			CacheCreate int64  `json:"cache_creation_input_tokens"`
			CacheRead   int64  `json:"cache_read_input_tokens"`
			Output      int64  `json:"output_tokens"`
			Speed       string `json:"speed"`
			ServiceTier string `json:"service_tier"`
		} `json:"usage"`
	} `json:"message"`
}

type block struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Thinking string          `json:"thinking"`
	Name     string          `json:"name"`
	ID       string          `json:"id"`
	UseID    string          `json:"tool_use_id"`
	Input    json.RawMessage `json:"input"`
	Content  json.RawMessage `json:"content"`
	IsError  bool            `json:"is_error"`
}

var injected = regexp.MustCompile(`^<[a-z_/-][a-z0-9_-]*[ >\n]`)

const maxRememberedMsgIDs = 64

type parseState struct {
	Session     agent.SessionState `json:"s"`
	LastSession string             `json:"ls,omitempty"`
	CountedIDs  []string           `json:"ids,omitempty"`
}

func (a Agent) Parse(f agent.File, r io.Reader) ([]model.Session, error) {
	s, _, _, _, err := a.ParseDelta(f, r, 0, nil, true)
	if err != nil {
		return nil, err
	}
	return []model.Session{s}, nil
}

func (Agent) ParseDelta(f agent.File, r io.Reader, prevOffset int64, prevState []byte, allowValidEOF bool) (model.Session, []byte, int64, bool, error) {
	var s model.Session
	fileID := strings.TrimSuffix(path.Base(f.Rel), ".jsonl")
	counted := map[string]bool{}
	var countedOrder []string
	lastSession := ""
	prevNativeID := ""
	if prevOffset > 0 {
		if len(prevState) == 0 {
			return s, nil, 0, false, nil
		}
		var st parseState
		if json.Unmarshal(prevState, &st) != nil {
			return s, nil, 0, false, nil
		}
		s = st.Session.Restore()
		prevNativeID = s.NativeID
		lastSession = st.LastSession
		for _, id := range st.CountedIDs {
			counted[id] = true
			countedOrder = append(countedOrder, id)
		}
	}
	consumed, err := jsonl.EachComplete(r, allowValidEOF, func(line []byte, oversize bool) error {
		if oversize {
			return nil
		}
		var rec record
		if json.Unmarshal(line, &rec) != nil {
			return nil
		}
		t := jsonl.Time(rec.Timestamp)
		if rec.SessionID != "" {
			if lastSession != "" && rec.SessionID != lastSession && s.ParentID == "" {
				s.ParentID = lastSession
			}
			lastSession = rec.SessionID
		}
		switch rec.Type {
		case "custom-title":
			if v := strings.TrimSpace(rec.CustomTitle); v != "" {
				s.Title = v
			}
			return nil
		case "user", "assistant":
		default:
			return nil
		}
		if rec.IsSidechain || rec.Message == nil {
			return nil
		}
		if rec.Cwd != "" {
			s.Workspace = rec.Cwd
		}
		m := rec.Message
		if rec.Type == "assistant" {
			if m.Model != "" && m.Model != "<synthetic>" {
				s.Model = m.Model
			}
			if m.Usage != nil && !counted[m.ID] {
				counted[m.ID] = true
				countedOrder = append(countedOrder, m.ID)
				tier := model.NormalizeTier(m.Usage.Speed)
				if tier == "" {
					tier = model.NormalizeTier(m.Usage.ServiceTier)
				}
				s.Tier = tier
				s.Use(t, model.Usage{Input: m.Usage.Input, CacheRead: m.Usage.CacheRead, CacheWrite: m.Usage.CacheCreate, Output: m.Usage.Output})
			}
		}
		AddContent(&s, rec.Type, rec.IsMeta, m.Content, t)
		return nil
	})
	if err != nil {
		return model.Session{}, nil, consumed, false, err
	}
	s.NativeID = fileID
	if lastSession != "" && lastSession != fileID {
		s.NativeID = lastSession
	}
	if s.ParentID == s.NativeID {
		s.ParentID = ""
	}
	if prevOffset > 0 && prevNativeID != "" && s.NativeID != prevNativeID {
		return model.Session{}, nil, consumed, false, nil
	}
	if len(countedOrder) > maxRememberedMsgIDs {
		countedOrder = countedOrder[len(countedOrder)-maxRememberedMsgIDs:]
	}
	nextState, _ := json.Marshal(parseState{
		Session:     agent.SaveSessionState(s),
		LastSession: lastSession,
		CountedIDs:  countedOrder,
	})
	return s, nextState, consumed, true, nil
}

// AddContent decodes the text and tool blocks shared by Claude Code and Cursor.
func AddContent(s *model.Session, typ string, meta bool, content json.RawMessage, t time.Time) {
	textRole := model.RoleAssistant
	if typ == "user" {
		textRole = model.RoleUser
		if meta {
			textRole = model.RoleContext
		}
	}
	addText := func(text string) {
		role := textRole
		if role == model.RoleUser && injected.MatchString(strings.TrimLeft(text, " \t\r\n")) {
			role = model.RoleContext
		}
		s.Add(model.Message{Role: role, Kind: model.KindText, Text: text, Time: t})
	}
	var str string
	if json.Unmarshal(content, &str) == nil {
		addText(str)
		return
	}
	var blocks []block
	if json.Unmarshal(content, &blocks) != nil {
		return
	}
	for _, b := range blocks {
		switch {
		case b.Type == "text":
			addText(b.Text)
		case b.Type == "thinking":
			s.Add(model.Message{Role: model.RoleThinking, Kind: model.KindText, Text: b.Thinking, Time: t})
		case b.Type == "tool_use" || b.Type == "server_tool_use":
			s.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: b.Name, CallID: b.ID, Text: jsonl.Compact(b.Input), Time: t})
		case b.Type == "tool_result" || strings.HasSuffix(b.Type, "_tool_result"):
			kind := model.KindToolResult
			if b.IsError {
				kind = model.KindError
			}
			s.Add(model.Message{Role: model.RoleTool, Kind: kind, CallID: b.UseID, Text: resultText(b.Content), Time: t})
		case b.Type == "image":
			s.Add(model.Message{Role: textRole, Kind: model.KindImage, Text: "[图片]", Time: t})
		}
	}
}

func resultText(raw json.RawMessage) string {
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return str
	}
	var parts []string
	for _, it := range jsonl.Array(raw) {
		o := jsonl.Object(it)
		switch jsonl.Str(o["type"]) {
		case "text":
			parts = append(parts, jsonl.Str(o["text"]))
		case "image":
			parts = append(parts, "[图片]")
		}
	}
	return strings.Join(parts, "\n")
}
