package sshconfig

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Every question to ssh starts a program, so a large config takes twice as long
// with twice as many of them.
func TestTakeAsksOnce(t *testing.T) {
	ssh, err := exec.LookPath("ssh")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("needs ssh and a shell")
	}
	const hosts = "Host gate gate.example.com\n  HostName gate.example.com\n  ProxyJump none\n" +
		"Host web01 web01.example.com\n  HostName web01.example.com\nHost *.example.com\n  ProxyJump gate\n"
	for name, c := range map[string]struct {
		config string
		calls  int // without repeating one: each name once per kind of config
	}{
		"second pass":    {hosts + "Match final all\n", 4},
		"no second pass": {hosts, 6},
	} {
		dir := t.TempDir()
		config, log := write(t, dir, "config", c.config), filepath.Join(dir, "log")
		wrapper := write(t, dir, "ssh", "#!/bin/sh\necho \"$*\" >> '"+log+"'\nexec "+ssh+" \"$@\"\n")
		if err := os.Chmod(wrapper, 0o700); err != nil {
			t.Fatal(err)
		}
		s, err := Take(context.Background(), config, Resolver{SSH: wrapper, Config: config})
		if err != nil || len(s.Hosts) != 2 {
			t.Fatalf("%s: %v", name, err)
		}
		if (s.ShortNames == nil) != (name == "second pass") {
			t.Errorf("%s: short names %+v", name, s.ShortNames)
		}
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(data), "\n"); n != c.calls {
			t.Errorf("%s: %d questions, want %d:\n%s", name, n, c.calls, data)
		}
	}
}

// An Include within a block applies only there, with everything in its file.
func TestNothingAlwaysAppliesInABlock(t *testing.T) {
	dir := t.TempDir()
	deep := filepath.ToSlash(filepath.Join(dir, "deep"))
	inner := filepath.ToSlash(write(t, dir, "inner", "Host *\n  Include \""+deep+"/*\"\nMatch final all\n"))
	c := load(t, write(t, dir, "config", "Host web*\n  Include \""+inner+"\"\n"))
	if c.finalPass {
		t.Error("ssh reads the config only once for most hosts")
	}
	if got := c.Included("*"); got != "" {
		t.Errorf("%s does not always apply", got)
	}
	c = load(t, write(t, dir, "config", "Include \""+inner+"\"\n"))
	if !c.finalPass || c.Included("*") == "" {
		t.Errorf("must always apply: %+v", c)
	}
}
