package config

import (
	"testing"
)

func TestValidate(t *testing.T) {
	for _, c := range []struct {
		n  Node
		ok bool
	}{
		{Node{Name: "gpu-a", SSH: "gpu-a"}, true},
		{Node{Name: "lab.2", SSH: "ada@10.0.0.2"}, true},
		{Node{Name: "ubuntu", WSL: "Ubuntu-24.04"}, true},
		{Node{Name: "debian", WSL: "root@Debian"}, true},
		{Node{Name: "local", SSH: "x"}, false},
		{Node{Name: "../x", SSH: "x"}, false},
		{Node{Name: "con", SSH: "x"}, false},
		{Node{Name: "a b", SSH: "x"}, false},
		{Node{Name: "a", SSH: "-oProxyCommand=evil"}, false},
		{Node{Name: "a", SSH: "host; rm -rf ~"}, false},
		{Node{Name: "a", SSH: ""}, false},
		{Node{Name: "a", WSL: "-e"}, false},
		{Node{Name: "a", WSL: "bad@-u"}, false},
		{Node{Name: "a", WSL: "Ubuntu; rm -rf ~"}, false},
		{Node{Name: "a", SSH: "gpu-a", WSL: "Ubuntu"}, false},
	} {
		if err := c.n.Validate(); (err == nil) != c.ok {
			t.Errorf("Validate(%+v) = %v", c.n, err)
		}
	}
}

func TestSaveLoad(t *testing.T) {
	dir := t.TempDir()
	var c Config
	c.Put(Node{Name: "gpu-a", SSH: "gpu-a", Agents: []string{"omp"}})
	c.Put(Node{Name: "GPU-A", SSH: "gpu-b"}) // names are told apart without case
	c.Put(Node{Name: "ubuntu", WSL: "Ubuntu-24.04", Agents: []string{"claude"}})
	if err := Save(dir, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil || len(got.Nodes) != 2 || got.Nodes[0].SSH != "gpu-b" || got.Nodes[1].WSL != "Ubuntu-24.04" {
		t.Errorf("loaded %+v %v", got, err)
	}
	if !got.Remove("gpu-a") || !got.Remove("ubuntu") || len(got.Nodes) != 0 {
		t.Error("Remove")
	}

	c.PutPrice(ModelPrice{Model: "custom-model", Input: 2.5, CacheRead: 0.25, CacheWrite: 3.0, Output: 10})
	c.PutPrice(ModelPrice{Model: "CUSTOM-MODEL", Input: 3.0, CacheRead: 0.3, CacheWrite: 3.5, Output: 12})
	if err := Save(dir, c); err != nil {
		t.Fatal(err)
	}
	got, err = Load(dir)
	if err != nil || len(got.Prices) != 1 || got.Prices[0].Input != 3.0 || got.Prices[0].Output != 12 {
		t.Errorf("loaded prices %+v %v", got.Prices, err)
	}
	if !got.RemovePrice("custom-model") || len(got.Prices) != 0 {
		t.Error("RemovePrice")
	}
	if err := (ModelPrice{Model: "", Input: 1}).Validate(); err == nil {
		t.Error("expected empty model validation error")
	}
	if err := (ModelPrice{Model: "m", Input: -1}).Validate(); err == nil {
		t.Error("expected negative price validation error")
	}
}

func TestCloseToTray(t *testing.T) {
	dir := t.TempDir()
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !got.KeepInTray() {
		t.Fatal("default KeepInTray() = false, want true")
	}
	off := false
	got.CloseToTray = &off
	if err := Save(dir, got); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.KeepInTray() {
		t.Fatal("loaded KeepInTray() = true after saving false, want false")
	}
	on := true
	loaded.CloseToTray = &on
	if err := Save(dir, loaded); err != nil {
		t.Fatal(err)
	}
	loaded, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.KeepInTray() {
		t.Fatal("loaded KeepInTray() = false after saving true, want true")
	}
}
