package nodesync

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SSHHosts returns the Host names of ~/.ssh/config and the files it
// includes, leaving out patterns, to offer when adding a node.
func SSHHosts(home string) []string {
	seen := map[string]bool{}
	readSSHConfig(filepath.Join(home, ".ssh", "config"), home, seen, 0)
	out := make([]string, 0, len(seen))
	for h := range seen {
		out = append(out, h)
	}
	sort.Strings(out)
	return out
}

func readSSHConfig(file, home string, seen map[string]bool, depth int) {
	if depth > 5 {
		return
	}
	f, err := os.Open(file)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		// "Key value", "Key=value" and "Key = value" are all allowed.
		line := strings.TrimSpace(sc.Text())
		i := strings.IndexAny(line, " \t=")
		if i < 0 || strings.HasPrefix(line, "#") {
			continue
		}
		key, rest := line[:i], strings.TrimLeft(line[i:], " \t=")
		switch strings.ToLower(key) {
		case "host":
			for _, h := range strings.Fields(rest) {
				if !strings.ContainsAny(h, "*?!") {
					seen[h] = true
				}
			}
		case "include":
			for _, pattern := range strings.Fields(rest) {
				if strings.HasPrefix(pattern, "~/") {
					pattern = filepath.Join(home, pattern[2:])
				} else if !filepath.IsAbs(pattern) {
					pattern = filepath.Join(home, ".ssh", pattern)
				}
				matches, _ := filepath.Glob(pattern)
				for _, m := range matches {
					readSSHConfig(m, home, seen, depth+1)
				}
			}
		}
	}
}
