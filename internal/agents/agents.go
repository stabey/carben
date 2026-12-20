// Package agents lists the coding agents Carben reads.
package agents

import (
	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agents/agy"
	"github.com/stabey/carben/internal/agents/claude"
	"github.com/stabey/carben/internal/agents/codebuddy"
	"github.com/stabey/carben/internal/agents/codex"
	"github.com/stabey/carben/internal/agents/cursor"
	"github.com/stabey/carben/internal/agents/omp"
	"github.com/stabey/carben/internal/agents/opencode"
	"github.com/stabey/carben/internal/agents/pi"
	"github.com/stabey/carben/internal/agents/qwen"
	"github.com/stabey/carben/internal/agents/workbuddy"
)

// All is every supported agent, in the order the interface lists them.
var All = []agent.Agent{
	omp.Agent{}, agy.Agent{}, codex.Agent{}, claude.Agent{}, codebuddy.Agent{},
	workbuddy.Agent{}, pi.Agent{}, opencode.Agent{}, cursor.Agent{}, qwen.Agent{},
}

// Get returns the agent of a name, or nil.
func Get(name string) agent.Agent {
	for _, a := range All {
		if a.Name() == name {
			return a
		}
	}
	return nil
}

// PurgeCaches releases sidecar metadata caches held in memory by agents.
func PurgeCaches() {
	for _, a := range All {
		if p, ok := a.(agent.CachePurger); ok {
			p.PurgeCache()
		}
	}
}
