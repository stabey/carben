package paths

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPortableRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Carben")
	for _, exe := range []string{
		filepath.Join(root, "Carben.app", "Contents", "MacOS", "Carben"), // macOS
		filepath.Join(root, "Carben.exe"),                                // Windows
		filepath.Join(root, "carben"),                                    // Linux
	} {
		if got := PortableRoot(exe); got != root {
			t.Errorf("PortableRoot(%s) = %s, want %s", exe, got, root)
		}
	}
	// A MacOS folder that is not in a bundle is just a folder.
	odd := filepath.Join(root, "Contents", "MacOS", "Carben")
	if got := PortableRoot(odd); got != filepath.Dir(odd) {
		t.Errorf("PortableRoot(%s) = %s", odd, got)
	}
}

func TestDataDirs(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Carben")
	none := func(string) string { return "" }
	if got := AppData(filepath.Join(root, "Carben.exe"), none); got != filepath.Join(root, DataFolder) {
		t.Errorf("app data %s", got)
	}
	set := func(k string) string {
		if k == EnvData {
			return "/elsewhere"
		}
		return ""
	}
	if got := AppData(filepath.Join(root, "Carben.exe"), set); got != "/elsewhere" {
		t.Errorf("app data with %s: %s", EnvData, got)
	}

	// The tool in bin of the portable folder reads the app's data.
	defer func(v string) { cliRoot = v }(cliRoot)
	cliRoot = ".."
	got, err := CLIData(filepath.Join(root, "bin", "carben"), none)
	if err != nil || filepath.Clean(got) != filepath.Join(root, DataFolder) {
		t.Errorf("tool data %s, %v", got, err)
	}
	// Run from source, it reads the development app's.
	cliRoot = ""
	if got, _ := CLIData("/tmp/go-build1/exe/carben", none); !strings.HasSuffix(got, AppName+" Dev") {
		t.Errorf("tool data from source %s", got)
	}
}

func TestCheckWritable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := CheckWritable(dir); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("left %v behind", entries)
	}
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permissions do not stop this user")
	}
	locked := t.TempDir()
	os.Chmod(locked, 0o500)
	defer os.Chmod(locked, 0o700)
	if err := CheckWritable(filepath.Join(locked, "data")); err == nil || !strings.Contains(err.Error(), "移到") {
		t.Errorf("read-only folder: %v", err)
	}
}
