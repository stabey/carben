// Carben is a desktop app to search, read and resume the sessions of coding
// agents. See docs/DESIGN.md.
package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"

	"github.com/stabey/carben/internal/app"
	"github.com/stabey/carben/internal/paths"
	"github.com/stabey/carben/internal/uitext"
)

func main() {
	// Keep the Go runtime's idle heap compact while still allowing transient
	// spikes during large session parses.
	debug.SetMemoryLimit(64 << 20)

	if !mygo.App.RequestSingleInstanceLock() {
		return
	}

	mygo.App.SetLanguages("en", "zh-Hans")
	lib := app.NewLibrary()
	nodes := app.NewNodes(lib)
	desktop := app.NewDesktop(lib, nodes)
	mygo.Bind(lib)
	mygo.Bind(nodes)
	mygo.Bind(desktop)

	// A packaged Carben keeps all it writes in the data folder beside it;
	// development builds keep mygo's per-user directory of "Carben Dev".
	var dataErr error
	if os.Getenv(paths.EnvData) != "" || !mygo.IsDev() {
		exe, err := os.Executable()
		if err != nil {
			log.Fatal(err)
		}
		data := paths.AppData(exe, os.Getenv)
		if dataErr = paths.CheckWritable(data); dataErr == nil {
			usePortable(data)
		}
	}

	var quitting atomic.Bool
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { quitting.Store(true) })
	mygo.App.OnQuitCanceled(func() { quitting.Store(false) })
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { app.DestroyTray(desktop) })
	mygo.App.OnSecondInstance(func([]string, string) { app.ShowMain(desktop) })
	mygo.App.OnActivate(func(bool) { app.ShowMain(desktop) })
	mygo.App.OnWindowAllClosed(func() {
		if !app.HasTray(desktop) && runtime.GOOS != "darwin" {
			mygo.App.Quit()
		}
	})

	mygo.App.OnLocaleChanged(uitext.SetLocale)
	mygo.App.WhenReady(func() {
		uitext.SetLocale(mygo.App.Locale())
		if dataErr != nil {
			mygo.Dialog.Message(mygo.MessageOptions{Type: mygo.MessageError, Title: "Carben", Message: uitext.Pick("Carben 没法保存数据", "Carben cannot save data"), Detail: dataErr.Error()})
			mygo.App.Quit()
			return
		}
		dir, err := mygo.App.Path(mygo.PathUserData)
		if err != nil {
			log.Fatal(err)
		}
		shown := make(chan struct{})
		go app.Open(lib, filepath.Clean(dir), shown)
		newMainWindow := func() *mygo.Window {
			opts := mygo.WindowOptions{
				Title:           "Carben",
				Width:           1280,
				Height:          800,
				MinWidth:        760,
				MinHeight:       480,
				BackgroundColor: "light-dark(#faf9f7, #141517)", // the page's --bg in src/style.css
				StateKey:        "main",
				URL:             "/",
			}
			switch runtime.GOOS {
			case "windows":
				opts.TitleBarStyle = mygo.TitleBarHidden
				opts.HideWindowButtons = true
			case "darwin":
				opts.TitleBarStyle = mygo.TitleBarHidden
				opts.TrafficLightPosition = &mygo.Point{X: 14, Y: 13}
			}
			win := mygo.NewWindow(opts)
			win.OnClose(func(e *mygo.CloseEvent) {
				if !quitting.Load() && !app.IsReleasingMain(desktop, win) && app.ShouldHideOnClose(desktop) {
					e.PreventDefault()
					win.Hide()
					app.OnMainHidden(desktop, win)
				}
			})
			win.OnClosed(func() {
				app.OnMainClosed(desktop, win)
			})
			return win
		}
		win := newMainWindow()
		win.OnReadyToShow(sync.OnceFunc(func() { close(shown) }))
		app.SetupDesktop(desktop, win, newMainWindow)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// usePortable has the app keep its data, cache, logs, window places and, on
// Windows, the web view's storage in dir. macOS keeps a web view's storage
// in ~/Library/WebKit whatever the app asks; the page stores only a few
// view settings there.
func usePortable(dir string) {
	mygo.App.SetPath(mygo.PathUserData, dir)
	mygo.App.SetPath(mygo.PathCache, filepath.Join(dir, "cache"))
	mygo.App.SetPath(mygo.PathLogs, paths.Logs(dir))
	if runtime.GOOS == "windows" && os.Getenv("WEBVIEW2_USER_DATA_FOLDER") == "" {
		os.Setenv("WEBVIEW2_USER_DATA_FOLDER", filepath.Join(dir, "WebView2"))
	}
	// Before Run, which opens crash.log there.
	if _, err := app.OpenLog(paths.Logs(dir)); err != nil {
		log.Printf("carben: log: %v", err)
	}
	log.Printf("carben %s: data in %s", mygo.App.Version(), dir)
}
