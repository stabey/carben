package nodesync

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agents"
)

// local runs the scripts with this machine's sh, in a home of its own.
type local struct{ home string }

func (l local) Run(ctx context.Context, script string, stdout io.Writer, done <-chan struct{}) error {
	cmd := exec.CommandContext(ctx, "sh", "-s")
	cmd.Env = append(os.Environ(), "HOME="+l.home)
	cmd.Stdout = stdout
	return runSh(cmd, script, done)
}

// lossy runs the scripts like local, but like the OpenSSH that comes with
// Windows before 9.2 it loses what the script printed that has not been
// read yet when sh exits, and reports success all the same.
type lossy struct {
	local
	lost *atomic.Int64 // bytes lost
}

func (l lossy) Run(ctx context.Context, script string, stdout io.Writer, done <-chan struct{}) error {
	q := &queue{}
	q.more.L = &q.mu
	forwarded := make(chan struct{})
	go func() {
		q.forward(stdout)
		close(forwarded)
	}()
	err := l.local.Run(ctx, script, q, done)
	l.lost.Add(int64(q.close()))
	<-forwarded
	return err
}

// queue holds what is written to it until it is passed on, as an ssh
// client holds what has come over the connection.
type queue struct {
	mu     sync.Mutex
	more   sync.Cond
	buf    bytes.Buffer
	closed bool
}

func (q *queue) Write(p []byte) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.buf.Write(p)
	q.more.Signal()
	return len(p), nil
}

// forward passes on to w what is written to q, a piece at a time, until q
// is closed.
func (q *queue) forward(w io.Writer) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for {
		for q.buf.Len() == 0 && !q.closed {
			q.more.Wait()
		}
		if q.closed {
			return
		}
		p := bytes.Clone(q.buf.Next(4 << 10))
		q.mu.Unlock()
		w.Write(p)
		q.mu.Lock()
	}
}

// close stops forward and drops what it has not passed on, returning how
// many bytes that was.
func (q *queue) close() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.more.Signal()
	return q.buf.Len()
}

func writeAt(t *testing.T, root, rel, text string, mtime time.Time) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func mirrored(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	home := Home(dir)
	filepath.WalkDir(home, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(home, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// readMirror returns a mirrored file's text, gunzipped.
func readMirror(t *testing.T, dir, rel string) string {
	t.Helper()
	f, err := os.Open(filepath.Join(Home(dir), filepath.FromSlash(rel)+GzSuffix))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSync(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	remote := t.TempDir()
	then := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	sessions := []string{
		".omp/agent/sessions/--home-ada-my proj's--/2026-12-01T10-00-00-000Z_0001.jsonl",
		".omp/profiles/work/agent/sessions/--home-ada-w--/2026-12-01T10-00-00-000Z_0002.jsonl",
		".gemini/antigravity-cli/brain/3333/.system_generated/logs/transcript_full.jsonl",
		".gemini/antigravity-cli/history.jsonl",
		".codex/sessions/2026/12/01/rollout-2026-12-01T09-00-00-0001.jsonl",
		".codex/session_index.jsonl",
		".claude/projects/-home-ada-proj/s1.jsonl",
		".codebuddy/projects/demo/44444444-0000-4000-8000-000000000004.jsonl",
		".workbuddy/projects/demo/55555555-0000-4000-8000-000000000005.jsonl",
		".pi/agent/sessions/--demo--/2026-12-02_66666666-0000-4000-8000-000000000006.jsonl",
		".cursor/projects/demo/agent-transcripts/77777777-0000-4000-8000-000000000007/77777777-0000-4000-8000-000000000007.jsonl",
		".qwen/projects/demo/chats/88888888-0000-4000-8000-000000000008.jsonl",
		".carben/opencode/ses_demo1.json",
	}
	noise := []string{
		".local/share/opencode/opencode.db",
		".carben/opencode/auth.json",
		".cursor/projects/demo/agent-transcripts/77777777-0000-4000-8000-000000000007/88888888-0000-4000-8000-000000000008.jsonl",
		".cursor/projects/demo/state.vscdb",
		".qwen/projects/demo/chats/88888888-0000-4000-8000-000000000008.runtime.json",
		".qwen/projects/demo/other/88888888-0000-4000-8000-000000000008.jsonl",
		".gemini/oauth_creds.json", // credentials: never copied
		".gemini/antigravity-cli/brain/3333/.system_generated/logs/transcript.jsonl",
		".omp/agent/sessions/--home-ada-my proj's--/2026-12-01T10-00-00-000Z_0001/bash/1.log",
		".omp/agent/sessions/--home-ada-my proj's--/2026-12-01T10-00-00-000Z_0001/sub.jsonl",
		".claude/projects/-home-ada-proj/s1/subagents/a.jsonl",
		".claude/settings.json",
		".codebuddy/projects/demo/other.jsonl",
		".workbuddy/projects/demo/55555555-0000-4000-8000-000000000005/tool-results/output.jsonl",
		".workbuddy/workbuddy.db",
		".pi/agent/auth.json",
		".codex/auth.json",
	}
	for _, p := range append(append([]string{}, sessions...), noise...) {
		writeAt(t, remote, p, "{}\n"+p, then)
	}

	run := local{home: remote}
	all := agents.All
	probe, err := Probe(context.Background(), run, all)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, af := range probe {
		counts[af.Agent] = af.Files
	}
	wantCounts := map[string]int{
		"omp": 2, "agy": 2, "codex": 2, "claude": 1, "codebuddy": 1,
		"workbuddy": 1, "pi": 1, "qwen": 1, "cursor": 1, "opencode": 1,
	}
	if !maps.Equal(counts, wantCounts) {
		t.Errorf("probe %v, want %v", counts, wantCounts)
	}

	dir := t.TempDir()
	stats, err := Sync(context.Background(), run, dir, all, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Session files are kept gzipped; the files agents read beside them are not.
	var want []string
	for _, p := range sessions {
		if strings.HasSuffix(p, "history.jsonl") || strings.HasSuffix(p, "session_index.jsonl") {
			want = append(want, p)
		} else {
			want = append(want, p+GzSuffix)
		}
	}
	sort.Strings(want)
	if got := mirrored(t, dir); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("mirror holds\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if stats.Fetched != len(sessions) || stats.Files != len(sessions) {
		t.Errorf("first sync %+v", stats)
	}
	st, _ := os.Stat(filepath.Join(Home(dir), filepath.FromSlash(sessions[0])+GzSuffix))
	if !st.ModTime().Equal(then) {
		t.Errorf("mirror file time %v, want the other machine's %v", st.ModTime(), then)
	}

	// Nothing changed: nothing is copied.
	if stats, err = Sync(context.Background(), run, dir, all, nil); err != nil || stats.Fetched != 0 || stats.Removed != 0 {
		t.Errorf("idle sync %+v %v", stats, err)
	}

	if got := readMirror(t, dir, sessions[0]); got != "{}\n"+sessions[0] {
		t.Errorf("mirrored text %q", got)
	}

	// A file copied before mirrors were gzipped is gzipped in place, not copied again.
	gz := filepath.Join(Home(dir), filepath.FromSlash(sessions[1])+GzSuffix)
	plain := strings.TrimSuffix(gz, GzSuffix)
	if err := os.WriteFile(plain, []byte(readMirror(t, dir, sessions[1])), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Remove(gz)
	if stats, err = Sync(context.Background(), run, dir, all, nil); err != nil || stats.Fetched != 0 {
		t.Errorf("sync of an old mirror %+v %v", stats, err)
	}
	if _, err := os.Stat(plain); err == nil || readMirror(t, dir, sessions[1]) != "{}\n"+sessions[1] {
		t.Error("old copy not gzipped in place")
	}

	// One file grows, one goes: one is copied, one deleted.
	writeAt(t, remote, sessions[0], "{}\n{\"more\":1}\n", then.Add(time.Hour))
	os.Remove(filepath.Join(remote, filepath.FromSlash(sessions[6])))
	if stats, err = Sync(context.Background(), run, dir, all, nil); err != nil || stats.Fetched != 1 || stats.Removed != 1 {
		t.Errorf("sync after changes %+v %v", stats, err)
	}
	if !strings.Contains(readMirror(t, dir, sessions[0]), "more") {
		t.Error("changed file not copied")
	}

	// Asking for fewer agents drops the others' files.
	if _, err = Sync(context.Background(), run, dir, []agent.Agent{agents.Get("omp")}, nil); err != nil {
		t.Fatal(err)
	}
	if got := mirrored(t, dir); len(got) != 2 {
		t.Errorf("after narrowing to omp the mirror holds %v", got)
	}
	roots := Roots(dir, all)
	if len(roots) != 2 || roots[0].Agent != "omp" {
		t.Errorf("roots %v", roots)
	}
}

// The OpenSSH that comes with Windows loses output still on its way when
// the connection closes, which cut off the last file of every fetch.
func TestSyncReadsAllBeforeTheConnectionCloses(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	remote := t.TempDir()
	then := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	rnd := rand.New(rand.NewPCG(1, 2))
	texts := map[string]string{}
	for i := range 4 {
		var b strings.Builder
		for b.Len() < 256<<10 {
			fmt.Fprintf(&b, "{\"n\":%d}\n", rnd.Uint64())
		}
		p := fmt.Sprintf(".claude/projects/-home-ada-proj/s%d.jsonl", i)
		writeAt(t, remote, p, b.String(), then)
		texts[p] = b.String()
	}

	// sh waiting for a close that never comes fails the test, not hangs it.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var lost atomic.Int64
	dir := t.TempDir()
	stats, err := Sync(ctx, lossy{local{home: remote}, &lost}, dir, []agent.Agent{agents.Get("claude")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Fetched != len(texts) {
		t.Errorf("fetched %d files, want %d", stats.Fetched, len(texts))
	}
	for p, text := range texts {
		if readMirror(t, dir, p) != text {
			t.Errorf("%s differs from the other machine's", p)
		}
	}
	if n := lost.Load(); n != 0 {
		t.Errorf("sh exited with %d bytes of output not yet read", n)
	}
}

func TestListingKeepsOnlyAgentFiles(t *testing.T) {
	listing := strings.Join([]string{
		"A codex",
		"D .codex/sessions",
		"10 1700000000 .codex/sessions/2026/12/01/rollout-a.jsonl",
		"10 1700000000 .codex/sessions/../../.ssh/id_ed25519",
		"10 1700000000 .codex/auth.json",
		"D .ssh", // not a root of codex
		"10 1700000000 .ssh/rollout-x.jsonl",
		"F",
		"10 1700000000 .codex/session_index.jsonl",
		"10 1700000000 .codex/config.toml",
		"A nobody",
		"10 1700000000 .codex/sessions/2026/12/01/rollout-b.jsonl",
		"garbage",
	}, "\n") + "\n"
	files, complete, err := parseListing(strings.NewReader(listing), []agent.Agent{agents.Get("codex")})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for p := range files {
		got = append(got, p)
	}
	sort.Strings(got)
	if strings.Join(got, " ") != ".codex/session_index.jsonl .codex/sessions/2026/12/01/rollout-a.jsonl" || complete {
		t.Errorf("kept %v, complete %v", got, complete)
	}
}

func TestExtractWritesOnlyWhatWasAsked(t *testing.T) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	add := func(h *tar.Header, body string) {
		h.Size = int64(len(body))
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		tw.WriteHeader(h)
		tw.Write([]byte(body))
	}
	add(&tar.Header{Name: ".claude/projects/p/s.jsonl", Mode: 0o644}, "ok")
	add(&tar.Header{Name: "../escape.jsonl", Mode: 0o644}, "bad")
	add(&tar.Header{Name: ".bashrc", Mode: 0o644}, "bad")
	add(&tar.Header{Name: ".claude/projects/p/link.jsonl", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}, "")
	tw.Close()
	zw.Close()

	home := t.TempDir()
	want := map[string]entry{
		".claude/projects/p/s.jsonl":    {path: ".claude/projects/p/s.jsonl", mtime: 1700000000},
		"../escape.jsonl":               {path: "../escape.jsonl"},
		".claude/projects/p/link.jsonl": {path: ".claude/projects/p/link.jsonl"},
	}
	var done []string
	if err := extract(&buf, home, want, func(e entry) { done = append(done, e.path) }); err != nil {
		t.Fatal(err)
	}
	if strings.Join(done, ",") != ".claude/projects/p/s.jsonl" {
		t.Errorf("wrote %v", done)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(home), "escape.jsonl")); err == nil {
		t.Error("a path escaped the mirror")
	}
}

func TestSafePath(t *testing.T) {
	for p, want := range map[string]bool{
		".omp/agent/sessions/--a--/x.jsonl": true,
		"a b/c'd.jsonl":                     true,
		"":                                  false,
		"/etc/passwd":                       false,
		"a/../b":                            false,
		"../a":                              false,
		"a//b":                              false,
		"./a":                               false,
		`a\b`:                               false,
		"a\nb":                              false,
	} {
		if SafePath(p) != want {
			t.Errorf("SafePath(%q) = %v", p, !want)
		}
	}
}

func TestSSHHosts(t *testing.T) {
	home := t.TempDir()
	writeAt(t, home, ".ssh/config", "Include extra/*.conf\nHost gpu-a gpu-b\n  HostName 10.0.0.1\nHost *\n  User ada\nHost=dev-box\n# Host commented\n", time.Now())
	writeAt(t, home, ".ssh/extra/a.conf", "Host lab !lab-old\n", time.Now())
	if got := strings.Join(SSHHosts(home), " "); got != "dev-box gpu-a gpu-b lab" {
		t.Errorf("hosts %q", got)
	}
}

func TestFetchScriptQuotes(t *testing.T) {
	s := fetchScript([]string{"a b/it's.jsonl"})
	if !strings.Contains(s, `'a b/it'\''s.jsonl'`) {
		t.Errorf("script %s", s)
	}
}
