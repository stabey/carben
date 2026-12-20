// Package omp reads the sessions of oh-my-pi (omp).
//
// Layout: <root>/--<encoded cwd>--/<timestamp>_<uuid>.jsonl, one session per
// file. Next to each file is a directory of the same name holding sub-agent
// transcripts, command logs and file changes; those are not read.
//
// Records, one JSON object per line, told apart by "type":
//
//   - title (always the first line): {title, updatedAt, pad}. omp rewrites
//     this line in place when the title changes, padded to keep its length.
//   - session: {id, cwd, timestamp, parentSession, continuationOf}.
//   - message: {timestamp, message: {role, content, usage, model, toolName,
//     toolCallId, isError}}. role is user, assistant, toolResult, developer,
//     custom or fileMention. content is a string or a list of parts: text
//     {text}, thinking {thinking}, toolCall {id, name, arguments}, image.
//     usage on assistant messages: {input, output, cacheRead, cacheWrite}.
//   - title_change {title}, compaction {summary}, custom_message {content,
//     display}.
//   - model_usage: background requests (titles, predictions, recaps), not
//     the conversation's own; not counted.
//   - credential_pin and the *_change settings records: ignored.
package omp

import (
	"encoding/json"
	"io"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/jsonl"
	"github.com/stabey/carben/internal/model"
)

type Agent struct{}

func (Agent) Name() string    { return "omp" }
func (Agent) Display() string { return "omp" }

func (Agent) DefaultRoots(env agent.Env) []string {
	roots := []string{filepath.Join(env.Home, ".omp", "agent", "sessions")}
	profiles, _ := filepath.Glob(filepath.Join(env.Home, ".omp", "profiles", "*", "agent", "sessions"))
	return append(roots, profiles...)
}

// Descend enters only the root and its per-directory folders.
func (Agent) Descend(relDir string) bool { return relDir == "" || !strings.Contains(relDir, "/") }

func (Agent) Match(rel string) bool {
	dir, name := path.Split(rel)
	dir = strings.TrimSuffix(dir, "/")
	return dir != "" && !strings.Contains(dir, "/") &&
		!strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".jsonl") && strings.Contains(name, "_")
}

func (Agent) Resume(id string) []string { return []string{"omp", "--resume", id} }

func (Agent) Remote() agent.Remote {
	return agent.Remote{
		Dirs:  []string{".omp/agent/sessions", ".omp/profiles/*/agent/sessions"},
		Depth: 2,
		Names: []string{"*.jsonl"},
	}
}

type record struct {
	Type      string          `json:"type"`
	Timestamp json.RawMessage `json:"timestamp"`
	// title, title_change, session
	Title string `json:"title"`
	Name  string `json:"name"`
	// session
	ID             string `json:"id"`
	Cwd            string `json:"cwd"`
	ParentSession  string `json:"parentSession"`
	ContinuationOf string `json:"continuationOf"`
	// message
	Message *struct {
		Role        string          `json:"role"`
		Content     json.RawMessage `json:"content"`
		Model       string          `json:"model"`
		Speed       string          `json:"speed"`
		ServiceTier string          `json:"serviceTier"`
		ToolName    string          `json:"toolName"`
		ToolCallID  string          `json:"toolCallId"`
		IsError     bool            `json:"isError"`
		Usage       *usage          `json:"usage"`
		Timestamp   json.RawMessage `json:"timestamp"`
		CustomType  string          `json:"customType"`
	} `json:"message"`
	// compaction
	Summary string `json:"summary"`
	// custom_message
	Content json.RawMessage `json:"content"`
	Display bool            `json:"display"`
}

type usage struct {
	Input       int64  `json:"input"`
	Output      int64  `json:"output"`
	CacheRead   int64  `json:"cacheRead"`
	CacheWrite  int64  `json:"cacheWrite"`
	Speed       string `json:"speed"`
	ServiceTier string `json:"serviceTier"`
}

type part struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Name      string          `json:"name"`
	ID        string          `json:"id"`
	Arguments json.RawMessage `json:"arguments"`
}

type parseState struct {
	Session     agent.SessionState `json:"s"`
	HeaderTitle string             `json:"ht,omitempty"`
}

// ParseHeaderTitle extracts the title from an omp first-line title record.
func ParseHeaderTitle(firstLine []byte) (string, bool) {
	var rec struct {
		Type  string `json:"type"`
		Title string `json:"title"`
	}
	if json.Unmarshal(firstLine, &rec) != nil || rec.Type != "title" {
		return "", false
	}
	return strings.TrimSpace(rec.Title), true
}

// WithHeaderTitle updates the header title inside a serialized omp parseState.
func WithHeaderTitle(prevState []byte, title string) ([]byte, bool) {
	var st parseState
	if json.Unmarshal(prevState, &st) != nil {
		return nil, false
	}
	st.HeaderTitle = title
	if title != "" {
		st.Session.Title = title
	}
	next, err := json.Marshal(st)
	if err != nil {
		return nil, false
	}
	return next, true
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
	headerTitle := ""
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
		headerTitle = st.HeaderTitle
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
		switch rec.Type {
		case "title":
			headerTitle = strings.TrimSpace(rec.Title)
		case "session":
			s.NativeID = rec.ID
			s.Workspace = rec.Cwd
			s.ParentID = rec.ParentSession
			if s.ParentID == "" {
				s.ParentID = rec.ContinuationOf
			}
			if s.Title == "" {
				s.Title = strings.TrimSpace(rec.Title)
			}
			s.Touch(t)
		case "session_info": // Pi session name
			if name := strings.TrimSpace(rec.Name); name != "" {
				s.Title = name
			}
		case "title_change":
			if v := strings.TrimSpace(rec.Title); v != "" {
				s.Title = v
			}
		case "compaction":
			s.Add(model.Message{Role: model.RoleContext, Kind: model.KindSummary, Text: rec.Summary, Time: t})
		case "custom_message":
			if rec.Display {
				s.Add(model.Message{Role: model.RoleContext, Kind: model.KindText, Text: jsonl.Str(rec.Content), Time: t})
			}
		case "message":
			if rec.Message != nil {
				addMessage(&s, rec, t)
			}
		}
		return nil
	})
	if err != nil {
		return model.Session{}, nil, consumed, false, err
	}
	if s.NativeID == "" {
		// Older files without a session record: the uuid is in the file name.
		base := strings.TrimSuffix(path.Base(f.Rel), ".jsonl")
		if i := strings.LastIndexByte(base, '_'); i >= 0 {
			s.NativeID = base[i+1:]
		}
	}
	if headerTitle != "" {
		s.Title = headerTitle // the header always holds the current title
	}
	if prevOffset > 0 && prevNativeID != "" && s.NativeID != prevNativeID {
		return model.Session{}, nil, consumed, false, nil
	}
	nextState, _ := json.Marshal(parseState{
		Session:     agent.SaveSessionState(s),
		HeaderTitle: headerTitle,
	})
	return s, nextState, consumed, true, nil
}

func addMessage(s *model.Session, rec record, t time.Time) {
	m := rec.Message
	if mt := jsonl.Time(m.Timestamp); !mt.IsZero() && t.IsZero() {
		t = mt
	}
	if m.Role == "assistant" {
		if m.Model != "" {
			s.Model = m.Model
		}
		if m.Usage != nil {
			tier := model.NormalizeTier(m.Usage.Speed)
			if tier == "" {
				tier = model.NormalizeTier(m.Usage.ServiceTier)
			}
			if tier == "" {
				tier = model.NormalizeTier(m.Speed)
			}
			if tier == "" {
				tier = model.NormalizeTier(m.ServiceTier)
			}
			s.Tier = tier
			s.Use(t, model.Usage{Input: m.Usage.Input, CacheRead: m.Usage.CacheRead, CacheWrite: m.Usage.CacheWrite, Output: m.Usage.Output})
		}
	}
	var text string
	if json.Unmarshal(m.Content, &text) == nil {
		s.Add(model.Message{Role: role(m.Role), Kind: model.KindText, Text: text, Time: t})
		return
	}
	var parts []part
	if json.Unmarshal(m.Content, &parts) != nil {
		return
	}
	if m.Role == "toolResult" {
		var b strings.Builder
		images := 0
		for _, p := range parts {
			switch p.Type {
			case "text":
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(p.Text)
			case "image":
				images++
			}
		}
		kind := model.KindToolResult
		if m.IsError {
			kind = model.KindError
		}
		text := b.String()
		if text == "" && images > 0 {
			text = "[图片]"
		}
		s.Add(model.Message{Role: model.RoleTool, Kind: kind, ToolName: m.ToolName, CallID: m.ToolCallID, Text: text, Time: t})
		return
	}
	for _, p := range parts {
		switch p.Type {
		case "text":
			s.Add(model.Message{Role: role(m.Role), Kind: model.KindText, Text: p.Text, Time: t})
		case "thinking":
			s.Add(model.Message{Role: model.RoleThinking, Kind: model.KindText, Text: p.Thinking, Time: t})
		case "toolCall":
			s.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: p.Name, CallID: p.ID, Text: jsonl.Compact(p.Arguments), Time: t})
		case "image":
			s.Add(model.Message{Role: role(m.Role), Kind: model.KindImage, Text: "[图片]", Time: t})
		}
	}
}

func role(r string) string {
	switch r {
	case "user":
		return model.RoleUser
	case "assistant":
		return model.RoleAssistant
	default: // developer, custom, fileMention
		return model.RoleContext
	}
}
