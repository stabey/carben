package nodes

import (
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/config"
	"github.com/stabey/carben/internal/indexer"
	"github.com/stabey/carben/internal/nodesync"
	"github.com/stabey/carben/internal/store"
)

func TestRegisterAndRemove(t *testing.T) {
	data := t.TempDir()
	mirror := Mirror(data, "gpu-a")
	// Mirrors keep session files gzipped.
	p := filepath.Join(nodesync.Home(mirror), ".claude", "projects", "-home-ada-proj", "s1.jsonl"+nodesync.GzSuffix)
	os.MkdirAll(filepath.Dir(p), 0o755)
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write([]byte(`{"type":"user","sessionId":"s1","cwd":"/home/ada/proj","timestamp":"2026-12-02T09:00:00Z","message":{"role":"user","content":"远端的会话"}}` + "\n"))
	zw.Close()
	os.WriteFile(p, gz.Bytes(), 0o644)

	st, err := store.Open(filepath.Join(data, "carben.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ix := &indexer.Indexer{Store: st, Env: agent.Env{Home: t.TempDir(), Getenv: func(string) string { return "" }}}
	cfg := config.Config{Nodes: []config.Node{{Name: "gpu-a", SSH: "gpu-a", Agents: []string{"claude"}}}}
	if err := Register(ix, data, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	r, err := st.Search("远端", store.Filter{}, 10)
	if err != nil || len(r.Sessions) != 1 {
		t.Fatalf("search %+v %v", r, err)
	}
	if s := r.Sessions[0].Session; s.Host != "gpu-a" || s.Workspace != "/home/ada/proj" {
		t.Errorf("session %+v", s)
	}

	// A node no longer configured loses its sessions.
	if err := Register(ix, data, config.Config{}); err != nil {
		t.Fatal(err)
	}
	if r, _ := st.Search("远端", store.Filter{}, 10); len(r.Sessions) != 0 {
		t.Error("sessions of a removed node are still found")
	}
	if err := Remove(ix, data, "gpu-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mirror); !os.IsNotExist(err) {
		t.Error("mirror left behind")
	}
}
