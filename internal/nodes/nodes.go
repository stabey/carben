// Package nodes is what the app and the command line both do with the
// configured nodes: copy their sessions and keep the index's sources in
// step with their mirrors.
package nodes

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agents"
	"github.com/stabey/carben/internal/config"
	"github.com/stabey/carben/internal/indexer"
	"github.com/stabey/carben/internal/nodesync"
)

// Mirror returns the directory a node's files are copied into.
func Mirror(dataDir, name string) string { return filepath.Join(dataDir, "mirrors", name) }

// Agents returns the agents to copy from a node.
func Agents(n config.Node) []agent.Agent {
	if len(n.Agents) == 0 {
		return agents.All
	}
	var out []agent.Agent
	for _, a := range agents.All {
		for _, name := range n.Agents {
			if a.Name() == name {
				out = append(out, a)
			}
		}
	}
	return out
}

// Register makes the index's sources of other machines match the nodes'
// mirrors, dropping those of nodes no longer configured.
func Register(ix *indexer.Indexer, dataDir string, cfg config.Config) error {
	srcs, err := ix.Store.Sources()
	if err != nil {
		return err
	}
	for _, s := range srcs {
		if _, ok := cfg.Node(s.Host); !ok && s.Host != indexer.LocalHost {
			if err := ix.SetHostSources(s.Host, nil); err != nil {
				return err
			}
		}
	}
	for _, n := range cfg.Nodes {
		if err := ix.SetHostSources(n.Name, nodesync.Roots(Mirror(dataDir, n.Name), Agents(n))); err != nil {
			return err
		}
	}
	return nil
}

// Runner returns how scripts are run on n: inside a local WSL distribution
// on Windows, or over ssh.
func Runner(n config.Node) nodesync.Runner {
	if n.WSL != "" {
		return nodesync.WSL{Distro: n.WSL}
	}
	return nodesync.SSH{Dest: n.SSH}
}

// Sync copies a node's sessions into its mirror and registers the mirror's
// sources. The caller indexes them.
func Sync(ctx context.Context, ix *indexer.Indexer, dataDir string, n config.Node, progress func(nodesync.SyncProgress)) (nodesync.SyncStats, error) {
	dir := Mirror(dataDir, n.Name)
	stats, err := nodesync.Sync(ctx, Runner(n), dir, Agents(n), progress)
	if rerr := ix.SetHostSources(n.Name, nodesync.Roots(dir, Agents(n))); err == nil {
		err = rerr
	}
	return stats, err
}

// Remove forgets a node: its sources, what was indexed from them, and its
// mirror. The caller removes it from the settings.
func Remove(ix *indexer.Indexer, dataDir, name string) error {
	if err := ix.SetHostSources(name, nil); err != nil {
		return err
	}
	return os.RemoveAll(Mirror(dataDir, name))
}

// Targets returns the configured nodes by lowercase name, for building
// resume commands.
func Targets(cfg config.Config) map[string]config.Node {
	m := make(map[string]config.Node, len(cfg.Nodes))
	for _, n := range cfg.Nodes {
		m[strings.ToLower(n.Name)] = n
	}
	return m
}
