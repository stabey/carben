package nodesync

import (
	"bufio"
	"io"
	"path"
	"strconv"
	"strings"

	"github.com/stabey/carben/internal/agent"
)

// entry is a file the other machine listed.
type entry struct {
	agent string
	path  string // under the home directory, with slashes
	size  int64
	mtime int64 // Unix seconds
	gz    bool  // a session file, kept gzipped in the mirror
}

// parseListing reads what listScript prints and keeps the files that the
// agents read: session files under a root, by Descend and Match, and the
// agents' other files. Whatever else the other side prints is dropped, so
// it cannot make Carben copy a file the agents do not name. complete tells
// whether the listing reached its end.
func parseListing(r io.Reader, ags []agent.Agent) (files map[string]entry, complete bool, err error) {
	byName := map[string]agent.Agent{}
	for _, a := range ags {
		byName[a.Name()] = a
	}
	files = map[string]entry{}
	var cur agent.Agent
	root := ""     // the root being listed
	other := false // listing the agent's other files
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "E":
			return files, true, nil
		case line == "F":
			root, other = "", true
			continue
		case strings.HasPrefix(line, "A "):
			cur, root, other = byName[line[2:]], "", false
			continue
		case strings.HasPrefix(line, "D "):
			root, other = "", false
			if cur != nil && rootOf(cur, line[2:]) {
				root = line[2:]
			}
			continue
		}
		if cur == nil {
			continue
		}
		e, ok := parseStat(line)
		if !ok || !SafePath(e.path) {
			continue
		}
		e.agent = cur.Name()
		switch {
		case other && isOtherFile(cur, e.path):
		case root != "" && strings.HasPrefix(e.path, root+"/") && isSession(cur, e.path[len(root)+1:]):
			e.gz = true
		default:
			continue
		}
		files[e.path] = e
	}
	return files, false, sc.Err()
}

// parseStat reads "size mtime path".
func parseStat(line string) (entry, bool) {
	f := strings.SplitN(line, " ", 3)
	if len(f) != 3 {
		return entry{}, false
	}
	size, err1 := strconv.ParseInt(f[0], 10, 64)
	mtime, err2 := strconv.ParseInt(f[1], 10, 64)
	if err1 != nil || err2 != nil || size < 0 {
		return entry{}, false
	}
	return entry{path: f[2], size: size, mtime: mtime}, true
}

// rootOf reports whether dir is one of the agent's roots.
func rootOf(a agent.Agent, dir string) bool {
	for _, pattern := range a.Remote().Dirs {
		if ok, _ := path.Match(pattern, dir); ok {
			return SafePath(dir)
		}
	}
	return false
}

func isOtherFile(a agent.Agent, p string) bool {
	for _, f := range a.Remote().Files {
		if f == p {
			return true
		}
	}
	return false
}

// isSession reports whether a file, by its path in a root, is one a scan
// of the root would read.
func isSession(a agent.Agent, rel string) bool {
	parts := strings.Split(rel, "/")
	for i := range parts {
		if !a.Descend(strings.Join(parts[:i], "/")) {
			return false
		}
	}
	return a.Match(rel)
}
