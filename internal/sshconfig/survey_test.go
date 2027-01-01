package sshconfig

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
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

// A jump host has one row, even if the config calls it by its short and its full name.
func TestJumpHostOnce(t *testing.T) {
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("needs ssh")
	}
	const gate = "Host gate\n  HostName gate.example.com\nHost web01\n  ProxyJump gate.example.com\nHost web02\n  ProxyJump gate.example.com\n"
	for name, c := range map[string]struct{ config, want string }{
		"short name unused": {gate, "gate=gate.example.com:2"},
		"both used":         {gate + "Host db01\n  ProxyJump gate\n", "gate=gate.example.com:3"},
		"as another user":   {gate + "Host db01\n  ProxyJump root@gate\n", "gate=gate.example.com:2 gate=ssh://root@gate:1"},
		"other port":        {strings.Replace(gate, "HostName", "Port 2222\n  HostName", 1), "gate.example.com=gate.example.com:2 gate=gate:0"},
		"two sockets":       {gate + "Host db01\n  ProxyJump gate\nHost *\n  ControlPath ~/s-%n\n", "gate.example.com=gate.example.com:2 gate=gate:1"},
		"one socket used":   {gate + "Host *\n  ControlPath ~/s-%n\n", "gate=gate.example.com:2"},
	} {
		dir := t.TempDir()
		sub := filepath.Join(dir, "config.d")
		if err := os.Mkdir(sub, 0o700); err != nil {
			t.Fatal(err)
		}
		block, rest, _ := strings.Cut(c.config, "Host web01")
		write(t, sub, BastionFile, block)
		config := write(t, dir, "config", "Include \""+filepath.ToSlash(sub)+"/*\"\nHost web01"+rest+"Host *\n  User me\n")
		s, err := Take(context.Background(), config, Resolver{SSH: ssh, Config: config})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, b := range s.Bastions {
			got = append(got, fmt.Sprintf("%s=%s:%d", b.Name, b.Dest, b.Hosts))
			if !b.Is(b.Name) || !b.Is(b.Dest) || b.Is("") || b.Is("web01") {
				t.Errorf("%s: names %q", name, b.Names())
			}
		}
		slices.Sort(got)
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestWhereJump(t *testing.T) {
	s := &Survey{Hosts: []Host{{Name: "gate", File: "a", Line: 3}}, Config: &Config{Blocks: []Block{
		{File: "b", Line: 9, Options: []Option{{Key: "ProxyJump", Value: "me@bastion.example.com,next"}}},
	}}}
	for name, want := range map[string]string{"GATE": "a:3", "bastion.example.com": "b:9", "other": ":0"} {
		if file, line := s.whereJump(name); file+":"+strconv.Itoa(line) != want {
			t.Errorf("%s: %s:%d, want %s", name, file, line, want)
		}
	}
}

// Only a command that ssh runs for every host is worth a warning, and only if it is slow.
func TestSlowExec(t *testing.T) {
	c := &Config{}
	for _, words := range []string{
		"exec|true", "final exec|true", "user me !exec|true", "user=me exec=true", // for every host
		"host a exec|true", "originalhost=a exec|true", "user me host a exec|true", "all", "user exec", // not
	} {
		b := Block{Match: true}
		for w := range strings.FieldsSeq(words) {
			b.Patterns = append(b.Patterns, strings.Split(w, "|")...)
		}
		c.Blocks = append(c.Blocks, b)
	}
	c.Blocks = append(c.Blocks, Block{Patterns: []string{"exec"}})
	got := c.execProblems()
	if len(got) != 4 || got[0].Subject != "Match exec true" {
		t.Errorf("got %+v", got)
	}
	if p := got[0]; !strings.Contains(p.Message(), "for every host") || len(p.Advice()) != 1 {
		t.Errorf("%q, %v", p.Message(), p.Advice())
	}

	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("needs ssh")
	}
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte("Host web01\nMatch exec \"exit 1\"\n  User me\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := slowRead
	defer func() { slowRead = before }()
	for limit, want := range map[time.Duration]int{time.Minute: 0, 0: 1} {
		slowRead = limit
		s, err := Take(t.Context(), path, Resolver{Config: path})
		if err != nil || len(s.Problems) != want {
			t.Errorf("limit %v: %v, %v", limit, s, err)
		}
	}
}
