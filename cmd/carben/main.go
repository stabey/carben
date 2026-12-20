// Command carben indexes and searches coding-agent sessions without the
// desktop app, from the same database.
//
//	carben [-db path] index
//	carben [-db path] search <words…>
//	carben [-db path] show <session id>
//	carben [-db path] resume <session id>
//	carben [-db path] sources
//	carben [-db path] nodes
//	carben [-db path] node add <name> <ssh destination> [agent…]
//	carben [-db path] node rm <name>
//	carben [-db path] probe <ssh destination>
//	carben [-db path] sync [name]
//
// The nodes are kept in config.json beside the database.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agents"
	"github.com/stabey/carben/internal/config"
	"github.com/stabey/carben/internal/indexer"
	"github.com/stabey/carben/internal/nodes"
	"github.com/stabey/carben/internal/nodesync"
	"github.com/stabey/carben/internal/paths"
	"github.com/stabey/carben/internal/resume"
	"github.com/stabey/carben/internal/sessions"
	"github.com/stabey/carben/internal/store"
)

func main() {
	dbPath := flag.String("db", "", "the database (default: the app's, in the data folder of the portable folder, or $CARBEN_DATA)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: carben [-db path] index | search <words> | show <id> | resume <id> | sources\n       | nodes | node add <name> <ssh|wsl:distro> [agent…] | node rm <name> | probe <ssh|wsl:distro> | sync [name]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	if *dbPath == "" {
		exe, err := os.Executable()
		check(err)
		dir, err := paths.CLIData(exe, os.Getenv)
		check(err)
		*dbPath = paths.Database(dir)
	}
	st, err := store.Open(*dbPath)
	check(err)
	defer st.Close()
	dataDir := filepath.Dir(*dbPath)
	cfg, err := config.Load(dataDir)
	check(err)
	ix := &indexer.Indexer{Store: st, Env: agent.CurrentEnv()}

	args := flag.Args()
	switch args[0] {
	case "index":
		check(ix.AddLocalSources())
		check(nodes.Register(ix, dataDir, cfg))
		index(ix)
	case "nodes":
		for _, n := range cfg.Nodes {
			agentsText := "all agents"
			if len(n.Agents) > 0 {
				agentsText = strings.Join(n.Agents, ",")
			}
			target := n.SSH
			if n.WSL != "" {
				target = "wsl:" + n.WSL
			}
			fmt.Printf("%-12s %-20s %-20s last sync %s\n", n.Name, target, agentsText, day(nodesync.LastSync(nodes.Mirror(dataDir, n.Name))))
		}
	case "node":
		switch {
		case len(args) >= 4 && args[1] == "add":
			sshTarget, wslTarget := parseTarget(args[3])
			n := config.Node{Name: args[2], SSH: sshTarget, WSL: wslTarget, Agents: args[4:]}
			check(n.Validate())
			cfg.Put(n)
			check(config.Save(dataDir, cfg))
			fmt.Printf("added %s; run carben sync %s\n", n.Name, n.Name)
		case len(args) == 3 && args[1] == "rm":
			if !cfg.Remove(args[2]) {
				check(fmt.Errorf("no node %s", args[2]))
			}
			check(config.Save(dataDir, cfg))
			check(nodes.Remove(ix, dataDir, args[2]))
			fmt.Printf("removed %s\n", args[2])
		default:
			flag.Usage()
			os.Exit(2)
		}
	case "probe":
		if len(args) != 2 {
			flag.Usage()
			os.Exit(2)
		}
		sshTarget, wslTarget := parseTarget(args[1])
		n := config.Node{Name: "probe", SSH: sshTarget, WSL: wslTarget}
		check(n.Validate())
		counts, err := nodesync.Probe(context.Background(), nodes.Runner(n), agents.All)
		check(err)
		for _, c := range counts {
			fmt.Printf("%-7s %5d files %8.1f MB\n", c.Agent, c.Files, float64(c.Bytes)/(1<<20))
		}
	case "sync":
		check(nodes.Register(ix, dataDir, cfg))
		for _, n := range cfg.Nodes {
			if len(args) > 1 && n.Name != args[1] {
				continue
			}
			last := time.Now()
			stats, err := nodes.Sync(context.Background(), ix, dataDir, n, func(p nodesync.SyncProgress) {
				if time.Since(last) > time.Second {
					last = time.Now()
					fmt.Fprintf(os.Stderr, "\r%s: %s %d/%d %.1f MB", n.Name, p.Phase, p.Done, p.Total, float64(p.Bytes)/(1<<20))
				}
			})
			fmt.Fprintln(os.Stderr)
			if err != nil {
				fmt.Fprintf(os.Stderr, "carben: %s: %v\n", n.Name, err)
				continue
			}
			fmt.Printf("%s: %d files, %d copied (%.1f MB), %d removed in %s\n", n.Name, stats.Files, stats.Fetched,
				float64(stats.Bytes)/(1<<20), stats.Removed, stats.Duration.Round(time.Millisecond))
		}
		check(ix.AddLocalSources())
		index(ix)
	case "search":
		start := time.Now()
		res, err := st.Search(strings.Join(args[1:], " "), store.Filter{}, 20)
		check(err)
		more := ""
		if res.Capped {
			more = "+"
		}
		fmt.Printf("%d%s messages in %d sessions shown (%s)\n\n", res.Messages, more, len(res.Sessions), time.Since(start).Round(time.Millisecond))
		for _, sh := range res.Sessions {
			s := sh.Session
			fmt.Printf("#%d  %s  [%s %s]  %s\n    %s  (%d hits)\n", s.ID, day(s.UpdatedAt), s.Host, s.Agent, s.Title, s.Workspace, sh.Count)
			for _, h := range sh.Hits {
				fmt.Printf("    %-9s %s\n", h.Role, h.Snippet)
			}
			fmt.Println()
		}
	case "show":
		s, err := st.Session(id(args))
		check(err)
		fmt.Printf("%s  [%s %s]  %s\n%s  %d messages  in %d / out %d tokens\n\n", day(s.UpdatedAt), s.Host, s.Agent, s.Title, s.Workspace, s.MessageCount, s.TokensIn, s.TokensOut)
		msgs, err := st.Messages(s.ID, 0, 100000)
		check(err)
		for _, m := range msgs {
			text := m.Text
			if r := []rune(text); len(r) > 300 {
				text = string(r[:300]) + "…"
			}
			fmt.Printf("[%d] %s/%s %s\n%s\n\n", m.Seq, m.Role, m.Kind, m.ToolName, text)
		}
	case "resume":
		s, err := st.Session(id(args))
		check(err)
		shell := resume.POSIX
		if runtime.GOOS == "windows" {
			shell = resume.PowerShell
		}
		cmd, err := sessions.ResumeCommand(s, shell, nodes.Targets(cfg))
		check(err)
		fmt.Println(cmd)
	case "sources":
		srcs, err := st.Sources()
		check(err)
		for _, s := range srcs {
			fmt.Printf("%-8s %-7s %s\n", s.Host, s.Agent, s.Root)
		}
	default:
		flag.Usage()
		os.Exit(2)
	}
}

func index(ix *indexer.Indexer) {
	last := time.Now()
	stats, err := ix.Run(context.Background(), func(p indexer.Progress) {
		if p.Phase == "parse" && time.Since(last) > time.Second {
			last = time.Now()
			fmt.Fprintf(os.Stderr, "\r%d/%d", p.Done, p.Total)
		}
	})
	fmt.Fprintln(os.Stderr)
	check(err)
	fmt.Printf("%d session files, %d parsed, %d removed, %d failed in %s\n",
		stats.Files, stats.Changed, stats.Removed, stats.Failed, stats.Duration.Round(time.Millisecond))
}

func id(args []string) int64 {
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "need a session id")
		os.Exit(2)
	}
	n, err := strconv.ParseInt(args[1], 10, 64)
	check(err)
	return n
}

func day(ms int64) string {
	if ms == 0 {
		return "----------"
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04")
}

func parseTarget(s string) (ssh, wsl string) {
	if len(s) >= 4 && strings.EqualFold(s[:4], "wsl:") {
		return "", s[4:]
	}
	return s, ""
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "carben:", err)
		os.Exit(1)
	}
}
