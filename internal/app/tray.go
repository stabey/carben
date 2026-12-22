package app

import (
	"fmt"
	"log"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/egoist/mygo"

	"github.com/stabey/carben/internal/indexer"
	"github.com/stabey/carben/internal/store"
	"github.com/stabey/carben/internal/trayicon"
)

// Navigate asks the main window to switch page or jump to a session.
var Navigate = mygo.NewEvent[NavTarget]("app:navigate")

// NavTarget describes where the main window should go when opened from the tray.
type NavTarget struct {
	Page        string   `json:"page"`        // "sessions", "stats", or "settings"
	SessionID   int64    `json:"sessionId"`   // > 0 to open a session
	Seq         *int     `json:"seq"`         // optional message seq to scroll to
	FocusSearch bool     `json:"focusSearch"` // focus the search box on the sessions page
	Query       string   `json:"query"`       // optional search query to run on the sessions page
	Agents      []string `json:"agents"`      // optional agent filter carried from tray
	Hosts       []string `json:"hosts"`       // optional host filter carried from tray
}

type trayRecent struct {
	ID        int64
	Title     string
	Agent     string
	Host      string
	Workspace string
}

type traySummary struct {
	English       bool
	Indexing      bool
	IndexDone     int
	IndexTotal    int
	SyncingNodes  []string
	ErrorNode     string
	NodeCount     int
	AllSyncing    bool
	TodayTurns    int
	TodaySessions int
	TodayTokens   int64
	TotalSessions int
	Recent        []trayRecent
}

// trayReleaseDelay is how long a hidden main window stays warm before its
// WebView is closed to reclaim renderer/GPU memory while Carben stays in tray.
const trayReleaseDelay = 20 * time.Second

// Desktop coordinates the system tray, its quick flyout panel, and main-window
// navigation. Exported methods on Desktop are bound to the frontend.
type Desktop struct {
	lib   *Library
	nodes *Nodes

	wake chan struct{}

	mu           sync.Mutex
	mainWin      *mygo.Window
	makeMain     func() *mygo.Window
	creatingMain bool
	releasingWin *mygo.Window
	hideTimer    *time.Timer
	tray         *mygo.Tray
	panel        *mygo.Window
	pending      *NavTarget
	uiState      string
	summary      traySummary
	stopped      bool
	quitting     bool // main thread, shared by both window close handlers
}

// NewDesktop returns a Desktop service bound to lib and nodes.
func NewDesktop(lib *Library, nodes *Nodes) *Desktop {
	d := &Desktop{
		lib:   lib,
		nodes: nodes,
		wake:  make(chan struct{}, 1),
	}
	lib.setOnUpdate(d.poke)
	mygo.App.OnLocaleChanged(func(string) { d.poke() })
	return d
}

// SaveUIState stores the main window's lightweight JSON view state in memory
// so reopening the window after tray WebView reclamation restores the exact
// page, filter, query, and open session.
func (d *Desktop) SaveUIState(state string) {
	if len(state) > 64<<10 {
		return
	}
	d.mu.Lock()
	d.uiState = state
	d.mu.Unlock()
}

// UIState returns the in-process view state saved by SaveUIState (empty on a
// fresh app launch).
func (d *Desktop) UIState() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.uiState
}

// OpenMain closes the tray flyout (if open), brings the main window to front,
// and navigates it to target.
func (d *Desktop) OpenMain(target NavTarget) {
	d.CloseTray()
	d.mu.Lock()
	cp := target
	d.pending = &cp
	d.mu.Unlock()
	ShowMain(d)
	Navigate.Broadcast(target)
}

// TakeNav returns and clears any pending navigation target queued before the
// main window mounted its listener.
func (d *Desktop) TakeNav() *NavTarget {
	d.mu.Lock()
	defer d.mu.Unlock()
	t := d.pending
	d.pending = nil
	return t
}

// CloseTray dismisses the tray flyout if it is currently open.
func (d *Desktop) CloseTray() {
	d.mu.Lock()
	p := d.panel
	d.mu.Unlock()
	if p != nil {
		p.Close()
	}
}

// SyncAndRefresh triggers a sync of all configured nodes and an incremental
// refresh of the local index.
func (d *Desktop) SyncAndRefresh() {
	if d.nodes != nil {
		go d.nodes.Sync("")
	}
	go d.lib.Refresh()
}

// CloseToTray reports whether closing the main window hides it to the tray.
func (d *Desktop) CloseToTray() bool {
	return d.nodes.keepInTray()
}

// SetCloseToTray updates whether closing the main window hides it to the tray.
func (d *Desktop) SetCloseToTray(enabled bool) error {
	return d.nodes.setKeepInTray(enabled)
}

// Language returns the preference, with an empty string for the system default.
func (d *Desktop) Language() string { return mygo.App.ChosenLocale() }

// SetLanguage applies a supported preference to all windows and future launches.
func (d *Desktop) SetLanguage(tag string) error {
	switch tag {
	case "", "en", "zh-Hans":
		mygo.App.SetLocale(tag)
		return nil
	default:
		return fmt.Errorf("unsupported language %q", tag)
	}
}

func (sum traySummary) label(zh, en string) string {
	if sum.English {
		return en
	}
	return zh
}

// Quit exits Carben cleanly.
func (d *Desktop) Quit() {
	mygo.App.Quit()
}

// SetupDesktop attaches mainWin (and a factory to recreate it after tray idle
// release) and creates the platform system tray icon. It is a package function
// rather than a method on Desktop so mygo.Bind does not expose *mygo.Window to
// the frontend.
func SetupDesktop(d *Desktop, mainWin *mygo.Window, makeMain func() *mygo.Window) {
	d.mu.Lock()
	d.mainWin = mainWin
	d.makeMain = makeMain
	d.mu.Unlock()

	isDarwin := runtime.GOOS == "darwin"
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "carben",
		Icon:           trayicon.PNG(runtime.GOOS, false),
		IconIsTemplate: isDarwin,
		ToolTip:        "Carben",
	})
	if err != nil {
		log.Printf("carben: tray: %v", err)
		return
	}
	if !isDarwin {
		applyTheme := func() {
			if err := tray.SetIcon(trayicon.PNG(runtime.GOOS, tray.Dark()), false); err != nil {
				log.Printf("carben: tray icon: %v", err)
			}
		}
		tray.OnAppearanceChange(applyTheme)
		applyTheme()
	}

	d.mu.Lock()
	d.tray = tray
	d.mu.Unlock()

	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { d.quitting = true })
	mygo.App.OnQuitCanceled(func() { d.quitting = false })
	if runtime.GOOS == "windows" {
		mainWin.OnReadyToShow(func() { d.newPanel(true) })
	}

	if runtime.GOOS == "linux" {
		tray.SetMenu(d.buildMenu(d.currentSummary()))
		tray.OnClick(func() { ToggleTray(d) })
	} else {
		tray.OnClick(func() { ToggleTray(d) })
		tray.OnRightClick(func() {
			d.CloseTray()
			menu := d.buildMenu(d.currentSummary())
			tray.SetMenu(menu)
			defer tray.SetMenu(nil)
			tray.PopUpMenu()
		})
	}

	go d.refreshLoop()
	d.poke()
}

// ShowMain restores, shows, and focuses the main window, recreating it if its
// WebView was released while hidden in the tray.
func ShowMain(d *Desktop) {
	d.mu.Lock()
	if d.stopped {
		d.mu.Unlock()
		return
	}
	if d.hideTimer != nil {
		d.hideTimer.Stop()
		d.hideTimer = nil
	}
	w := d.mainWin
	if w != nil {
		d.mu.Unlock()
		if w.IsMinimized() {
			w.Restore()
		}
		w.Show()
		w.Focus()
		return
	}
	makeMain := d.makeMain
	if makeMain == nil || d.creatingMain {
		d.mu.Unlock()
		return
	}
	d.creatingMain = true
	d.mu.Unlock()

	w = makeMain()

	d.mu.Lock()
	d.creatingMain = false
	if d.stopped {
		d.mu.Unlock()
		if w != nil {
			w.Close()
		}
		return
	}
	d.mainWin = w
	d.mu.Unlock()
	if w != nil {
		w.Show()
		w.Focus()
	}
}

// OnMainHidden starts the grace timer to release the hidden main window's
// WebView processes after idling in the tray.
func OnMainHidden(d *Desktop, win *mygo.Window) {
	d.mu.Lock()
	if d.stopped || d.mainWin != win {
		d.mu.Unlock()
		return
	}
	if d.hideTimer != nil {
		d.hideTimer.Stop()
	}
	d.hideTimer = time.AfterFunc(trayReleaseDelay, func() {
		d.releaseMain(win)
	})
	d.mu.Unlock()
}

func (d *Desktop) releaseMain(win *mygo.Window) {
	d.mu.Lock()
	if d.stopped || d.mainWin != win {
		d.mu.Unlock()
		return
	}
	d.releasingWin = win
	d.mainWin = nil
	d.hideTimer = nil
	d.mu.Unlock()

	win.Close()
	d.lib.releaseIdleMemory()
}

// IsReleasingMain reports whether win is being closed by tray idle reclamation.
func IsReleasingMain(d *Desktop, win *mygo.Window) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.releasingWin == win
}

// OnMainClosed clears references to win once it has closed.
func OnMainClosed(d *Desktop, win *mygo.Window) {
	d.mu.Lock()
	if d.hideTimer != nil {
		d.hideTimer.Stop()
		d.hideTimer = nil
	}
	if d.mainWin == win {
		d.mainWin = nil
	}
	if d.releasingWin == win {
		d.releasingWin = nil
	}
	d.mu.Unlock()
}

// ToggleTray opens the tray quick panel next to the tray icon, or closes it if
// it is already open.
func ToggleTray(d *Desktop) {
	d.mu.Lock()
	p := d.panel
	d.mu.Unlock()
	if p == nil {
		d.newPanel(false)
	} else if p.IsVisible() {
		p.Close()
	} else {
		// Recompute the tray anchor: the icon may have moved since preload.
		p.SetSize(panelWidth, panelHeight)
		p.Show()
		p.Focus()
	}
}

const panelWidth, panelHeight = 368, 492

// Called on the UI thread, either after the main page loads or by an early click.
func (d *Desktop) newPanel(hidden bool) {
	d.mu.Lock()
	tray, existing := d.tray, d.panel
	d.mu.Unlock()
	if tray == nil || existing != nil {
		return
	}

	win := mygo.NewFlyout(mygo.FlyoutOptions{
		Tray:            tray,
		Placement:       mygo.PlacementBottom,
		Gap:             8,
		Width:           panelWidth,
		Height:          panelHeight,
		Hidden:          hidden,
		Focusable:       true,
		Shadow:          true,
		Popover:         runtime.GOOS == "darwin",
		BackgroundColor: "light-dark(#faf9f7, #141517)",
		URL:             "/?tray=1",
	})
	if runtime.GOOS == "windows" {
		win.OnClose(func(e *mygo.CloseEvent) {
			if !d.quitting {
				e.PreventDefault()
				win.Hide()
			}
		})
	}
	win.OnReadyToShow(func() {
		if win.IsVisible() {
			win.Focus()
		}
	})
	d.mu.Lock()
	d.panel = win
	d.mu.Unlock()
	win.OnClosed(func() {
		d.mu.Lock()
		if d.panel == win {
			d.panel = nil
		}
		d.mu.Unlock()
	})
}

// HasTray reports whether a system tray icon is active.
func HasTray(d *Desktop) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.tray != nil
}

// ShouldHideOnClose reports without blocking whether closing the main window
// should hide it to the tray.
func ShouldHideOnClose(d *Desktop) bool {
	return !d.quitting && HasTray(d) && d.nodes.keepInTrayNow()
}

// DestroyTray removes the system tray icon during app shutdown.
func DestroyTray(d *Desktop) {
	d.mu.Lock()
	d.stopped = true
	if d.hideTimer != nil {
		d.hideTimer.Stop()
		d.hideTimer = nil
	}
	tray := d.tray
	d.tray = nil
	panel := d.panel
	d.panel = nil
	d.mu.Unlock()
	if panel != nil {
		panel.Destroy()
	}
	if tray != nil {
		tray.Destroy()
	}
}

func (d *Desktop) poke() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

func (d *Desktop) currentSummary() traySummary {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.summary
}

func (d *Desktop) refreshLoop() {
	for range d.wake {
		d.mu.Lock()
		stopped := d.stopped
		tray := d.tray
		d.mu.Unlock()
		if stopped || tray == nil {
			return
		}
		sum := d.computeSummary(time.Now())
		d.mu.Lock()
		d.summary = sum
		d.mu.Unlock()

		tray.SetToolTip(formatToolTip(sum))
		if runtime.GOOS == "linux" {
			tray.SetMenu(d.buildMenu(sum))
		}
	}
}

func (d *Desktop) computeSummary(now time.Time) traySummary {
	prev := d.currentSummary()
	sum := traySummary{
		English:       mygo.App.Locale() == "en",
		TodayTurns:    prev.TodayTurns,
		TodaySessions: prev.TodaySessions,
		TodayTokens:   prev.TodayTokens,
		TotalSessions: prev.TotalSessions,
		Recent:        prev.Recent,
	}
	st := d.lib.Status()
	sum.Indexing = st.Indexing
	if st.Indexing {
		p := d.lib.lastProgress()
		sum.IndexDone, sum.IndexTotal = p.Done, p.Total
	}
	if d.nodes != nil && st.Ready {
		list := d.nodes.List()
		sum.NodeCount = len(list)
		syncingCount := 0
		for _, n := range list {
			if n.Syncing {
				syncingCount++
				sum.SyncingNodes = append(sum.SyncingNodes, n.Name)
			}
			if n.LastError != "" && sum.ErrorNode == "" {
				sum.ErrorNode = n.Name
			}
		}
		sum.AllSyncing = sum.NodeCount > 0 && syncingCount == sum.NodeCount
	}
	if !st.Ready || st.Indexing {
		return sum
	}
	db, err := d.lib.store()
	if err != nil {
		return sum
	}
	if turns, sessions, tokens, err := db.TodaySummary(now); err == nil {
		sum.TodayTurns = turns
		sum.TodaySessions = sessions
		sum.TodayTokens = tokens
	}
	if list, total, err := db.ListSessions(store.Filter{}, 0, 5); err == nil {
		sum.TotalSessions = total
		sum.Recent = sum.Recent[:0]
		for _, s := range list {
			sum.Recent = append(sum.Recent, trayRecent{
				ID:        s.ID,
				Title:     s.Title,
				Agent:     s.Agent,
				Host:      s.Host,
				Workspace: s.Workspace,
			})
		}
	}
	return sum
}

func (d *Desktop) buildMenu(sum traySummary) *mygo.Menu {
	items := []*mygo.MenuItem{
		{
			Label: sum.label("打开 Carben", "Open Carben"),
			Click: func(*mygo.MenuItem, *mygo.Window) { ShowMain(d) },
		},
		{
			Label: sum.label("快速搜索面板", "Quick search"),
			Click: func(*mygo.MenuItem, *mygo.Window) { ToggleTray(d) },
		},
		mygo.Separator(),
		{
			Label: summaryMenuLabel(sum),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				d.OpenMain(NavTarget{Page: "stats"})
			},
		},
	}

	if len(sum.Recent) > 0 {
		sub := make([]*mygo.MenuItem, 0, len(sum.Recent))
		for _, r := range sum.Recent {
			id := r.ID
			title := strings.TrimSpace(r.Title)
			if title == "" {
				title = sum.label("（无标题）", "(Untitled)")
			}
			sub = append(sub, &mygo.MenuItem{
				Label:    truncateRunes(title, 36),
				Subtitle: recentSubtitle(r),
				Click: func(*mygo.MenuItem, *mygo.Window) {
					d.OpenMain(NavTarget{Page: "sessions", SessionID: id})
				},
			})
		}
		items = append(items, &mygo.MenuItem{
			Label:   sum.label("最近会话", "Recent sessions"),
			Submenu: sub,
		})
	}

	items = append(items, mygo.Separator())

	refreshLabel := sum.label("刷新索引", "Refresh index")
	if sum.Indexing {
		if sum.IndexTotal > 0 {
			refreshLabel = fmt.Sprintf(sum.label("正在索引 %d/%d…", "Indexing %d/%d…"), sum.IndexDone, sum.IndexTotal)
		} else {
			refreshLabel = sum.label("正在索引…", "Indexing…")
		}
	}
	items = append(items, &mygo.MenuItem{
		Label:    refreshLabel,
		Disabled: sum.Indexing,
		Click:    func(*mygo.MenuItem, *mygo.Window) { go d.lib.Refresh() },
	})

	if sum.NodeCount > 0 {
		syncLabel := sum.label("同步全部节点", "Sync all nodes")
		if sum.AllSyncing {
			syncLabel = sum.label("正在同步节点…", "Syncing nodes…")
		}
		items = append(items, &mygo.MenuItem{
			Label:    syncLabel,
			Disabled: sum.AllSyncing,
			Click:    func(*mygo.MenuItem, *mygo.Window) { go d.nodes.Sync("") },
		})
	}

	items = append(items,
		mygo.Separator(),
		&mygo.MenuItem{
			Label: sum.label("退出 Carben", "Quit Carben"),
			Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() },
		},
	)
	return mygo.NewMenu(items)
}

func recentSubtitle(r trayRecent) string {
	var parts []string
	if r.Agent != "" {
		parts = append(parts, r.Agent)
	}
	if r.Host != "" && r.Host != indexer.LocalHost {
		parts = append(parts, r.Host)
	}
	if p := shortWorkspaceName(r.Workspace); p != "" {
		parts = append(parts, p)
	}
	return strings.Join(parts, " · ")
}

func shortWorkspaceName(ws string) string {
	ws = strings.TrimSpace(ws)
	if ws == "" {
		return ""
	}
	cleaned := strings.TrimRight(ws, `/\`)
	if cleaned == "" {
		return "/"
	}
	if i := strings.LastIndexAny(cleaned, `/\`); i >= 0 && i+1 < len(cleaned) {
		return cleaned[i+1:]
	}
	return filepath.Base(cleaned)
}

// formatToolTip builds a concise status string for the system tray hover tooltip,
// guaranteed to fit comfortably within Windows's 127 UTF-16 code unit limit.
func formatToolTip(sum traySummary) string {
	var tip string
	switch {
	case sum.Indexing && sum.IndexTotal > 0:
		tip = fmt.Sprintf(sum.label("Carben · 正在索引 %d/%d", "Carben · Indexing %d/%d"), sum.IndexDone, sum.IndexTotal)
	case sum.Indexing:
		tip = sum.label("Carben · 正在扫描会话…", "Carben · Scanning sessions…")
	case len(sum.SyncingNodes) == 1:
		tip = fmt.Sprintf(sum.label("Carben · 正在同步 %s…", "Carben · Syncing %s…"), sum.SyncingNodes[0])
	case len(sum.SyncingNodes) > 1:
		tip = fmt.Sprintf(sum.label("Carben · 正在同步 %d 个节点…", "Carben · Syncing %d nodes…"), len(sum.SyncingNodes))
	case sum.ErrorNode != "":
		tip = fmt.Sprintf(sum.label("Carben · %s 同步出错", "Carben · Sync failed for %s"), sum.ErrorNode)
	case sum.TodayTurns > 0 || sum.TodayTokens > 0:
		tip = fmt.Sprintf(sum.label("Carben · 今日 %d 轮 · %d 会话 · %s tokens", "Carben · Today · Turns: %d · Sessions: %d · %s tokens"),
			sum.TodayTurns, sum.TodaySessions, formatCompactTokens(sum.TodayTokens))
	case sum.TotalSessions > 0:
		tip = fmt.Sprintf(sum.label("Carben · 共 %d 个会话", "Carben · Sessions: %d"), sum.TotalSessions)
	default:
		tip = "Carben"
	}
	return capUTF16(tip, 100)
}

func summaryMenuLabel(sum traySummary) string {
	switch {
	case sum.TodayTurns > 0 || sum.TodayTokens > 0:
		return fmt.Sprintf(sum.label("今日：%d 轮 · %d 会话 · %s tokens", "Today · Turns: %d · Sessions: %d · %s tokens"),
			sum.TodayTurns, sum.TodaySessions, formatCompactTokens(sum.TodayTokens))
	case sum.TotalSessions > 0:
		return fmt.Sprintf(sum.label("今日暂无新对话 · 共 %d 个会话", "No activity today · Sessions: %d"), sum.TotalSessions)
	default:
		return sum.label("查看统计", "View stats")
	}
}

func formatCompactTokens(n int64) string {
	short := func(v float64, unit string) string {
		if v < 10 {
			s := fmt.Sprintf("%.1f", v)
			s = strings.TrimSuffix(s, ".0")
			return s + unit
		}
		return fmt.Sprintf("%d%s", int64(math.Round(v)), unit)
	}
	switch {
	case n < 1000:
		return fmt.Sprintf("%d", n)
	case n < 1_000_000:
		return short(float64(n)/1e3, "k")
	case n < 1_000_000_000:
		return short(float64(n)/1e6, "M")
	default:
		return short(float64(n)/1e9, "B")
	}
}

func truncateRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes <= 1 {
		return "…"
	}
	return string(r[:maxRunes-1]) + "…"
}

func capUTF16(s string, maxUnits int) string {
	if len(utf16.Encode([]rune(s))) <= maxUnits {
		return s
	}
	var out []rune
	units := 0
	for _, r := range s {
		n := len(utf16.Encode([]rune{r}))
		if units+n+1 > maxUnits {
			return string(out) + "…"
		}
		out = append(out, r)
		units += n
	}
	return string(out)
}
