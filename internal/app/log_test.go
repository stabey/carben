package app

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenLogStartsAgainPastTheLimit(t *testing.T) {
	defer log.SetOutput(os.Stderr)
	dir := t.TempDir()
	p := filepath.Join(dir, "carben.log")
	if err := os.WriteFile(p, make([]byte, maxLog+1), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := OpenLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	log.Print("started")
	f.Close()
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), "started") || len(b) > 200 {
		t.Errorf("log holds %d bytes", len(b))
	}
	if st, err := os.Stat(filepath.Join(dir, "carben.old.log")); err != nil || st.Size() != maxLog+1 {
		t.Errorf("old log kept: %v", err)
	}
}
