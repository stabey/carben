// Package pi reads Pi sessions using the common Pi/oh-my-pi event format.
package pi

import (
	"path/filepath"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agents/omp"
)

type Agent struct{ omp.Agent }

func (Agent) Name() string    { return "pi" }
func (Agent) Display() string { return "Pi" }
func (Agent) DefaultRoots(env agent.Env) []string {
	root := env.Getenv("PI_CODING_AGENT_DIR")
	if root == "" {
		root = filepath.Join(env.Home, ".pi", "agent")
	}
	return []string{filepath.Join(root, "sessions")}
}
func (Agent) Remote() agent.Remote {
	return agent.Remote{Dirs: []string{".pi/agent/sessions"}, Depth: 2, Names: []string{"*.jsonl"}}
}
func (Agent) Resume(id string) []string { return []string{"pi", "--session", id} }
