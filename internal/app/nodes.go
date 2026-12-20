package app

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/stabey/carben/internal/agent"
	"github.com/stabey/carben/internal/agents"
	"github.com/stabey/carben/internal/config"
	"github.com/stabey/carben/internal/nodes"
	"github.com/stabey/carben/internal/nodesync"
)

// NodesChanged is sent when a node is added or removed, or its sync moves on.
var NodesChanged = mygo.NewEvent[[]NodeStatus]("nodes:changed")

// syncEvery is how often the app copies the nodes' sessions while it runs.
const syncEvery = 15 * time.Minute

// NodeStatus is a node and how its copying goes.
type NodeStatus struct {
	Name      string                `json:"name"`
	SSH       string                `json:"ssh"`
	WSL       string                `json:"wsl"`
	Agents    []string              `json:"agents"` // none means all
	Syncing   bool                  `json:"syncing"`
	Progress  nodesync.SyncProgress `json:"progress"`
	LastSync  int64                 `json:"lastSync"` // Unix milliseconds of the last whole sync, 0 if none
	LastError string                `json:"lastError"`
	LastStats nodesync.SyncStats    `json:"lastStats"`
}

type nodeState struct {
	syncing   bool
	again     bool // asked to sync again while syncing
	cancel    context.CancelFunc
	done      chan struct{}
	progress  nodesync.SyncProgress
	lastSync  int64
	lastError string
	lastStats nodesync.SyncStats
}

// Nodes manages the other machines whose sessions are copied over ssh.
type Nodes struct {
	lib *Library

	mu       sync.Mutex
	dir      string // the app's data directory
	cfg      config.Config
	state    map[string]*nodeState
	lastEmit time.Time
}

// NewNodes returns the nodes of a library, ready once it is opened.
func NewNodes(lib *Library) *Nodes {
	n := &Nodes{lib: lib, state: map[string]*nodeState{}}
	lib.nodes = n
	return n
}

// load loads the settings and registers the mirrors' sources. Open calls
// it once the store is open.
func (n *Nodes) load(dir string) {
	cfg, err := config.Load(dir)
	if err != nil {
		log.Printf("carben: %v", err)
	}
	n.mu.Lock()
	n.dir, n.cfg = dir, cfg
	for _, node := range cfg.Nodes {
		n.stateOf(node.Name).lastSync = nodesync.LastSync(nodes.Mirror(dir, node.Name))
	}
	n.mu.Unlock()
	if err := nodes.Register(n.lib.ix, dir, cfg); err != nil {
		log.Printf("carben: nodes: %v", err)
	}
}

// keepSyncing copies the nodes' sessions now and every syncEvery after.
func (n *Nodes) keepSyncing() {
	for {
		n.Sync("")
		time.Sleep(syncEvery)
	}
}

func (n *Nodes) stateOf(name string) *nodeState {
	st, ok := n.state[name]
	if !ok {
		st = &nodeState{}
		n.state[name] = st
	}
	return st
}

// List returns the nodes.
func (n *Nodes) List() []NodeStatus {
	<-n.lib.ready
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.listLocked()
}

func (n *Nodes) listLocked() []NodeStatus {
	out := []NodeStatus{}
	for _, node := range n.cfg.Nodes {
		st := n.stateOf(node.Name)
		out = append(out, NodeStatus{
			Name: node.Name, SSH: node.SSH, WSL: node.WSL, Agents: append([]string{}, node.Agents...),
			Syncing: st.syncing, Progress: st.progress, LastSync: st.lastSync,
			LastError: st.lastError, LastStats: st.lastStats,
		})
	}
	return out
}

// emit tells the page how the nodes are doing; while syncs run, at most
// five times a second.
func (n *Nodes) emit(force bool) {
	n.mu.Lock()
	if !force && time.Since(n.lastEmit) < 200*time.Millisecond {
		n.mu.Unlock()
		return
	}
	n.lastEmit = time.Now()
	list := n.listLocked()
	n.mu.Unlock()
	NodesChanged.Broadcast(list)
	n.lib.notify()
}

// SSHHosts returns the hosts of ~/.ssh/config, to offer when adding a node.
func (n *Nodes) SSHHosts() []string {
	return nodesync.SSHHosts(agent.CurrentEnv().Home)
}

// WSLDistros returns the installed WSL distributions on Windows, to offer
// when adding a local WSL node. Empty on other platforms.
func (n *Nodes) WSLDistros(ctx context.Context) []string {
	return nodesync.WSLDistros(ctx)
}

// Probe counts the sessions of every agent on a machine without copying
// them, to show before it is added.
func (n *Nodes) Probe(ctx context.Context, ssh string) ([]nodesync.AgentFiles, error) {
	if err := (config.Node{Name: "probe", SSH: ssh}).Validate(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return nodesync.Probe(ctx, nodesync.SSH{Dest: ssh}, agents.All)
}

// ProbeWSL counts the sessions of every agent in a local WSL distribution
// without copying them, to show before it is added.
func (n *Nodes) ProbeWSL(ctx context.Context, wsl string) ([]nodesync.AgentFiles, error) {
	if err := (config.Node{Name: "probe", WSL: wsl}).Validate(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return nodesync.Probe(ctx, nodesync.WSL{Distro: wsl}, agents.All)
}

// Save adds a node, or changes the one of the same name, and copies its
// sessions.
func (n *Nodes) Save(node config.Node) error {
	if err := node.Validate(); err != nil {
		return err
	}
	for _, a := range node.Agents {
		if agents.Get(a) == nil {
			return errors.New("unknown agent " + a)
		}
	}
	<-n.lib.ready
	if n.lib.err != nil {
		return n.lib.err
	}
	n.mu.Lock()
	cfg := n.cfg
	if disk, err := config.Load(n.dir); err == nil {
		cfg.Prices = disk.Prices
	}
	cfg.Nodes = append([]config.Node{}, n.cfg.Nodes...)
	cfg.Put(node)
	if err := config.Save(n.dir, cfg); err != nil {
		n.mu.Unlock()
		return err
	}
	n.cfg = cfg
	n.mu.Unlock()
	n.emit(true)
	go n.syncOne(node.Name)
	return nil
}

// Remove forgets a node, its copied files and its sessions in the index.
func (n *Nodes) Remove(name string) error {
	<-n.lib.ready
	if n.lib.err != nil {
		return n.lib.err
	}
	n.mu.Lock()
	cfg := n.cfg
	if disk, err := config.Load(n.dir); err == nil {
		cfg.Prices = disk.Prices
	}
	cfg.Nodes = append([]config.Node{}, n.cfg.Nodes...)
	if !cfg.Remove(name) {
		n.mu.Unlock()
		return errors.New("no node " + name)
	}
	if err := config.Save(n.dir, cfg); err != nil {
		n.mu.Unlock()
		return err
	}
	n.cfg = cfg
	st := n.stateOf(name)
	st.again = false
	var done chan struct{}
	if st.syncing {
		st.cancel()
		done = st.done
	}
	delete(n.state, name)
	n.mu.Unlock()
	if done != nil {
		<-done // a sync stopped mid-way must not register the mirror again
	}
	err := nodes.Remove(n.lib.ix, n.dir, name)
	n.emit(true)
	go n.lib.Refresh()
	return err
}

// Sync copies a node's sessions now, or every node's when name is "". It
// returns at once; NodesChanged tells how it goes.
func (n *Nodes) Sync(name string) {
	<-n.lib.ready
	if n.lib.err != nil {
		return
	}
	n.mu.Lock()
	var names []string
	for _, node := range n.cfg.Nodes {
		if name == "" || node.Name == name {
			names = append(names, node.Name)
		}
	}
	n.mu.Unlock()
	for _, nm := range names {
		go n.syncOne(nm)
	}
}

func (n *Nodes) syncOne(name string) {
	n.mu.Lock()
	node, ok := n.cfg.Node(name)
	if !ok {
		n.mu.Unlock()
		return
	}
	st := n.stateOf(node.Name)
	if st.syncing {
		st.again = true
		n.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.syncing, st.cancel, st.done = true, cancel, make(chan struct{})
	st.progress = nodesync.SyncProgress{Phase: "list"}
	dir := n.dir
	n.mu.Unlock()
	n.emit(true)

	stats, err := nodes.Sync(ctx, n.lib.ix, dir, node, func(p nodesync.SyncProgress) {
		n.mu.Lock()
		st.progress = p
		n.mu.Unlock()
		n.emit(false)
	})
	cancel()

	n.mu.Lock()
	st.syncing, st.cancel = false, nil
	close(st.done)
	st.lastStats = stats
	st.lastError = ""
	if err != nil && !errors.Is(err, context.Canceled) {
		st.lastError = err.Error()
		log.Printf("carben: sync %s: %v", node.Name, err)
	} else if err == nil {
		st.lastSync = time.Now().UnixMilli()
	}
	again := st.again
	st.again = false
	n.mu.Unlock()
	n.emit(true)

	if stats.Fetched > 0 || stats.Removed > 0 {
		n.lib.Refresh()
	}
	if again {
		n.syncOne(name)
	}
}

// targets returns each configured node by lowercase name.
func (n *Nodes) targets() map[string]config.Node {
	if n == nil {
		return nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return nodes.Targets(n.cfg)
}

func (n *Nodes) keepInTrayNow() bool {
	if n == nil {
		return true
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg.KeepInTray()
}

func (n *Nodes) keepInTray() bool {
	if n == nil {
		return true
	}
	<-n.lib.ready
	return n.keepInTrayNow()
}

func (n *Nodes) setKeepInTray(on bool) error {
	if n == nil {
		return nil
	}
	<-n.lib.ready
	if n.lib.err != nil {
		return n.lib.err
	}
	n.mu.Lock()
	cfg := n.cfg
	if disk, err := config.Load(n.dir); err == nil {
		cfg.Prices = disk.Prices
	}
	cfg.Nodes = append([]config.Node{}, n.cfg.Nodes...)
	val := on
	cfg.CloseToTray = &val
	if err := config.Save(n.dir, cfg); err != nil {
		n.mu.Unlock()
		return err
	}
	n.cfg = cfg
	n.mu.Unlock()
	return nil
}
