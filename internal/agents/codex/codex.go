// Package codex reads the sessions of OpenAI Codex CLI.
//
// Layout: $CODEX_HOME (default ~/.codex) holds sessions/YYYY/MM/DD/
// rollout-*.jsonl and archived_sessions/rollout-*.jsonl, one session per
// file, and session_index.jsonl, whose rows {id, thread_name, updated_at}
// give sessions their titles.
//
// Records are {timestamp, type, payload}:
//
//   - session_meta: {id, cwd, timestamp, forked_from_id, parent_thread_id,
//     source, thread_source, agent_nickname}. A forked file repeats its
//     parent's meta after its own; the first wins. A source of {subagent:
//     …} marks a thread Codex started itself: a spawned helper, which has
//     an agent_nickname, or a review (thread_source guardian_review).
//   - turn_context: {model, cwd}.
//   - response_item: payload.type is message {role, content: [{type:
//     input_text|output_text, text}]}, reasoning {summary: [{text}]},
//     function_call {name, arguments}, function_call_output {output},
//     custom_tool_call {name, input}, custom_tool_call_output {output},
//     local_shell_call {action}, web_search_call {action}. User messages
//     that start with a tag such as <environment_context> or with
//     "# AGENTS.md instructions" are injected context, not the user's words.
//   - event_msg with payload.type token_count: info.total_token_usage
//     {input_tokens, output_tokens}; the last one is the session's total.
//   - world_state, compacted and others: snapshots, ignored. They can be
//     tens of megabytes on one line.
package codex

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/jsonl"
	"github.com/stabey/carben/internal/model"
)

type Agent struct{}

func (Agent) Name() string    { return "codex" }
func (Agent) Display() string { return "Codex" }

func (Agent) DefaultRoots(env agent.Env) []string {
	home := filepath.Join(env.Home, ".codex")
	if v := env.Getenv("CODEX_HOME"); v != "" {
		home = v
	}
	return []string{filepath.Join(home, "sessions"), filepath.Join(home, "archived_sessions")}
}

func (Agent) Descend(string) bool { return true }

func (Agent) Match(rel string) bool {
	name := path.Base(rel)
	return strings.HasPrefix(name, "rollout-") && strings.HasSuffix(name, ".jsonl")
}

func (Agent) Resume(id string) []string { return []string{"codex", "resume", id} }

func (Agent) Remote() agent.Remote {
	return agent.Remote{
		Dirs:  []string{".codex/sessions", ".codex/archived_sessions"},
		Depth: 4,
		Names: []string{"rollout-*.jsonl"},
		Files: []string{".codex/session_index.jsonl"},
	}
}

type envelope struct {
	Timestamp json.RawMessage `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type payload struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Cwd       string          `json:"cwd"`
	Model          string          `json:"model"`
	ServiceTier    *string         `json:"service_tier"`
	ThreadSettings *struct {
		Model       string  `json:"model"`
		ServiceTier *string `json:"service_tier"`
	} `json:"thread_settings"`
	Forked         string          `json:"forked_from_id"`
	Parent    string          `json:"parent_thread_id"`
	Source    json.RawMessage `json:"source"`
	ThreadSrc string          `json:"thread_source"`
	Nickname  string          `json:"agent_nickname"`
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	Summary   json.RawMessage `json:"summary"`
	Name      string          `json:"name"`
	CallID    string          `json:"call_id"`
	Arguments json.RawMessage `json:"arguments"`
	Input     json.RawMessage `json:"input"`
	Output    json.RawMessage `json:"output"`
	Action    json.RawMessage `json:"action"`
	Info      *struct {
		Total *tokenTotal `json:"total_token_usage"`
	} `json:"info"`
}

// tokenTotal is the running count of a session's tokens. Input includes the
// cached part.
type tokenTotal struct {
	Input      int64 `json:"input_tokens"`
	Cached     int64 `json:"cached_input_tokens"`
	CacheWrite int64 `json:"cache_write_input_tokens"`
	Output     int64 `json:"output_tokens"`
}

// since returns the tokens spent between the running counts prev and t. A
// count that went down started again from zero.
func (t tokenTotal) since(prev tokenTotal) model.Usage {
	d := tokenTotal{t.Input - prev.Input, t.Cached - prev.Cached, t.CacheWrite - prev.CacheWrite, t.Output - prev.Output}
	if d.Input < 0 || d.Cached < 0 || d.CacheWrite < 0 || d.Output < 0 {
		d = t
	}
	return model.Usage{Input: max(d.Input-d.Cached-d.CacheWrite, 0), CacheRead: d.Cached, CacheWrite: d.CacheWrite, Output: d.Output}
}

var skip = map[string]bool{"world_state": true, "compacted": true, "token_usage_record": true, "inter_agent_communication_metadata": true}

type parseState struct {
	Session  agent.SessionState `json:"s"`
	MetaSeen bool               `json:"m,omitempty"`
	Spent    tokenTotal         `json:"sp"`
}

func (a Agent) Parse(f agent.File, r io.Reader) ([]model.Session, error) {
	s, _, _, _, err := a.ParseDelta(f, r, 0, nil, true)
	if err != nil {
		return nil, err
	}
	return []model.Session{s}, nil
}

func (a Agent) ParseDelta(f agent.File, r io.Reader, prevOffset int64, prevState []byte, allowValidEOF bool) (model.Session, []byte, int64, bool, error) {
	var s model.Session
	var metaSeen bool
	var spent tokenTotal // the running count at the last token_count
	if prevOffset > 0 {
		if len(prevState) == 0 {
			return s, nil, 0, false, nil
		}
		var st parseState
		if json.Unmarshal(prevState, &st) != nil {
			return s, nil, 0, false, nil
		}
		s = st.Session.Restore()
		metaSeen = st.MetaSeen
		spent = st.Spent
	}
	consumed, err := jsonl.EachComplete(r, allowValidEOF, func(line []byte, oversize bool) error {
		if oversize || skip[jsonl.Type(line)] {
			return nil
		}
		var env envelope
		if json.Unmarshal(line, &env) != nil {
			return nil
		}
		var p payload
		if json.Unmarshal(env.Payload, &p) != nil {
			return nil
		}
		t := jsonl.Time(env.Timestamp)
		switch env.Type {
		case "session_meta":
			if !metaSeen {
				metaSeen = true
				s.NativeID, s.Workspace = p.ID, p.Cwd
				s.ParentID = p.Forked
				if s.ParentID == "" {
					s.ParentID = p.Parent
				}
				if _, ok := jsonl.Object(p.Source)["subagent"]; ok {
					s.Subagent = firstOf(p.Nickname, p.ThreadSrc, "subagent")
				}
				if p.ServiceTier != nil {
					s.Tier = model.NormalizeTier(*p.ServiceTier)
				}
			}
			s.Touch(t)
		case "turn_context":
			if p.Model != "" {
				s.Model = p.Model
			}
			if p.ServiceTier != nil {
				s.Tier = model.NormalizeTier(*p.ServiceTier)
			}
			if s.Workspace == "" {
				s.Workspace = p.Cwd
			}
		case "event_msg":
			switch p.Type {
			case "token_count":
				// Counts are running totals, sometimes repeated: spend the difference.
				if p.Info != nil && p.Info.Total != nil {
					s.Use(t, p.Info.Total.since(spent))
					spent = *p.Info.Total
				}
			case "session_configured":
				if p.Model != "" {
					s.Model = p.Model
				}
				if p.ServiceTier != nil {
					s.Tier = model.NormalizeTier(*p.ServiceTier)
				} else {
					s.Tier = ""
				}
			case "thread_settings_applied":
				if p.ThreadSettings != nil {
					if p.ThreadSettings.Model != "" {
						s.Model = p.ThreadSettings.Model
					}
					if p.ThreadSettings.ServiceTier != nil {
						s.Tier = model.NormalizeTier(*p.ThreadSettings.ServiceTier)
					} else {
						s.Tier = ""
					}
				}
			}
		case "response_item":
			addItem(&s, p, t)
		}
		return nil
	})
	if err != nil {
		return model.Session{}, nil, consumed, false, err
	}
	if s.NativeID != "" {
		if title := titles.lookup(filepath.Dir(f.Root), s.NativeID); title != "" {
			s.Title = title
		}
	}
	nextState, _ := json.Marshal(parseState{
		Session:  agent.SaveSessionState(s),
		MetaSeen: metaSeen,
		Spent:    spent,
	})
	return s, nextState, consumed, true, nil
}

func (Agent) PurgeCache() {
	titles.mu.Lock()
	clear(titles.files)
	titles.mu.Unlock()
}

var injected = regexp.MustCompile(`^(<[a-z_/][a-z0-9_]*[ >\n]|# AGENTS\.md instructions|# Files mentioned by the user)`)

func addItem(s *model.Session, p payload, t time.Time) {
	switch p.Type {
	case "message":
		for _, c := range jsonl.Array(p.Content) {
			o := jsonl.Object(c)
			text := jsonl.Str(o["text"])
			if text == "" {
				continue
			}
			role := model.RoleContext
			switch p.Role {
			case "user":
				if !injected.MatchString(strings.TrimLeft(text, " \t\r\n")) {
					role = model.RoleUser
				}
			case "assistant":
				role = model.RoleAssistant
			}
			s.Add(model.Message{Role: role, Kind: model.KindText, Text: text, Time: t})
		}
	case "reasoning":
		var parts []string
		for _, c := range jsonl.Array(p.Summary) {
			if v := jsonl.Str(jsonl.Object(c)["text"]); v != "" {
				parts = append(parts, v)
			}
		}
		s.Add(model.Message{Role: model.RoleThinking, Kind: model.KindText, Text: strings.Join(parts, "\n\n"), Time: t})
	case "function_call":
		s.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: p.Name, CallID: p.CallID, Text: jsonl.Compact(p.Arguments), Time: t})
	case "custom_tool_call":
		s.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: p.Name, CallID: p.CallID, Text: jsonl.Compact(p.Input), Time: t})
	case "local_shell_call", "web_search_call":
		s.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolCall, ToolName: strings.TrimSuffix(p.Type, "_call"), CallID: p.CallID, Text: jsonl.Compact(p.Action), Time: t})
	case "function_call_output", "custom_tool_call_output":
		s.Add(model.Message{Role: model.RoleTool, Kind: model.KindToolResult, CallID: p.CallID, Text: outputText(p.Output), Time: t})
	}
}

// outputText reads a tool output: a string, a list of content items, or an
// object with a content field.
func outputText(raw json.RawMessage) string {
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return str
	}
	if items := jsonl.Array(raw); items != nil {
		var parts []string
		for _, it := range items {
			o := jsonl.Object(it)
			if v := jsonl.Str(o["text"]); v != "" {
				parts = append(parts, v)
			} else if jsonl.Str(o["type"]) == "input_image" {
				parts = append(parts, "[图片]")
			}
		}
		return strings.Join(parts, "\n")
	}
	if o := jsonl.Object(raw); o != nil {
		return jsonl.Str(o["content"])
	}
	return ""
}

// titleIndex caches session_index.jsonl files by path and modification time.
type titleIndex struct {
	mu    sync.Mutex
	files map[string]titleFile
}

type titleFile struct {
	mod    time.Time
	titles map[string]string
}

var titles = &titleIndex{files: map[string]titleFile{}}

func (x *titleIndex) lookup(codexHome, id string) string {
	p := filepath.Join(codexHome, "session_index.jsonl")
	st, err := os.Stat(p)
	if err != nil {
		return ""
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	tf, ok := x.files[p]
	if !ok || !tf.mod.Equal(st.ModTime()) {
		tf = titleFile{mod: st.ModTime(), titles: map[string]string{}}
		if f, err := os.Open(p); err == nil {
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 64<<10), 1<<20)
			for sc.Scan() {
				var row struct {
					ID   string `json:"id"`
					Name string `json:"thread_name"`
				}
				if json.Unmarshal(sc.Bytes(), &row) == nil && row.ID != "" && row.Name != "" {
					tf.titles[row.ID] = row.Name // later rows rename
				}
			}
			f.Close()
		}
		x.files[p] = tf
	}
	return tf.titles[id]
}

func firstOf(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
