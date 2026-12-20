// Package agy reads the conversations of Google Antigravity CLI (agy).
//
// Layout under ~/.gemini/antigravity-cli:
//
//   - brain/<conversation id>/.system_generated/logs/transcript_full.jsonl:
//     the conversation, one step per line, appended as steps happen. Its
//     sibling transcript.jsonl is the same with long fields truncated.
//   - conversation_summaries.db (SQLite): table conversation_summaries
//     {conversation_id, title, workspace_uris (a JSON list of file:// URIs),
//     agent_name, parent_conversation_id}. Gives titles, working directories
//     and which conversations are sub-agents. It is copied before it is
//     opened, so that agy's own files are never touched.
//   - history.jsonl: {conversationId, workspace, display, timestamp} per
//     prompt; the working directory when the summaries lack one.
//   - conversations/<id>.db, and oauth_creds.json one level up: not read.
//
// A step is {step_index, type, source, status, created_at, ...}:
//
//   - USER_INPUT {content}: the user's prompt (source USER_EXPLICIT), as
//     <USER_REQUEST>words</USER_REQUEST> followed by <ADDITIONAL_METADATA>
//     and other blocks agy adds, which are context.
//   - PLANNER_RESPONSE {content, thinking, tool_calls: [{name, args}],
//     model, input_tokens, output_tokens, cache_read_tokens}.
//   - GENERIC {content, error, exit_code}: the result of a tool call. Results
//     carry no call id; they follow their PLANNER_RESPONSE's calls in order.
//   - SYSTEM_MESSAGE {content}, CHECKPOINT {content, tokens}: context.
//   - ERROR_MESSAGE {error}.
package agy

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/jsonl"
	"github.com/stabey/carben/internal/model"
)

type Agent struct{}

func (Agent) Name() string    { return "agy" }
func (Agent) Display() string { return "Antigravity" }

func (Agent) DefaultRoots(env agent.Env) []string {
	return []string{filepath.Join(env.Home, ".gemini", "antigravity-cli")}
}

// Descend walks brain/<id>/.system_generated/logs and nothing else.
func (Agent) Descend(relDir string) bool {
	if relDir == "" {
		return true
	}
	p := strings.Split(relDir, "/")
	if p[0] != "brain" || len(p) > 4 {
		return false
	}
	return len(p) < 3 || p[2] == ".system_generated" && (len(p) == 3 || p[3] == "logs")
}

func (Agent) Match(rel string) bool {
	p := strings.Split(rel, "/")
	return len(p) == 5 && p[0] == "brain" && p[2] == ".system_generated" && p[3] == "logs" && p[4] == "transcript_full.jsonl"
}

func (Agent) Resume(id string) []string { return []string{"agy", "--conversation", id} }

func (Agent) Remote() agent.Remote {
	return agent.Remote{
		Dirs:  []string{".gemini/antigravity-cli"},
		Depth: 5,
		Names: []string{"transcript_full.jsonl"},
		Files: []string{
			".gemini/antigravity-cli/history.jsonl",
			".gemini/antigravity-cli/conversation_summaries.db",
			".gemini/antigravity-cli/conversation_summaries.db-wal",
		},
	}
}

type step struct {
	Type      string          `json:"type"`
	Source    string          `json:"source"`
	CreatedAt json.RawMessage `json:"created_at"`
	Content   string          `json:"content"`
	Thinking  string          `json:"thinking"`
	Error     string          `json:"error"`
	ExitCode  *int            `json:"exit_code"`
	Model     string          `json:"model"`
	InTokens  int64           `json:"input_tokens"`
	OutTokens int64           `json:"output_tokens"`
	CacheRead int64           `json:"cache_read_tokens"`
	ToolCalls []struct {
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"tool_calls"`
}

type pendingCall struct {
	Name string `json:"n"`
	ID   string `json:"i"`
}

type parseState struct {
	Session        agent.SessionState `json:"s"`
	Calls          int                `json:"c,omitempty"`
	Pending        []pendingCall      `json:"p,omitempty"`
	SumCheckedUnix int64              `json:"sc,omitempty"`
}

func (a Agent) Parse(f agent.File, r io.Reader) ([]model.Session, error) {
	parts := strings.Split(f.Rel, "/")
	if len(parts) < 2 {
		return nil, nil
	}
	s, _, _, _, err := a.ParseDelta(f, r, 0, nil, true)
	if err != nil {
		return nil, err
	}
	return []model.Session{s}, nil
}

func (Agent) ParseDelta(f agent.File, r io.Reader, prevOffset int64, prevState []byte, allowValidEOF bool) (model.Session, []byte, int64, bool, error) {
	parts := strings.Split(f.Rel, "/")
	if len(parts) < 2 {
		return model.Session{}, nil, 0, true, nil
	}
	s := model.Session{NativeID: parts[1]}
	var pending []pendingCall // calls awaiting their results, in order
	calls := 0
	var sumChecked int64
	if prevOffset > 0 {
		if len(prevState) == 0 {
			return model.Session{}, nil, 0, false, nil
		}
		var st parseState
		if json.Unmarshal(prevState, &st) != nil {
			return model.Session{}, nil, 0, false, nil
		}
		s = st.Session.Restore()
		if s.NativeID == "" {
			s.NativeID = parts[1]
		}
		calls = st.Calls
		pending = append(pending, st.Pending...)
		sumChecked = st.SumCheckedUnix
	}
	consumed, err := jsonl.EachComplete(r, allowValidEOF, func(line []byte, oversize bool) error {
		if oversize {
			return nil
		}
		var st step
		if json.Unmarshal(line, &st) != nil {
			return nil
		}
		t := jsonl.Time(st.CreatedAt)
		switch st.Type {
		case "USER_INPUT":
			role := model.RoleUser
			if st.Source != "" && st.Source != "USER_EXPLICIT" {
				role = model.RoleContext
			}
			words, extra := splitRequest(st.Content)
			s.Add(model.Message{Role: role, Kind: model.KindText, Text: words, Time: t})
			s.Add(model.Message{Role: model.RoleContext, Kind: model.KindText, Text: extra, Time: t})
		case "PLANNER_RESPONSE":
			if st.Model != "" {
				s.Model = st.Model
			}
			s.Use(t, model.Usage{Input: st.InTokens, CacheRead: st.CacheRead, Output: st.OutTokens})
			s.Add(model.Message{Role: model.RoleThinking, Kind: model.KindText, Text: st.Thinking, Time: t})
			s.Add(model.Message{Role: model.RoleAssistant, Kind: model.KindText, Text: st.Content, Time: t})
			pending = pending[:0]
			for _, c := range st.ToolCalls {
				calls++
				id := strconv.Itoa(calls)
				pending = append(pending, pendingCall{Name: c.Name, ID: id})
				s.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: c.Name, CallID: id, Text: jsonl.Compact(c.Args), Time: t})
			}
		case "GENERIC":
			var c pendingCall
			if len(pending) > 0 {
				c, pending = pending[0], pending[1:]
			}
			text, kind := st.Content, model.KindToolResult
			if st.Error != "" {
				kind = model.KindError
				text = strings.TrimSpace(text + "\n" + st.Error)
			}
			if st.ExitCode != nil && *st.ExitCode != 0 {
				text = strings.TrimSpace(text + "\n[exit " + strconv.Itoa(*st.ExitCode) + "]")
			}
			s.Add(model.Message{Role: model.RoleTool, Kind: kind, ToolName: c.Name, CallID: c.ID, Text: text, Time: t})
		case "SYSTEM_MESSAGE":
			s.Add(model.Message{Role: model.RoleContext, Kind: model.KindText, Text: st.Content, Time: t})
		case "CHECKPOINT":
			if st.Model != "" {
				s.Model = st.Model
			}
			s.Use(t, model.Usage{Input: st.InTokens, CacheRead: st.CacheRead, Output: st.OutTokens})
			s.Add(model.Message{Role: model.RoleContext, Kind: model.KindSummary, Text: st.Content, Time: t})
		case "ERROR_MESSAGE":
			s.Add(model.Message{Role: model.RoleContext, Kind: model.KindError, Text: st.Error, Time: t})
		}
		return nil
	})
	if err != nil {
		return model.Session{}, nil, consumed, false, err
	}
	nowUnix := time.Now().Unix()
	if prevOffset == 0 || s.Title == "" || s.Workspace == "" || nowUnix-sumChecked >= 60 {
		if sum, ok := summaries.lookup(f.Root, s.NativeID); ok {
			s.Title, s.Workspace, s.ParentID, s.Subagent = sum.title, sum.workspace, sum.parent, sum.agent
			if s.ParentID != "" && s.Subagent == "" {
				s.Subagent = "subagent"
			}
		}
		if s.Workspace == "" {
			s.Workspace = workspaces.lookup(f.Root, s.NativeID)
		}
		sumChecked = nowUnix
	}
	nextState, _ := json.Marshal(parseState{
		Session:        agent.SaveSessionState(s),
		Calls:          calls,
		Pending:        pending,
		SumCheckedUnix: sumChecked,
	})
	return s, nextState, consumed, true, nil
}

func (Agent) PurgeCache() {
	summaries.mu.Lock()
	clear(summaries.roots)
	summaries.mu.Unlock()
	workspaces.mu.Lock()
	clear(workspaces.files)
	workspaces.mu.Unlock()
}

// splitRequest separates the user's words from what agy added around them.
// Text without the wrapper is all the user's.
func splitRequest(content string) (words, extra string) {
	const open, close = "<USER_REQUEST>", "</USER_REQUEST>"
	i := strings.Index(content, open)
	j := strings.LastIndex(content, close)
	if i < 0 || j < i {
		return content, ""
	}
	words = strings.TrimSpace(content[i+len(open) : j])
	extra = strings.TrimSpace(content[:i] + content[j+len(close):])
	return words, extra
}

// workspaceIndex caches history.jsonl files by path and modification time.
type workspaceIndex struct {
	mu    sync.Mutex
	files map[string]workspaceFile
}

type workspaceFile struct {
	mod time.Time
	ws  map[string]string
}

var workspaces = &workspaceIndex{files: map[string]workspaceFile{}}

func (x *workspaceIndex) lookup(root, id string) string {
	p := filepath.Join(root, "history.jsonl")
	st, err := os.Stat(p)
	if err != nil {
		return ""
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	wf, ok := x.files[p]
	if !ok || !wf.mod.Equal(st.ModTime()) {
		wf = workspaceFile{mod: st.ModTime(), ws: map[string]string{}}
		if f, err := os.Open(p); err == nil {
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 64<<10), 4<<20)
			for sc.Scan() {
				var row struct {
					ID        string `json:"conversationId"`
					Workspace string `json:"workspace"`
				}
				if json.Unmarshal(sc.Bytes(), &row) == nil && row.ID != "" && row.Workspace != "" {
					wf.ws[row.ID] = FilePath(row.Workspace)
				}
			}
			f.Close()
		}
		x.files[p] = wf
	}
	return wf.ws[id]
}
