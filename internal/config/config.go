// Package config keeps the user's settings: the nodes to copy sessions
// from. They live in a file of their own beside the database, because the
// database can be dropped and rebuilt at any time.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/stabey/carben/internal/uitext"
)

// Node is another environment whose sessions are copied into a local mirror:
// either a remote machine reached over ssh, or a local WSL distribution on
// Windows.
type Node struct {
	// Name is how the app shows the machine and the host of its sessions.
	Name string `json:"name"`
	// SSH is the destination given to ssh: a Host of ~/.ssh/config, or
	// user@host. Mutually exclusive with WSL.
	SSH string `json:"ssh,omitempty"`
	// WSL is a local WSL distribution on Windows, e.g. "Ubuntu" or
	// "user@Ubuntu". Mutually exclusive with SSH.
	WSL string `json:"wsl,omitempty"`
	// Agents are the agents to copy; none means all.
	Agents []string `json:"agents"`
}

// ModelPrice overrides or defines the USD price per 1M tokens for a model.
type ModelPrice struct {
	Model      string  `json:"model"`
	Input      float64 `json:"input"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
	Output     float64 `json:"output"`
}

// Validate checks a custom model price before it is saved.
func (p ModelPrice) Validate() error {
	if strings.TrimSpace(p.Model) == "" {
		return errors.New(uitext.Pick("请填写模型名称", "Enter a model name"))
	}
	for _, v := range []float64{p.Input, p.CacheRead, p.CacheWrite, p.Output} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return errors.New(uitext.Pick("单价必须是非负数字（USD / 1M tokens）", "Prices must be nonnegative numbers (USD per million tokens)"))
		}
	}
	return nil
}

// Config is the user's settings.
type Config struct {
	Nodes       []Node       `json:"nodes"`
	Prices      []ModelPrice `json:"prices,omitempty"`
	CloseToTray *bool        `json:"closeToTray,omitempty"`
}

// KeepInTray reports whether closing the main window hides it to the tray
// instead of quitting the app (true by default).
func (c Config) KeepInTray() bool {
	return c.CloseToTray == nil || *c.CloseToTray
}

const fileName = "config.json"

// Load reads the settings in dir. A missing file is empty settings.
func Load(dir string) (Config, error) {
	var c Config
	b, err := os.ReadFile(filepath.Join(dir, fileName))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", fileName, err)
	}
	return c, nil
}

// Save writes the settings to dir, replacing the file whole.
func Save(dir string, c Config) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if c.Nodes == nil {
		c.Nodes = []Node{}
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, fileName+".*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, fileName))
}

// Node returns the node of a name.
func (c Config) Node(name string) (Node, bool) {
	for _, n := range c.Nodes {
		if strings.EqualFold(n.Name, name) {
			return n, true
		}
	}
	return Node{}, false
}

// Put adds a node, or replaces the one of the same name.
func (c *Config) Put(n Node) {
	for i := range c.Nodes {
		if strings.EqualFold(c.Nodes[i].Name, n.Name) {
			c.Nodes[i] = n
			return
		}
	}
	c.Nodes = append(c.Nodes, n)
}

// Remove drops the node of a name, and reports whether there was one.
func (c *Config) Remove(name string) bool {
	for i := range c.Nodes {
		if strings.EqualFold(c.Nodes[i].Name, name) {
			c.Nodes = append(c.Nodes[:i], c.Nodes[i+1:]...)
			return true
		}
	}
	return false
}

// PutPrice adds or replaces a custom model price (matching model name without case).
func (c *Config) PutPrice(p ModelPrice) {
	p.Model = strings.TrimSpace(p.Model)
	for i := range c.Prices {
		if strings.EqualFold(c.Prices[i].Model, p.Model) {
			c.Prices[i] = p
			return
		}
	}
	c.Prices = append(c.Prices, p)
}

// RemovePrice drops the custom price for model, reporting whether there was one.
func (c *Config) RemovePrice(model string) bool {
	model = strings.TrimSpace(model)
	for i := range c.Prices {
		if strings.EqualFold(c.Prices[i].Model, model) {
			c.Prices = append(c.Prices[:i], c.Prices[i+1:]...)
			return true
		}
	}
	return false
}

var (
	nameRE      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
	sshRE       = regexp.MustCompile(`^[A-Za-z0-9_.%+@:\[\]-]{1,255}$`)
	wslDistroRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]{0,127}$`)
	wslUserRE   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,31}$`)
	// Names Windows will not give a file or directory.
	reserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\..*)?$`)
)

// SplitWSL parses a WSL node spec ("Ubuntu" or "user@Ubuntu") and reports
// whether its characters are safe to pass to wsl.exe.
func SplitWSL(spec string) (distro, user string, ok bool) {
	if u, d, hasAt := strings.Cut(spec, "@"); hasAt {
		if !wslUserRE.MatchString(u) || !wslDistroRE.MatchString(d) {
			return "", "", false
		}
		return d, u, true
	}
	if !wslDistroRE.MatchString(spec) {
		return "", "", false
	}
	return spec, "", true
}

// Validate checks a node before it is saved. Its name names a directory and
// its target is passed to ssh or wsl.exe, so both are kept to plain characters.
func (n Node) Validate() error {
	switch {
	case !nameRE.MatchString(n.Name) || reserved.MatchString(n.Name) || strings.HasSuffix(n.Name, "."):
		return fmt.Errorf(uitext.Pick("节点名 %q 只能用字母、数字和 . _ -，以字母或数字开头", "Node name %q must start with a letter or digit and contain only letters, digits, dots, underscores and hyphens"), n.Name)
	case strings.EqualFold(n.Name, "local"):
		return errors.New(uitext.Pick(`"local" 是本机的名字`, "\"local\" is reserved for this machine"))
	case n.SSH != "" && n.WSL != "":
		return errors.New(uitext.Pick("节点不能同时设置 ssh 和 wsl", "Choose either SSH or WSL for this node"))
	case n.SSH == "" && n.WSL == "":
		return errors.New(uitext.Pick("请填写 ssh 目标或 WSL 发行版", "Enter an SSH host or WSL distribution"))
	case n.WSL != "":
		if _, _, ok := SplitWSL(n.WSL); !ok {
			return fmt.Errorf(uitext.Pick("WSL 发行版 %q 不对：填发行版名（如 Ubuntu）或 user@发行版", "Invalid WSL distribution %q. Enter a distribution name (e.g. Ubuntu) or user@distribution"), n.WSL)
		}
	case !sshRE.MatchString(n.SSH) || strings.HasPrefix(n.SSH, "-"):
		return fmt.Errorf(uitext.Pick("ssh 目标 %q 不对：填 ~/.ssh/config 里的 Host，或 user@host", "Invalid SSH destination %q. Enter a Host from ~/.ssh/config or user@host"), n.SSH)
	}
	return nil
}
