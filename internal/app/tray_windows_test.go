//go:build traytest

package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"github.com/stabey/carben/internal/store"
)

// Run after bun run build:web, on an interactive Windows desktop. MyGo's
// event loop must run on the main goroutine, not the test goroutine.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "carben-tray-")
	if err != nil {
		panic(err)
	}
	os.Setenv("WEBVIEW2_USER_DATA_FOLDER", dir)
	mygo.SetFrontend(os.DirFS(filepath.Join("..", "..", "dist")))
	code := 1
	mygo.App.WhenReady(func() {
		go func() {
			code = m.Run()
			mygo.App.Quit()
		}()
	})
	if err := mygo.App.Run(); err != nil {
		panic(err)
	}
	os.RemoveAll(dir)
	os.Exit(code)
}

func TestTrayWarmReopen(t *testing.T) {
	lib := NewLibrary()
	db, err := store.Open(filepath.Join(t.TempDir(), "tray.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	lib.st = db
	close(lib.ready)
	nodes := NewNodes(lib)
	d := NewDesktop(lib, nodes)
	mygo.Bind(lib)
	mygo.Bind(nodes)
	mygo.Bind(d)
	main := mygo.NewWindow(mygo.WindowOptions{Hidden: true, URL: "about:blank"})
	defer main.Destroy()
	SetupDesktop(d, main, nil)
	defer DestroyTray(d)
	deadline := time.Now().Add(10 * time.Second)
	var panel *mygo.Window
	for time.Now().Before(deadline) {
		d.mu.Lock()
		panel = d.panel
		d.mu.Unlock()
		if panel != nil {
			if ready, _ := panel.Page().Eval(`!!document.querySelector('.tray-list')`); ready == true {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if panel == nil || panel.IsVisible() {
		t.Fatal("expected a preloaded hidden panel")
	}
	for range 2 {
		start := time.Now()
		ToggleTray(d)
		if !panel.IsVisible() {
			t.Fatal("did not show the preloaded panel")
		}
		if ready, err := panel.Page().Eval(`!!document.querySelector('.tray-list')`); err != nil || ready != true {
			t.Fatalf("list not ready on show: %v, %v", ready, err)
		}
		t.Log("show through list DOM check:", time.Since(start))
		if path := os.Getenv("CARBEN_TRAY_SCREENSHOT"); path != "" {
			image, err := panel.CapturePage()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, image, 0600); err != nil {
				t.Fatal(err)
			}
		}
		panel.Close()
		if panel.IsDestroyed() || panel.IsVisible() {
			t.Fatal("dismissal should hide rather than destroy the panel")
		}
	}
}
