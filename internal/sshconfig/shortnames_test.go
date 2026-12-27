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
