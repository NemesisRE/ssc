package edit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func TestMove(t *testing.T) {
	e, file := setup(t)
	folder := filepath.Dir(file)
	m, err := e.Move(ctx, e.Survey.Config.Blocks[:3]) // gate, db01, a and b
	if err != nil {
		t.Fatal(err)
	}
	if m.Count != 3 || len(m.Differences) != 0 || len(m.Same) != 3 || len(m.Skipped) != 0 {
		t.Errorf("plan %+v", m)
	}
	if get(t, file) != work {
		t.Error("a plan must not write")
	}
	e, res := e.must(t, m.Plan, nil)
	if len(res.Backups) != 1 {
		t.Errorf("backups %q", res.Backups)
	}
	head := "# Created by ssc. You can edit this file.\n\n"
	// The comment at the top is about the file. db01 is the machine itself, not only a tunnel.
	for name, want := range map[string]string{
		file:                               "# Work hosts\n\nHost mgmt0[1-2]\n  User admin\n\nHost *.example.com\n  ProxyJump gate\n",
		filepath.Join(folder, BastionFile): head + "Host gate gate.example.com\n\tHostName gate.example.com   # the bastion\n\tUser me\n\tProxyJump none\n",
		filepath.Join(folder, HostFile): head + "# The database\nHost db01 db01.example.com\n  HostName db01.example.com\n  # keep this comment\n" +
			"  LocalForward 5432 localhost:5432\n  ServerAliveInterval 7\n\nHost a.example.org b.example.org !c.example.org\n  User both\n",
	} {
		if got := get(t, name); got != want {
			t.Errorf("%s:\n%s\nwant\n%s", filepath.Base(name), got, want)
		}
	}
	if _, err := e.Move(ctx, e.Survey.Config.Blocks[:2]); err == nil {
		t.Error("what is there already must not move again")
	}
}

func TestMoveFindsDifferences(t *testing.T) {
	e, file := setup(t)
	put(t, file, `Host *.example.com
  User first
  IdentityFile ~/.ssh/one

Host web01 web01.example.com
  HostName web01.example.com
  User second

Host web02 web02.example.com
  HostName web02.example.com
`)
	e = editor(t, e.Path)
	m, err := e.Move(ctx, e.Survey.Config.Blocks[1:3])
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Differences) != 1 || m.Differences[0].Name != "web01.example.com" ||
		strings.Join(m.Differences[0].Options, "") != "user: first → second" {
		t.Errorf("differences %+v", m.Differences)
	}
	if len(m.Same) != 1 || m.Same[0].Patterns[0] != "web02" {
		t.Errorf("same %+v", m.Same)
	}
	// Whoever wants it anyway gets it, the check afterwards knows about it.
	e, _ = e.must(t, m.Plan, nil)
	if _, s := e.host(t, "web01"); s.User != "second" {
		t.Errorf("settings %+v", s)
	}
}

// Options that the list of hosts does not show count as well, and patterns also
// when no host uses them.
func TestMoveComparesEverything(t *testing.T) {
	e, file := setup(t)
	put(t, file, "Host *.lab.example\n  IdentityFile /one\n\nHost *\n  IdentityFile /two\n  Compression yes\n")
	put(t, filepath.Join(filepath.Dir(file), "20-more.conf"), "Host *.lab.example\n  Compression no\n")
	e = editor(t, e.Path)
	m, err := e.Move(ctx, e.Survey.Config.Blocks[:1])
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Differences) != 1 || m.Differences[0].Name != "*.lab.example" ||
		strings.Join(m.Differences[0].Options, "") != "identityfile: /one, /two → /two, /one" {
		t.Errorf("differences %+v", m.Differences)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(file), PatternFile)); err == nil {
		t.Error("the trial must not create files")
	}
}

func TestMoveTunnel(t *testing.T) {
	e, file := setup(t)
	put(t, file, `Host db01 db01.example.com
  HostName db01.example.com

Host db01-sql
  HostName db01.example.com
  LocalForward 5432 localhost:5432
  LocalForward 5433 localhost:5433
`)
	e = editor(t, e.Path)
	m, err := e.Move(ctx, e.Survey.Config.Blocks[1:2])
	if err != nil {
		t.Fatal(err)
	}
	e, _ = e.must(t, m.Plan, nil)
	if got := get(t, filepath.Join(filepath.Dir(file), TunnelFile)); !strings.Contains(got, "Host db01-sql\n") {
		t.Errorf("tunnels:\n%s", got)
	}
	// Removing one forward leaves the entry with the other one.
	h, _ := e.host(t, "db01-sql")
	list, blocks := e.ReadTunnels(h)
	p, err := e.EditTunnel(ctx, h, blocks[0], list[0], nil)
	e, _ = e.must(t, p, err)
	h, _ = e.host(t, "db01-sql")
	if list, _ := e.ReadTunnels(h); len(list) != 1 || list[0].Listen != "5433" {
		t.Errorf("tunnels %+v", list)
	}
}

func TestMoveLeavesOthersAlone(t *testing.T) {
	e, file := setup(t)
	outside := filepath.Join(filepath.Dir(filepath.Dir(file)), "..", "other.conf")
	outside, _ = filepath.Abs(outside)
	put(t, outside, "Host far\n  HostName far.example.net\n")
	put(t, file, "Include \""+filepath.ToSlash(outside)+"\"\n\nHost near\n  HostName near.example.net\n\nMatch host near\n  User me\n")
	e = editor(t, e.Path)
	m, err := e.Move(ctx, e.Survey.Config.Blocks)
	if err != nil {
		t.Fatal(err)
	}
	if m.Count != 1 || len(m.Skipped) != 2 {
		t.Errorf("moves %d, skipped %q", m.Count, m.Skipped)
	}
	if _, err := e.Move(ctx, []sshconfig.Block{e.Survey.Config.Blocks[0]}); err == nil {
		t.Error("nothing can move, that must be an error")
	}
}
