// Package workbuddy reads WorkBuddy's local JSONL files without opening
// its application database, snapshots or external tool results.
package workbuddy

import (
	"path/filepath"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agents/codebuddy"
)

type Agent struct{ codebuddy.Agent }

func (Agent) Name() string    { return "workbuddy" }
func (Agent) Display() string { return "WorkBuddy" }
func (Agent) DefaultRoots(env agent.Env) []string {
	return []string{filepath.Join(env.Home, ".workbuddy", "projects")}
}
func (Agent) Remote() agent.Remote {
	return agent.Remote{Dirs: []string{".workbuddy/projects"}, Depth: 2, Names: []string{"*.jsonl"}}
}

// The standalone codebuddy command normally reads a different profile.
func (Agent) Resume(string) []string { return nil }
