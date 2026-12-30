package edit

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDiff(t *testing.T) {
	show := func(before, after string) string {
		var out strings.Builder
		for _, l := range (FileChange{before: []byte(before), after: []byte(after)}).Diff() {
			if l.Op == 0 {
				l.Text = "..."
			} else {
				out.WriteByte(l.Op)
			}
			out.WriteString(l.Text + "|")
		}
		return out.String()
	}
	for _, c := range [][3]string{
		{"a\nb\nc\n", "a\nx\nc\n", " a|-b|+x| c|"},
		{"", "a\n", "+a|"},
		{"a\n", "", "-a|"},
		{"1\n2\n3\n4\n5\n6\n7\n", "1\n2\n3\n4\n5\n6\n", "...| 5| 6|-7|"},
		{"1\n2\n3\n4\n5\n6\n7\n8\n9\n", "0\n1\n2\n3\n4\n5\n6\n7\n8\n", "+0| 1| 2|...| 7| 8|-9|"},
		{"a\nb\nc\nd\n", "b\nx\nd\n", "-a| b|-c|+x| d|"},
	} {
		if got := show(c[0], c[1]); got != c[2] {
			t.Errorf("%q to %q: got %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestLineNumbers(t *testing.T) {
	c := FileChange{before: []byte("1\n2\n3\n4\nold\n6\n"), after: []byte("1\n2\n3\n4\nnew\nmore\n6\n")}
	want := []DiffLine{{}, {' ', "3", 3, 3}, {' ', "4", 4, 4}, {'-', "old", 5, 0}, {'+', "new", 0, 5}, {'+', "more", 0, 6}, {' ', "6", 6, 7}}
	if got := c.Diff(); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestBlockDiff(t *testing.T) {
	e, _ := setup(t)
	check := func(p *Plan, err error, want ...string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, l := range p.BlockDiff() {
			got = append(got, fmt.Sprintf("%c%d,%d %s", l.Op, l.Old, l.New, l.Text))
		}
		if !slices.Equal(got, want) {
			t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	edit := func(name string, change func(*Entry)) (*Plan, error) {
		h, _ := e.host(t, name)
		b := e.Blocks(h)[0]
		v, err := e.Read(ctx, b)
		if err != nil {
			t.Fatal(err)
		}
		change(&v)
		return e.EditHost(ctx, h, b, v)
	}
	p, err := edit("gate", func(v *Entry) { v.User = "root" })
	check(p, err, " 3,3 Host gate gate.example.com", " 4,4 \tHostName gate.example.com   # the bastion", "-5,0 \tUser me", "+0,5 \tUser root", " 6,6 \tProxyJump none")
	// The first and the last line of the block, but nothing of its neighbours.
	p, err = edit("db01", func(v *Entry) { v.Aliases, v.More = "db", "LocalForward 5432 localhost:5432" })
	check(p, err, "-9,0 Host db01 db01.example.com", "+0,9 Host db01 db01.example.com db", " 10,10   HostName db01.example.com", " 11,11   # keep this comment", " 12,12   LocalForward 5432 localhost:5432", "-13,0   ServerAliveInterval 7")
	p, err = edit("gate", func(*Entry) {})
	check(p, err)
	p, err = e.NewHost(ctx, Entry{Address: "new.example.com"}, false)
	check(p, err)
	h, _ := e.host(t, "db01")
	p, err = e.DeleteHost(ctx, h)
	check(p, err)
}

func TestOrigin(t *testing.T) {
	root := filepath.FromSlash("/home/me/.ssh")
	e := Editor{Path: filepath.Join(root, "config")}
	for name, want := range map[string]string{
		"config": "config", "config.d_10_work.conf": "config.d/10_work.conf", "other_file": "other_file", "config.d_": "config.d_",
	} {
		if got := e.origin(name); got != filepath.Join(root, filepath.FromSlash(want)) {
			t.Errorf("%s: %s", name, got)
		}
	}
}

// TestRestore takes back a change to two files, one of them new, and then takes
// back that.
func TestRestore(t *testing.T) {
	e, work := setup(t)
	created := filepath.Join(filepath.Dir(work), HostFile)
	before := get(t, work)
	moved, err := e.Move(t.Context(), e.Blocks(e.Survey.Hosts[0]))
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.Apply(t.Context(), moved.Plan)
	if err != nil {
		t.Fatal(err)
	}
	after := get(t, created)
	e.Survey = res.Survey
	list, err := e.Backups()
	if err != nil || len(list) != 1 || len(list[0].Files) != 2 {
		t.Fatalf("%+v, %v", list, err)
	}
	p, err := e.Restore(t.Context(), list[0].Files)
	if err != nil {
		t.Fatal(err)
	}
	if res, err = e.Apply(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(created); get(t, work) != before || !os.IsNotExist(err) {
		t.Errorf("%q, %v", get(t, work), err)
	}
	e.Survey = res.Survey
	// The first backup is the same as now, so only the one of the restoring is left.
	if list, err = e.Backups(); err != nil || len(list) != 1 {
		t.Fatalf("%+v, %v", list, err)
	}
	if p, err = e.Restore(t.Context(), list[0].Files); err != nil {
		t.Fatal(err)
	}
	if _, err = e.Apply(t.Context(), p); err != nil || get(t, created) != after {
		t.Errorf("%v", err)
	}
}

// In the folder, the user can have files of their own.
func TestBackupsOfOthers(t *testing.T) {
	e, file := setup(t)
	if list, err := e.Backups(); err != nil || len(list) != 0 {
		t.Errorf("there is no folder yet: %+v, %v", list, err)
	}
	h, _ := e.host(t, "db01")
	p, err := e.DeleteHost(ctx, h)
	_, res := e.must(t, p, err)
	folder := filepath.Dir(res.Backups[0])
	stamp := strings.TrimPrefix(filepath.Base(res.Backups[0]), "config.d_10-work.conf")
	put(t, filepath.Join(folder, "notes"), "mine")
	put(t, filepath.Join(folder, "config.before-the-update"), "mine")
	put(t, filepath.Join(folder, "config.d_zz-ssc-shared-01-file-x.conf"+stamp), "comes from its list")
	if err := os.Mkdir(filepath.Join(folder, "config"+stamp), 0o700); err != nil {
		t.Fatal(err)
	}
	list, err := e.Backups()
	if err != nil || len(list) != 1 || len(list[0].Files) != 1 || list[0].Files[0].Path != file {
		t.Fatalf("%+v, %v", list, err)
	}
	put(t, file, work) // by hand, in the meantime
	if _, err := e.Restore(ctx, list[0].Files); err == nil {
		t.Error("there is nothing to bring back")
	}
}
