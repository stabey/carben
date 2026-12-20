package main

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPortableInstructions(t *testing.T) {
	for _, platform := range []string{"darwin", "windows"} {
		s := readme("1.0.0", platform)
		for _, want := range []string{"data", "会话正文", "THIRD_PARTY_NOTICES.txt"} {
			if !strings.Contains(s, want) {
				t.Errorf("%s instructions missing %q", platform, want)
			}
		}
		if strings.Contains(s, "xattr -dr") {
			t.Error("do not recommend recursively removing quarantine flags")
		}
	}
}

// An app bundle keeps its executable bit and its symbolic links through
// the copy and the archive.
func TestCopyAndZipKeepModesAndLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("modes and links of a bundle are made on macOS")
	}
	src := t.TempDir()
	bin := filepath.Join(src, "App.app", "Contents", "MacOS")
	os.MkdirAll(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "App"), []byte("#!/bin/sh\n"), 0o755)
	os.Symlink("MacOS/App", filepath.Join(src, "App.app", "Contents", "current"))

	work := t.TempDir()
	if err := copyTree(filepath.Join(src, "App.app"), filepath.Join(work, "Carben", "App.app")); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "x.zip")
	if err := zipDir(work, out); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	got := map[string]*zip.File{}
	for _, f := range zr.File {
		got[f.Name] = f
	}
	exe := got["Carben/App.app/Contents/MacOS/App"]
	if exe == nil || exe.Mode().Perm()&0o100 == 0 {
		t.Fatalf("executable entry %v", exe)
	}
	link := got["Carben/App.app/Contents/current"]
	if link == nil || link.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link entry %v", link)
	}
	r, _ := link.Open()
	target, _ := io.ReadAll(r)
	r.Close()
	if string(target) != "MacOS/App" {
		t.Errorf("link to %q", target)
	}
	if got["Carben/App.app/"] == nil {
		t.Error("directories are not in the archive")
	}
}
