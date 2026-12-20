package nodesync

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/stabey/carben/internal/agent"
)

// The scripts run in sh on the other machine, which reads them from its
// standard input: ssh <dest> sh -s. So whatever shell the user logs in with
// only has to start sh, and nothing in them is quoted twice. They use only
// what Linux, macOS and busybox all have: find, xargs -0, stat, tar, gzip.
//
// Carben closes that input only once it has read the end of what a script
// prints (see runScript); until then sh, done with the script, waits there
// for more. So a script that cannot print its end has to exit by itself.

// statFunc defines st, which prints "size mtime path" for the NUL-separated
// paths on its input, with GNU or busybox stat, else BSD stat.
const statFunc = `if stat -c %s . >/dev/null 2>&1; then
	st() { xargs -0 -r stat -c '%s %Y %n'; }
else
	st() { xargs -0 -r stat -f '%z %m %N'; }
fi
`

// plainPath is what an agent's directory pattern may hold: it is written
// into the script unquoted, so that sh expands its globs.
var plainPath = regexp.MustCompile(`^[A-Za-z0-9._/*-]+$`)

// listScript lists the files of the agents under the home directory:
//
//	A <agent>          the agent the lines below are of
//	D <dir>            one of its roots, as its glob expanded
//	<size> <mtime> <path>
//	F                  its other files follow
//	E                  the end: the listing is whole
func listScript(ags []agent.Agent) string {
	var b strings.Builder
	b.WriteString("cd || exit 1\n")
	b.WriteString(statFunc)
	for _, a := range ags {
		r := a.Remote()
		fmt.Fprintf(&b, "printf 'A %%s\\n' %s\n", shQuote(a.Name()))
		var dirs, names []string
		for _, d := range r.Dirs {
			if plainPath.MatchString(d) {
				dirs = append(dirs, d)
			}
		}
		for _, n := range r.Names {
			names = append(names, "-name "+shQuote(n))
		}
		if len(dirs) > 0 && len(names) > 0 {
			fmt.Fprintf(&b, "for d in %s; do\n", strings.Join(dirs, " "))
			b.WriteString("\t[ -d \"$d\" ] || continue\n")
			b.WriteString("\tprintf 'D %s\\n' \"$d\"\n")
			fmt.Fprintf(&b, "\tfind -H \"$d\" -mindepth 1 -maxdepth %d -type f \\( %s \\) -print0 | st\n",
				max(1, r.Depth), strings.Join(names, " -o "))
			b.WriteString("done\n")
		}
		b.WriteString("printf 'F\\n'\n")
		if len(r.Files) > 0 {
			quoted := make([]string, len(r.Files))
			for i, f := range r.Files {
				quoted[i] = shQuote(f)
			}
			fmt.Fprintf(&b, "for f in %s; do [ -f \"$f\" ] && printf '%%s\\000' \"$f\"; done | st\n", strings.Join(quoted, " "))
		}
	}
	b.WriteString("printf 'E\\n'\n")
	return b.String()
}

// fetchScript writes a gzipped tar of the files, by their paths under the
// home directory, to its standard output. Files gone since they were listed
// are left out, with a complaint on standard error; tar then fails, as it
// does for files that grow while it reads them, so only gzip's status
// counts. If gzip fails, the stream has no end and the script exits.
func fetchScript(paths []string) string {
	var b strings.Builder
	b.WriteString("cd || exit 1\nprintf '%s\\000'")
	for _, p := range paths {
		b.WriteString(" \\\n\t")
		b.WriteString(shQuote(p))
	}
	b.WriteString(" | tar -c -f - --null -T - | gzip -1 || exit\n")
	return b.String()
}

// shQuote quotes s for sh, in single quotes; a quote inside ends them, is
// escaped with a backslash, and opens them again.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
