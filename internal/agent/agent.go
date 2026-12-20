// Package agent defines what Carben needs to know about a coding agent: where
// it keeps its sessions, which files are sessions, how to read them and how
// to resume one.
package agent

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/stabey/carben/internal/model"
)

// Env is the environment that default locations depend on.
type Env struct {
	Home   string
	Getenv func(string) string
	GOOS   string
}

// CurrentEnv returns the environment of this process.
func CurrentEnv() Env {
	home, _ := os.UserHomeDir()
	return Env{Home: home, Getenv: os.Getenv, GOOS: runtime.GOOS}
}

// File names a session file: the source's root directory and the file's path
// inside it, with forward slashes on every platform.
type File struct {
	Root     string
	Rel      string
	Modified time.Time // fallback for transcripts without timestamps
}

// Path returns the file's absolute path.
func (f File) Path() string { return filepath.Join(f.Root, filepath.FromSlash(f.Rel)) }

// Agent reads the sessions of one coding agent.
type Agent interface {
	// Name is the agent's identifier, as stored: "omp", "agy", "codex", "claude".
	Name() string
	// Display is the name users see.
	Display() string
	// DefaultRoots returns the directories the agent keeps sessions in on
	// this machine, whether or not they exist.
	DefaultRoots(env Env) []string
	// Descend reports whether a scan should enter a directory, given its
	// path relative to the root with forward slashes ("" is the root).
	Descend(relDir string) bool
	// Match reports whether a file, by its relative path, is a session file.
	Match(rel string) bool
	// Parse reads a session file. Most files hold one session.
	Parse(f File, r io.Reader) ([]model.Session, error)
	// Resume returns the command line that resumes a session, without the
	// change of directory. Nil means the session can only be read.
	Resume(nativeID string) []string
	// Remote says which of the agent's files to copy from another machine.
	Remote() Remote
}

// TailParser is implemented by agents whose uncompressed JSONL session files
// grow by appending lines.
type TailParser interface {
	Agent
	// ParseDelta reads JSONL lines from r (positioned at prevOffset in f).
	// When prevOffset == 0 and prevState == nil, it performs a full parse.
	// When prevOffset > 0, it restores parser state from prevState and returns
	// a model.Session carrying updated session-level metadata/totals while
	// delta.Messages and delta.Usage contain only the newly parsed items from r.
	// If incremental continuation is unsafe (e.g. NativeID changed), ok is false.
	ParseDelta(f File, r io.Reader, prevOffset int64, prevState []byte, allowValidEOF bool) (delta model.Session, nextState []byte, consumed int64, ok bool, err error)
}

// CachePurger is optionally implemented by agents that cache sidecar metadata
// files in memory across parses.
type CachePurger interface {
	PurgeCache()
}

// SessionState holds the cross-line metadata of a model.Session for
// incremental tail parsing.
type SessionState struct {
	NativeID  string `json:"id,omitempty"`
	Title     string `json:"title,omitempty"`
	Workspace string `json:"ws,omitempty"`
	StartedNs int64  `json:"st,omitempty"`
	UpdatedNs int64  `json:"up,omitempty"`
	Model     string `json:"mdl,omitempty"`
	Tier      string `json:"tier,omitempty"`
	TokensIn  int64  `json:"in,omitempty"`
	TokensOut int64  `json:"out,omitempty"`
	ParentID  string `json:"pid,omitempty"`
	Subagent  string `json:"sub,omitempty"`
}

// SaveSessionState captures the metadata and cumulative token totals of s.
func SaveSessionState(s model.Session) SessionState {
	var st, up int64
	if !s.StartedAt.IsZero() {
		st = s.StartedAt.UnixNano()
	}
	if !s.UpdatedAt.IsZero() {
		up = s.UpdatedAt.UnixNano()
	}
	return SessionState{
		NativeID:  s.NativeID,
		Title:     s.Title,
		Workspace: s.Workspace,
		StartedNs: st,
		UpdatedNs: up,
		Model:     s.Model,
		Tier:      s.Tier,
		TokensIn:  s.TokensIn,
		TokensOut: s.TokensOut,
		ParentID:  s.ParentID,
		Subagent:  s.Subagent,
	}
}

// Restore reconstructs a model.Session header (with empty Messages and Usage)
// ready to accumulate newly appended lines.
func (st SessionState) Restore() model.Session {
	var started, updated time.Time
	if st.StartedNs != 0 {
		started = time.Unix(0, st.StartedNs).UTC()
	}
	if st.UpdatedNs != 0 {
		updated = time.Unix(0, st.UpdatedNs).UTC()
	}
	return model.Session{
		NativeID:  st.NativeID,
		Title:     st.Title,
		Workspace: st.Workspace,
		StartedAt: started,
		UpdatedAt: updated,
		Model:     st.Model,
		Tier:      st.Tier,
		TokensIn:  st.TokensIn,
		TokensOut: st.TokensOut,
		ParentID:  st.ParentID,
		Subagent:  st.Subagent,
	}
}

// Remote describes where an agent keeps its files under a home directory,
// for copying them from another machine into a mirror of that home. Paths
// are relative to the home, with forward slashes.
type Remote struct {
	// Dirs are source roots. A path component may be a glob, as in
	// ".omp/profiles/*/agent/sessions".
	Dirs []string
	// Depth is the deepest a session file lies below its root: 1 for files
	// in the root itself.
	Depth int
	// Names are file name patterns, as find -name takes them, that session
	// files match. Match has the last word.
	Names []string
	// Files are other files that Parse reads, such as an index of titles.
	Files []string
}
