package sshconfig

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestEnableShortNames(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("needs ssh")
	}
	dir := t.TempDir()
	hosts := "Host web01\n  HostName web01.example.com\nHost *.example.com\n  User admin\n"
	config := filepath.Join(dir, "config")
	if err := os.Mkdir(filepath.Join(dir, "config.d"), 0o700); err != nil {
		t.Fatal(err)
	}
	text := "Include \"" + filepath.ToSlash(dir) + "/config.d/*\"\n" + hosts
	if err := os.WriteFile(config, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	take := func() *Survey {
		s, err := Take(context.Background(), config, Resolver{Config: config})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	n := take().ShortNames
	want := []Change{{Name: "web01", Options: []string{"User admin"}}}
	if n == nil || !reflect.DeepEqual(n.Changes, want) {
		t.Fatalf("got %+v", n)
	}
	if n.File != filepath.Join(dir, "config.d", ShortNameFile) {
		t.Fatalf("file %q", n.File)
	}
	if err := n.Enable(); err != nil {
		t.Fatal(err)
	}
	if s := take(); s.ShortNames != nil || s.Settings[0].User != "admin" || len(s.Problems) > 0 {
		t.Errorf("after it: %+v, %+v, %+v", s.ShortNames, s.Settings, s.Problems)
	}
	if err := n.Enable(); err == nil {
		t.Error("an existing file must stay")
	}
}

func TestShortNameFileNeedsAnInclude(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "config.d"), 0o700); err != nil {
		t.Fatal(err)
	}
	for pattern, want := range map[string]string{
		"config.d/*":      "config.d/zz-ssc.conf",
		"config.d/*.conf": "config.d/zz-ssc.conf",
		"config.d/10-*":   "",
		"missing/*":       "missing/zz-ssc.conf",
		"many*/*":         "",
		"config.override": "",
		"../elsewhere/*":  "",
	} {
		c := Config{Path: filepath.Join(dir, "config"), includes: []string{filepath.Join(dir, pattern)}}
		if want != "" {
			want = filepath.Join(dir, want)
		}
		if got := c.IncludedFile(ShortNameFile); got != want {
			t.Errorf("%s: %q, want %q", pattern, got, want)
		}
	}
}

func TestIncludedPathNormalized(t *testing.T) {
	dir := t.TempDir()
	override := filepath.Join(dir, "config.override")
	if err := os.WriteFile(override, []byte("Host *\n  Port 2022\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config")
	include := filepath.ToSlash(dir) + "//config.override"
	if err := os.WriteFile(cfgPath, []byte("Include \""+include+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.Included("config.override")
	if got != override {
		t.Fatalf("Included = %q, want %q", got, override)
	}
	if len(cfg.Blocks) != 1 || cfg.Blocks[0].File != got {
		t.Fatalf("Blocks = %+v, want File %q", cfg.Blocks, got)
	}
}
