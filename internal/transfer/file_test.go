package transfer

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"

	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/i18n"
)

// diskOf is a host whose disk refuses writes, as long as there are some left in refuse.
type diskOf struct {
	files  sftp.Handlers
	refuse int
}

type fullFile struct {
	io.WriterAt
	disk *diskOf
}

func (d *diskOf) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	w, err := d.files.FilePut.Filewrite(r)
	return fullFile{w, d}, err
}

func (f fullFile) WriteAt(p []byte, at int64) (int, error) {
	if f.disk.refuse > 0 {
		f.disk.refuse--
		_, _ = f.WriterAt.WriteAt(p[:1], at)
		return 1, errors.New("full")
	}
	return f.WriterAt.WriteAt(p, at)
}

// inMemory returns a host with a file, over a connection that is open already.
func inMemory(t *testing.T, name, text string) (Remote, *diskOf) {
	t.Helper()
	i18n.SetLanguage("en")
	d := &diskOf{files: sftp.InMemHandler()}
	near, far := net.Pipe()
	s := sftp.NewRequestServer(far, sftp.Handlers{FileGet: d.files.FileGet, FilePut: d, FileCmd: d.files.FileCmd, FileList: d.files.FileList})
	go func() { _ = s.Serve() }()
	c, err := sftp.NewClientPipe(near, near)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = near.Close(); _ = s.Close() })
	f, err := c.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	session := &Session{hosts: map[string]*link{"web01": {client: c, stop: func() {}}}}
	return session.On(fleet.Target{Host: "web01"}), d
}

func contentOf(t *testing.T, r Remote) string {
	t.Helper()
	data, _, _, err := r.Read(context.Background(), "/f", 100)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestWrite(t *testing.T) {
	r, disk := inMemory(t, "/f", "the old text")
	ctx := context.Background()
	if data, e, more, err := r.Read(ctx, "/f", 3); err != nil || string(data) != "the" || !more || e.Name != "f" || e.Size != 12 {
		t.Errorf("read %q, %+v, %v, %v", data, e, more, err)
	}
	if err := r.Write(ctx, "/f", []byte("something else"), []byte("new")); !errors.Is(err, ErrChanged) || contentOf(t, r) != "the old text" {
		t.Errorf("the file was another one: %v", err)
	}
	for _, next := range []string{"new", "much longer than before", ""} { // shorter as well
		if err := r.Write(ctx, "/f", []byte(contentOf(t, r)), []byte(next)); err != nil || contentOf(t, r) != next {
			t.Errorf("%q: %q, %v", next, contentOf(t, r), err)
		}
	}
	if err := r.Write(ctx, "/f", nil, []byte("old")); err != nil {
		t.Fatal(err)
	}
	disk.refuse = 1
	if err := r.Write(ctx, "/f", []byte("old"), []byte("new")); err == nil || !strings.Contains(err.Error(), "so the file is as it was before") || contentOf(t, r) != "old" {
		t.Errorf("a full disk: %v, %q", err, contentOf(t, r))
	}
	disk.refuse = 2
	if err := r.Write(ctx, "/f", []byte("old"), []byte("new")); err == nil || !strings.Contains(err.Error(), "may be damaged now") {
		t.Errorf("a full disk also for the old text: %v", err)
	}
	if err := r.Write(ctx, "/none", nil, nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("without the file: %v", err)
	}
	if _, _, _, err := r.Read(ctx, "/", 10); !errors.Is(err, ErrNoFile) {
		t.Errorf("a folder: %v", err)
	}
}

func TestBackups(t *testing.T) {
	b := Backups{Dir: t.TempDir()}
	at := time.Date(2026, 5, 1, 12, 0, 0, 0, time.Local)
	for i := range keepBackups + 3 {
		if _, err := b.Keep("web01", "/etc/a:b c", []byte{byte('a' + i)}, at.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	list, err := b.List("web01", "/etc/a:b c")
	if err != nil || len(list) != keepBackups || !list[0].Time.Equal(at.Add(time.Duration(keepBackups+2)*time.Hour)) {
		t.Fatalf("%d backups, the newest %v, %v", len(list), list[0].Time, err)
	}
	if data, err := os.ReadFile(list[0].Path); err != nil || string(data) != "m" {
		t.Errorf("%q, %v", data, err)
	}
	if info, err := os.Stat(filepath.Dir(list[0].Path)); err != nil || os.PathSeparator == '/' && info.Mode().Perm() != 0o700 {
		t.Errorf("others can read the backups: %v, %v", info.Mode(), err)
	}
	// Names that a Mac or Windows takes for the same, and one that is too long for a folder.
	long := "/" + strings.Repeat("folder/", 60) + "x"
	for _, name := range []string{"/etc/Hosts", "/etc/hosts", long, long + "y"} {
		if list, err := b.List("web01", name); err != nil || len(list) != 0 {
			t.Errorf("%s has %v, %v", name, list, err)
		}
		if _, err := b.Keep("web01", name, nil, at); err != nil {
			t.Error(err)
		}
	}
	if list, _ := b.List("web02", "/etc/hosts"); len(list) != 0 {
		t.Error("another host has the same backups")
	}
	if _, err := (Backups{}).Keep("web01", "/f", nil, at); err == nil {
		t.Error("without a folder, there is no backup")
	}
	if list, err := (Backups{}).List("web01", "/f"); err != nil || list != nil {
		t.Errorf("%v, %v", list, err)
	}
}

func TestPlaceOfBackups(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	if got, err := DefaultBackups(); err != nil || got.Dir != filepath.Join(dir, "ssc", "files") {
		t.Errorf("%s, %v", got.Dir, err)
	}
}

func TestLocalName(t *testing.T) {
	if got := LocalName("nginx.conf"); got != "nginx.conf" {
		t.Errorf("%q", got)
	}
	if got := LocalName("a\x00b"); got != "a_b_" {
		t.Errorf("%q", got)
	}
}

func TestWhyNoSudo(t *testing.T) {
	i18n.SetLanguage("en")
	r := Remote{target: fleet.Target{Host: "web01"}}
	for _, c := range []struct {
		said     string
		answered bool
		want     string
	}{
		{"sudo: a password is required\n", false, "sudo wants a password"},
		{"sudo: interactive authentication is required\n", false, "sudo wants a password"}, // sudo-rs
		{sudoPrompt + "\nsudo: no password was provided\nsudo: a password is required", true, "wrong password"},
		{"sudo: 1 incorrect password attempt", true, "wrong password"},
		{"env: 'sudo': No such file or directory", false, "env: 'sudo': No such file or directory"},
		{"", false, "the host has no sudo"},
	} {
		if err := r.noSudo(nil, nil, []byte(c.said), c.answered); err.Error() != c.want {
			t.Errorf("%q: %v, not %s", c.said, err, c.want)
		}
	}
}

func TestSudoGoesAlong(t *testing.T) {
	a, b := &Session{passwords: map[string]string{"web01": "x"}}, &Session{}
	a.UseSudo(true)
	b.Like(a)
	if !b.Sudo() || b.password("web01") != "x" || b.Way(Plan{}, true) != Direct {
		t.Error("a copy has to work as root as well")
	}
	a.UseSudo(false)
	if a.password("web01") != "" {
		t.Error("the password is still there")
	}
	if b.Close(); b.Sudo() || b.password("web01") != "" {
		t.Error("the password survives the session")
	}
}

func TestLocalFiles(t *testing.T) {
	i18n.SetLanguage("en")
	dir, l, ctx := t.TempDir(), Local{}, t.Context()
	name := filepath.Join(dir, "f")
	if err := os.WriteFile(name, []byte("the old text"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, e, more, err := l.Read(ctx, name, 7)
	if string(data) != "the old" || !more || e.Name != "f" || e.Size != 12 || err != nil {
		t.Errorf("%q %v %v %v", data, e, more, err)
	}
	if _, _, _, err := l.Read(ctx, dir, 7); !errors.Is(err, ErrNoFile) {
		t.Errorf("a folder: %v", err)
	}
	if _, _, _, err := l.Read(ctx, name+"x", 7); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no file: %v", err)
	}
	if err := l.Write(ctx, name, []byte("the old"), []byte("new")); !errors.Is(err, ErrChanged) {
		t.Errorf("a longer file is another one: %v", err)
	}
	if err := l.Write(ctx, name+"x", nil, []byte("new")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no file: %v", err)
	}
	if l.Writable(ctx, name+"x") == nil {
		t.Error("what is not there cannot be changed")
	}
	// A link stays one, and a shorter text leaves nothing of the longer one.
	link := filepath.Join(dir, "link")
	if os.Symlink(name, link) != nil {
		link = name // not every Windows allows it
	}
	if err := l.Write(ctx, link, []byte("the old text"), []byte("new")); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(name); string(data) != "new" || err != nil {
		t.Errorf("%q, %v", data, err)
	}
}
