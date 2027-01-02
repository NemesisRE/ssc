package tui

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/transfer"
)

// lookAt shows the files of a folder on the hosts that a search finds, with a preview.
func lookAt(t *testing.T, m *model, dir, hosts string) {
	t.Helper()
	m.backups = transfer.Backups{Dir: t.TempDir()}
	m.preview = true
	typed(m, "s", hosts, "enter", "a", "z")
	goes(m, dir)
}

// onFile moves the cursor to a file.
func onFile(t *testing.T, m *model, name string) {
	t.Helper()
	m.inDetails = false
	typed(m, "home")
	for range m.rowCount() {
		if fileAt(m) == name {
			return
		}
		typed(m, "down")
	}
	t.Fatalf("there is no %s:\n%s", name, screen(m))
}

func TestPreview(t *testing.T) {
	m, dir := filesLab(t)
	web := filepath.Join(dir, "web")
	writeIn(t, filepath.Join(web, "app.ini"), "[main]\nport = 80\n"+strings.Repeat("x = "+strings.Repeat("long ", 30)+"end\n", 60))
	writeIn(t, filepath.Join(web, "blob"), "a\x00b")
	writeIn(t, filepath.Join(web, "empty"), "")
	open(t, m, dir, "web")
	typed(m, "tab")
	onFile(t, m, "app.ini")
	// From the two sides, Enter opens the preview and goes into it.
	typed(m, "enter")
	if !m.preview || !m.scrolling() {
		t.Fatal("Enter has to look into the file")
	}
	sees(t, m, "app.ini", "-rw-------", "INI", " 1│[main]", "│port = 80", "↓ ", "scroll")
	if strings.Contains(screen(m), "this computer") {
		t.Error("the preview takes the place of this computer")
	}
	typed(m, "down", "down")
	if s := screen(m); strings.Contains(s, "port = 80") || !strings.Contains(s, "↑ 2 more") || fileAt(m) != "app.ini" {
		t.Errorf("the keys have to scroll the file:\n%s", s)
	}
	typed(m, "right", "right")
	if m.files.view.left == 0 || !strings.Contains(screen(m), "›") {
		t.Error("long lines have to scroll sideways")
	}
	if typed(m, "left", "left", "left"); m.scrolling() {
		t.Error("beyond the first column is the list")
	}
	typed(m, "right", "end")
	sees(t, m, "62│", "↑ ")
	if typed(m, "esc"); m.scrolling() || m.tab != tabFiles {
		t.Error("Esc leads back to the list")
	}
	onFile(t, m, "blob")
	sees(t, m, "This is not a text.")
	onFile(t, m, "empty")
	sees(t, m, "This file is empty.")
	typed(m, "home")
	sees(t, m, "Select a file to look into it.")

	// The other host shows the same file.
	onFile(t, m, "app.ini")
	before := m.files.view.number
	typed(m, "Q", "down", "enter")
	if m.files.view.host != "web02" || m.files.view.number == before {
		t.Errorf("the preview is still of %s", m.files.view.host)
	}
	// An answer for another file comes too late.
	m.Update(previewMsg{number: before, note: "old"})
	if strings.Contains(screen(m), "old") && m.files.view.note == "old" {
		t.Error("an old answer is on the screen")
	}
	// A narrow window has room for one of both.
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	sees(t, m, "index.html")
	typed(m, "tab")
	if s := screen(m); !strings.Contains(s, "1│[main]") || strings.Contains(s, "index.html") {
		t.Errorf("only the preview has room:\n%s", s)
	}
	typed(m, "tab", "d")
	if m.preview || m.files.at != there {
		t.Error("d closes the preview")
	}
}

func TestPreviewIsRemembered(t *testing.T) {
	m, dir := filesLab(t)
	m.stateFile = filepath.Join(t.TempDir(), "state.json")
	open(t, m, dir, "web01")
	typed(m, "a", "tab")
	if typed(m, "d"); m.source() == here || len(m.filesToCopy()) > 1 {
		t.Errorf("z would copy %v, which nobody sees", m.filesToCopy())
	}
	again := newModel(m.ctx, m.path, sshconfig.Resolver{Config: m.path})
	if again.loadView(m.stateFile); !again.preview {
		t.Error("the next start has no preview")
	}
}

func TestPreviewWithTheMouse(t *testing.T) {
	m, dir := filesLab(t)
	writeIn(t, filepath.Join(dir, "web", "a.txt"), strings.Repeat("line\n", 100))
	lookAt(t, m, filepath.Join(dir, "web"), "web01")
	onFile(t, m, "a.txt")
	x, _ := m.previewPlace()
	y := m.layout().rows + 5
	_, cmd := m.Update(tea.MouseWheelMsg{X: x + 5, Y: y, Button: tea.MouseWheelDown})
	if settle(m, cmd); m.files.view.top != 1 || fileAt(m) != "a.txt" {
		t.Errorf("the wheel over the preview has to scroll it, top %d, %s", m.files.view.top, fileAt(m))
	}
	if _, cmd = m.Update(tea.MouseClickMsg{X: x + 5, Y: y, Button: tea.MouseLeft}); !m.scrolling() {
		t.Error("a click has to go into the preview")
	}
	settle(m, cmd)
	if _, cmd = m.Update(tea.MouseClickMsg{X: 5, Y: m.layout().rows + 3, Button: tea.MouseLeft}); m.scrolling() {
		t.Error("a click on the list has to go back")
	}
	settle(m, cmd)
}

// edited stands for the editor of the user.
func edited(t *testing.T, m *model, name, text string) *fileChange {
	t.Helper()
	c := m.draftOf(m.files.shownHost(), name)
	if c == nil {
		t.Fatalf("no editor for %s, status %q", name, m.status)
	}
	writeIn(t, c.local, text)
	_, cmd := m.Update(fileEditedMsg{change: c})
	settle(m, cmd)
	return c
}

func TestEditFile(t *testing.T) {
	m, dir := filesLab(t)
	t.Setenv("VISUAL", "true")
	web := filepath.Join(dir, "web")
	file := filepath.Join(web, "site.conf")
	writeIn(t, file, "a = 1\nb = 2\n")
	if err := os.Chmod(file, 0o640); err != nil {
		t.Fatal(err)
	}
	lookAt(t, m, web, "web01")
	onFile(t, m, "site.conf")
	typed(m, "e")
	c := edited(t, m, file, "a = 1\nb = 3\n")
	if filepath.Base(c.local) != "site.conf" {
		t.Errorf("the editor needs the name to know the kind, not %s", c.local)
	}
	sees(t, m, "Save site.conf on web01?", "▌ Cancel", "b = 2", "b = 3", "Open the editor again", file[:20])
	// Cancel keeps the work.
	typed(m, "enter")
	if readIn(t, file) != "a = 1\nb = 2\n" {
		t.Fatal("Cancel has saved")
	}
	sees(t, m, "e goes on with your changes", "with changes that are not saved")
	typed(m, "e")
	sees(t, m, "Your changes of site.conf are not saved", "Go on with it", "Discard it")
	typed(m, "down", "enter") // the editor opens again
	edited(t, m, file, "a = 1\nb = 4\n")
	typed(m, "down", "enter")
	if got := readIn(t, file); got != "a = 1\nb = 4\n" {
		t.Fatalf("saved %q, status %q", got, m.status)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("the rights are %v, %v", info.Mode(), err)
	}
	sees(t, m, "site.conf saved on web01", "b = 4")
	if _, err := os.Stat(c.local); !errors.Is(err, os.ErrNotExist) {
		t.Error("the file for the editor is still there")
	}
	if typed(m, "ctrl+z"); !strings.Contains(m.status, "B on the file has its old versions") {
		t.Errorf("Ctrl+Z: %q", m.status)
	}
	// The backup brings it back, after the same question.
	typed(m, "B")
	sees(t, m, "Backups of site.conf", "Enter/V  show changes")
	typed(m, "V")
	sees(t, m, "Save site.conf on web01?", "b = 2", "b = 4")
	if strings.Contains(screen(m), "Open the editor again") {
		t.Error("a backup has no editor")
	}
	typed(m, "down", "enter")
	if got := readIn(t, file); got != "a = 1\nb = 2\n" {
		t.Errorf("after the backup %q", got)
	}
}

func TestEditWhileOthersDo(t *testing.T) {
	m, dir := filesLab(t)
	t.Setenv("VISUAL", "true")
	file := filepath.Join(dir, "web", "x.conf")
	writeIn(t, file, "one\n")
	lookAt(t, m, filepath.Join(dir, "web"), "web01")
	onFile(t, m, "x.conf")
	typed(m, "e")
	edited(t, m, file, "mine\n")
	writeIn(t, file, "theirs\n")
	typed(m, "down", "enter")
	if readIn(t, file) != "theirs\n" {
		t.Fatal("ssc has written over the change of somebody else")
	}
	sees(t, m, "Somebody else has changed the file", "theirs", "mine")
	if list, _ := m.backups.List("web01", file); len(list) != 0 {
		t.Error("there is a backup of what was not changed")
	}
	typed(m, "down", "enter")
	if readIn(t, file) != "mine\n" {
		t.Errorf("status %q", m.status)
	}
	if list, _ := m.backups.List("web01", file); len(list) != 1 || readIn(t, list[0].Path) != "theirs\n" {
		t.Error("the backup has to have what was replaced")
	}
}

func TestWhatNobodyCanEdit(t *testing.T) {
	m, dir := filesLab(t)
	t.Setenv("VISUAL", "true")
	web := filepath.Join(dir, "web")
	writeIn(t, filepath.Join(web, "blob"), "a\x00b")
	writeIn(t, filepath.Join(web, "huge"), strings.Repeat("x", transfer.MostToEdit+1))
	writeIn(t, filepath.Join(web, "same"), "same\n")
	lookAt(t, m, web, "web01")
	says := func(want string) {
		t.Helper()
		if !strings.Contains(m.status, want) {
			t.Errorf("%q, not %q", m.status, want)
		}
	}
	typed(m, "home", "e")
	says("Select a file.")
	typed(m, "B")
	says("Select a file.")
	onFile(t, m, "blob")
	typed(m, "e")
	says("blob is not a text")
	onFile(t, m, "huge")
	sees(t, m, "1│xxx")
	typed(m, "e")
	says("huge is too large")
	onFile(t, m, "same")
	typed(m, "B")
	says("There is no backup of same")
	typed(m, "e")
	edited(t, m, filepath.Join(web, "same"), "same\n")
	says("same is unchanged")
	if len(m.files.drafts) != 0 {
		t.Error("what is unchanged is no draft")
	}
	typed(m, "e")
	c := m.draftOf("web01", filepath.Join(web, "same"))
	m.Update(fileEditedMsg{change: c, err: errors.New("exit status 1")})
	says("The editor ended with an error")
	// Only the ends of the lines.
	typed(m, "e")
	edited(t, m, filepath.Join(web, "same"), "same\r\n")
	sees(t, m, "Only the ends of lines differ.")
	typed(m, "esc")
	t.Setenv("VISUAL", "no-such-editor")
	typed(m, "e", "end", "enter")
	says("no-such-editor")
	if err := os.Remove(filepath.Join(web, "same")); err != nil {
		t.Fatal(err)
	}
	typed(m, "e")
	says("not there any more")
}

// Files of ssc can go away as well, for example if somebody cleans up /tmp.
func TestEditWithoutItsFiles(t *testing.T) {
	m, dir := filesLab(t)
	t.Setenv("VISUAL", "true")
	web := filepath.Join(dir, "web")
	file := filepath.Join(web, "empty")
	writeIn(t, file, "")
	lookAt(t, m, web, "web01")
	onFile(t, m, "empty")
	typed(m, "e")
	edited(t, m, file, "text\n")
	typed(m, "down", "enter")
	if readIn(t, file) != "text\n" {
		t.Fatalf("status %q", m.status)
	}
	typed(m, "B", "enter", "down", "enter") // back to the empty file
	if readIn(t, file) != "" {
		t.Errorf("status %q, %q", m.status, readIn(t, file))
	}
	typed(m, "e")
	if err := os.Remove(m.draftOf("web01", file).local); err != nil {
		t.Fatal(err)
	}
	m.Update(fileEditedMsg{change: m.draftOf("web01", file)})
	if !m.statusBad || m.draftOf("web01", file) != nil || m.menu != nil {
		t.Errorf("there is nothing to save, status %q", m.status)
	}
	typed(m, "B")
	list, err := m.backups.List("web01", file)
	if err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	if err := os.RemoveAll(filepath.Dir(list[0].Path)); err != nil {
		t.Fatal(err)
	}
	if typed(m, "enter"); !m.statusBad || m.menu != nil {
		t.Errorf("the backup is gone, status %q", m.status)
	}
	writeIn(t, filepath.Dir(list[0].Path), "not a folder")
	if typed(m, "B"); !m.statusBad || m.menu != nil {
		t.Errorf("the backups cannot be read, status %q", m.status)
	}
	// Without a backup, nothing is written.
	typed(m, "e")
	edited(t, m, file, "again\n")
	if typed(m, "down", "enter"); readIn(t, file) != "" || !m.statusBad {
		t.Errorf("saved without a backup, status %q", m.status)
	}
}

// fakeSudo is a sudo that asks for a password, unless it is empty.
func fakeSudo(t *testing.T, password string) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
ask=yes
while [ "$1" != -- ]; do
  [ "$1" = -n ] && ask=no
  [ "$1" = -p ] && prompt=$2
  shift
done
shift
if [ -n "` + password + `" ]; then
  if [ $ask = no ]; then echo "sudo: a password is required" >&2; exit 1; fi
  for i in 1 2 3; do
    printf %s "$prompt" >&2
    answer=
    while c=$(dd bs=1 count=1 2>/dev/null); [ -n "$c" ]; do answer=$answer$c; done
    [ "$answer" = "` + password + `" ] && break
    echo "Sorry, try again." >&2
    [ $i = 3 ] && exit 1
  done
fi
for p in /usr/lib/openssh/sftp-server /usr/libexec/openssh/sftp-server /usr/lib/ssh/sftp-server /usr/libexec/sftp-server; do
  [ -x $p ] && exec "$@"
done
exit 77
`
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	servers := []string{"/usr/lib/openssh/sftp-server", "/usr/libexec/openssh/sftp-server", "/usr/lib/ssh/sftp-server", "/usr/libexec/sftp-server"}
	if !slices.ContainsFunc(servers, func(p string) bool { _, err := os.Stat(p); return err == nil }) {
		t.Skip("needs sftp-server")
	}
}

func TestSudoInFiles(t *testing.T) {
	fakeSudo(t, "s3cret word")
	m, dir := filesLab(t)
	web := filepath.Join(dir, "web")
	lookAt(t, m, web, "web")
	onFile(t, m, "index.html")
	typed(m, "#")
	if m.prompt == nil || !strings.Contains(screen(m), "Password for sudo on web01, web02:") {
		t.Fatalf("no question, status %q", m.status)
	}
	typed(m, "enter")
	if m.prompt == nil {
		t.Fatal("no password is no answer")
	}
	m.Update(tea.PasteMsg{Content: "wrong\n"})
	if s := screen(m); strings.Contains(s, "wrong") || !strings.Contains(s, "•••••") {
		t.Errorf("the password is on the screen:\n%s", s)
	}
	typed(m, "enter")
	sees(t, m, "wrong password")
	typed(m, strings.Split("s3cret word", "")...)
	typed(m, "enter")
	if m.prompt != nil || !m.files.session.Sudo() {
		t.Fatalf("status %q", m.status)
	}
	sees(t, m, "web01 (sudo)", "old text", "You are root on the hosts now")
	if fileAt(m) != "index.html" {
		t.Errorf("the cursor is on %s", fileAt(m))
	}
	t.Setenv("VISUAL", "true")
	typed(m, "e")
	edited(t, m, filepath.Join(web, "index.html"), "as root\n")
	sees(t, m, "You write as root.")
	typed(m, "down", "enter")
	if readIn(t, web, "index.html") != "as root\n" {
		t.Errorf("status %q", m.status)
	}
	// Copying goes over the same connection, never with rsync or scp.
	typed(m, "d", "tab", "home")
	onFile(t, m, "robots.txt")
	typed(m, "z")
	sees(t, m, "Copy to 2 hosts?", "New files belong to root", "ssc copies by itself")
	if strings.Contains(screen(m), "Copy only what differs") {
		t.Error("with sudo, there is no other way to copy")
	}
	typed(m, "down", "enter")
	sees(t, m, "Copying: 2 ok, 0 not")
	if readIn(t, web, "robots.txt") != "same" {
		t.Error("the file is not there")
	}
	typed(m, "esc", "#")
	if m.files.session.Sudo() || !strings.Contains(m.status, "Without sudo") {
		t.Errorf("status %q", m.status)
	}
	// Somebody who leaves has to become root again.
	typed(m, "#", "esc", "esc")
	if typed(m, "z"); m.files.session.Sudo() {
		t.Error("sudo is still on")
	}
}

func TestNoSudo(t *testing.T) {
	m, dir := filesLab(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "sudo"), []byte("#!/bin/sh\necho 'me is not in the sudoers file.' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	lookAt(t, m, filepath.Join(dir, "web"), "web01")
	if typed(m, "#"); m.status != "No sudo on web01: me is not in the sudoers file." || m.files.session.Sudo() {
		t.Errorf("status %q", m.status)
	}
	m.Update(sudoMsg{session: &transfer.Session{}})
	if m.files.session.Sudo() {
		t.Error("the answer was for another view")
	}
}

func TestErrorsOfFiles(t *testing.T) {
	i18n.SetLanguage("en")
	m := start(t, 120, 34)
	m.tab = tabFiles
	someFiles(m)
	c := &fileChange{side: there, target: m.files.targets[0], path: "/etc/passwd\x1b[2J", before: []byte("a"), after: []byte("b")}
	for _, want := range []struct {
		err  error
		root bool
		text string
	}{
		{os.ErrPermission, false, "No permission. # tries it with sudo."},
		{os.ErrPermission, true, "No permission, not even with sudo."},
		{os.ErrNotExist, false, "not there any more"},
		{transfer.ErrNoFile, false, "a socket"},
		{errors.New("disk\nfull"), false, "disk full"},
	} {
		if got := m.whyNoFile(there, want.err, want.root); !strings.Contains(got, want.text) {
			t.Errorf("%q, not %q", got, want.text)
		}
	}
	m.Update(fileReadMsg{asked: m.files.asked, change: c, err: os.ErrPermission})
	if !strings.Contains(m.status, "No permission to change") || strings.Contains(m.status, "\x1b") {
		t.Errorf("status %q", m.status)
	}
	m.Update(fileSavedMsg{change: c, err: errors.New("disk full")})
	if !strings.Contains(m.status, "is not saved: disk full") {
		t.Errorf("status %q", m.status)
	}
	// Nothing is written without a backup.
	m.backups = transfer.Backups{}
	msg, ok := m.saveFile(c)().(fileSavedMsg)
	if !ok || msg.err == nil || !strings.Contains(msg.err.Error(), "nothing was changed") {
		t.Errorf("%+v", msg)
	}
	if c.after = bytes.Clone(c.before); m.askSaveFile(c) != nil || m.menu != nil || !strings.Contains(m.status, "is like this already") {
		t.Errorf("status %q", m.status)
	}
	m.after = func(d time.Duration, msg tea.Msg) tea.Cmd {
		if _, ok := msg.(previewSoonMsg); ok && d != previewPause {
			t.Errorf("waits %v", d)
		}
		return func() tea.Msg { return msg }
	}
	m.preview, m.files.at = true, there
	m.cursor[tabFiles], m.files.sides[there].reading = m.rowCount()-1, 0
	if m.lookIntoFile() == nil || !m.files.view.reading {
		t.Error("the preview does not read")
	}
	if m.lookIntoFile() != nil {
		t.Error("the preview reads the same file twice")
	}
}

// The three columns only move: nothing of what the user has done in one of them gets lost.
func TestSlide(t *testing.T) {
	m, dir := filesLab(t)
	web := filepath.Join(dir, "web")
	writeIn(t, filepath.Join(web, "long.conf"), strings.Repeat("a = 1\n", 100))
	open(t, m, dir, "web")
	onFile(t, m, "robots.txt")
	typed(m, " ", "right")
	onFile(t, m, "long.conf")
	before := screen(m)
	typed(m, "right")
	if !m.preview || !m.scrolling() {
		t.Fatal("right of the host is the preview")
	}
	sees(t, m, "│a = 1", "download")
	if strings.Contains(screen(m), "robots.txt") && m.source() == here {
		t.Error("z would copy what nobody sees")
	}
	typed(m, "down", "down", "left")
	if m.scrolling() || !m.preview {
		t.Error("left of the preview is the host")
	}
	typed(m, "left")
	if m.preview || m.files.at != here || fileAt(m) != "robots.txt" {
		t.Errorf("left of the host is this computer, not %s", fileAt(m))
	}
	sees(t, m, "■ robots.txt", "upload (1)", "From: this computer")
	typed(m, "right")
	if screen(m) != before {
		t.Errorf("it was\n%s\nnow\n%s", before, screen(m))
	}
	// d shows the file of the side in use, and leads back to it.
	typed(m, "d")
	sees(t, m, "↑ 2 more")
	if typed(m, "d"); m.files.at != there || fileAt(m) != "long.conf" {
		t.Errorf("d has moved to %s", fileAt(m))
	}
	typed(m, "tab", "d")
	sees(t, m, "1│same", "upload (1)")
	typed(m, "d")
	if m.files.at != here || fileAt(m) != "robots.txt" {
		t.Errorf("d has moved to %s", fileAt(m))
	}
	// A folder has nothing to scroll, so the keys stay in the list.
	typed(m, "right")
	onFile(t, m, "uploads")
	if typed(m, "right"); !m.preview || m.scrolling() {
		t.Error("the keys went into an empty preview")
	}
}

func TestSlideStepByStep(t *testing.T) {
	m, dir := filesLab(t)
	open(t, m, dir, "web")
	typed(m, "tab")
	onFile(t, m, "index.html")
	typed(m, "d", "d")
	ticks := 0
	m.after = func(_ time.Duration, msg tea.Msg) tea.Cmd {
		if msg == (slideMsg{}) {
			ticks++
		}
		return nil
	}
	m.Update(tea.WindowSizeMsg{Width: 121, Height: 30})
	at := func(text string) int {
		for l := range strings.SplitSeq(screen(m), "\n") {
			if before, _, ok := strings.Cut(l, text); ok {
				return ansi.StringWidth(before)
			}
		}
		return -1
	}
	start := screen(m)
	press(m, "d")
	last := 1000
	for i := slideSteps; i > 0; i-- {
		if m.sliding != i || ticks != slideSteps-i+1 {
			t.Fatalf("step %d, %d ticks, not %d", m.sliding, ticks, i)
		}
		for l := range strings.SplitSeq(screen(m), "\n") {
			if w := ansi.StringWidth(l); w > 121 {
				t.Errorf("step %d is %d wide", i, w)
			}
		}
		if x := at("web01"); x > last || x < 0 {
			t.Errorf("step %d: the host went from %d to %d", i, last, x)
		} else {
			last = x
		}
		if i == slideSteps-2 { // the other way before it is there
			press(m, "d", "d")
		}
		m.Update(slideMsg{})
	}
	if m.sliding != 0 || at("this computer") >= 0 {
		t.Errorf("not at the end:\n%s", screen(m))
	}
	press(m, "d")
	for range slideSteps {
		m.Update(slideMsg{})
	}
	if screen(m) != start {
		t.Errorf("not back again:\n%s", screen(m))
	}
	press(m, "d", "esc", "esc")
	if m.tab == tabFiles || m.sliding != 0 {
		t.Error("another view does not move")
	}
	press(m, "z")
	m.Update(tea.WindowSizeMsg{Width: 70, Height: 30})
	if press(m, "d"); m.sliding != 0 {
		t.Error("a narrow window has only one column")
	}
}

// Files of this computer work as those of a host.
func TestPreviewHere(t *testing.T) {
	m, dir := filesLab(t)
	src := filepath.Join(dir, "src")
	writeIn(t, filepath.Join(src, "app.ini"), "[main]\nport = 80\n"+strings.Repeat("a = 1\n", 90))
	writeIn(t, filepath.Join(src, "wide.txt"), strings.Repeat("long ", 30)+"the end\n")
	open(t, m, dir, "web")
	onFile(t, m, "app.ini")
	typed(m, "enter")
	if !m.preview || !m.scrolling() || m.files.at != here {
		t.Fatal("Enter has to look into the file")
	}
	sees(t, m, "this computer", "INI", "│port = 80", "upload")
	if strings.Contains(screen(m), "uploads/") {
		t.Error("the preview takes the place of the host")
	}
	if typed(m, "Q"); m.menu != nil {
		t.Error("Q changes what nobody sees")
	}
	if typed(m, "down", "down", "left"); !m.scrolling() || m.files.view.top != 2 {
		t.Error("there is nothing at the left of the preview")
	}
	list, _ := m.sidePlace(here)
	if x, width := m.previewPlace(); x != 0 || x+width >= list {
		t.Errorf("the preview has to be at the left of this computer, not at %d", x)
	}
	_, cmd := m.Update(tea.MouseWheelMsg{X: 5, Y: m.layout().rows + 5, Button: tea.MouseWheelDown})
	if settle(m, cmd); m.files.view.top != 3 {
		t.Error("the wheel has to scroll the preview")
	}
	_, cmd = m.Update(tea.MouseClickMsg{X: list + 5, Y: m.layout().rows + 3, Button: tea.MouseLeft})
	if settle(m, cmd); m.scrolling() || fileAt(m) != ".." {
		t.Errorf("a click on the list has to select there, not %s", fileAt(m))
	}
	// Long lines scroll before the keys go back to the list, and from there to the host.
	onFile(t, m, "wide.txt")
	typed(m, "left", "right")
	if !m.scrolling() || m.files.view.left == 0 {
		t.Error("long lines have to scroll sideways")
	}
	for range 20 {
		if m.scrolling() {
			typed(m, "right")
		}
	}
	if sees(t, m, "the end"); m.scrolling() || !m.preview {
		t.Error("beyond the last column is the list")
	}
	if typed(m, "right"); m.preview || m.files.at != there {
		t.Error("right of this computer is the host")
	}
	typed(m, "left")
	onFile(t, m, "app.ini")
	if typed(m, "left"); !m.preview || !m.scrolling() || m.files.at != here {
		t.Error("left of this computer is the preview")
	}
	// A narrow window has room for one of both.
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	if s := screen(m); !strings.Contains(s, "│[main]") || strings.Contains(s, "robots.txt") {
		t.Errorf("only the preview has room:\n%s", s)
	}
	typed(m, "tab")
	sees(t, m, "robots.txt")
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	// At the other side, d shows the file there.
	typed(m, "d", "tab")
	onFile(t, m, "index.html")
	typed(m, "d")
	sees(t, m, "web01", "1│old text")
	if typed(m, "Q"); m.menu == nil {
		t.Error("Q has to offer the other host")
	}
}

func TestSlideHere(t *testing.T) {
	m, dir := filesLab(t)
	open(t, m, dir, "web")
	onFile(t, m, "index.html")
	m.after = func(time.Duration, tea.Msg) tea.Cmd { return nil }
	m.Update(tea.WindowSizeMsg{Width: 121, Height: 30})
	start := screen(m)
	press(m, "d")
	for i := slideSteps; i > 0; i-- {
		if m.sliding != i {
			t.Fatalf("step %d, not %d", m.sliding, i)
		}
		s := screen(m)
		for l := range strings.SplitSeq(s, "\n") {
			if w := ansi.StringWidth(l); w > 121 {
				t.Errorf("step %d is %d wide", i, w)
			}
		}
		if !strings.Contains(s, "this computer") || i > slideSteps-2 && !strings.Contains(s, "uploads/") {
			t.Errorf("step %d:\n%s", i, s)
		}
		m.Update(slideMsg{})
	}
	if s := screen(m); m.sliding != 0 || strings.Contains(s, "uploads/") || !strings.Contains(s, "this computer") {
		t.Errorf("not at the end:\n%s", s)
	}
	press(m, "d")
	for range slideSteps {
		m.Update(slideMsg{})
	}
	if screen(m) != start {
		t.Errorf("not back again:\n%s", screen(m))
	}
	// Another preview does not go on where the first one was.
	press(m, "d", "d", "tab", "d")
	if m.sliding != slideSteps {
		t.Errorf("step %d", m.sliding)
	}
}

func TestEditHere(t *testing.T) {
	m, dir := filesLab(t)
	t.Setenv("VISUAL", "true")
	file := filepath.Join(dir, "src", "site.conf")
	writeIn(t, file, "a = 1\n")
	writeIn(t, filepath.Join(dir, "src", "blob"), "a\x00b")
	open(t, m, dir, "web01")
	m.backups = transfer.Backups{Dir: t.TempDir()}
	onFile(t, m, "blob")
	if typed(m, "e"); !strings.Contains(m.status, "blob is not a text") {
		t.Errorf("status %q", m.status)
	}
	onFile(t, m, "site.conf")
	typed(m, "e")
	if m.statusBad || len(m.files.drafts) != 0 {
		t.Fatalf("the editor gets the file itself, status %q", m.status)
	}
	// saved stands for the editor, which has written the file already.
	saved := func(text string, failed error) {
		t.Helper()
		c := m.changeOf(file)
		c.before = []byte(readIn(t, file))
		writeIn(t, file, text)
		_, cmd := m.Update(fileEditedMsg{change: c, err: failed})
		settle(m, cmd)
	}
	if saved("a = 1\n", nil); !strings.Contains(m.status, "site.conf is unchanged") || readIn(t, file) != "a = 1\n" {
		t.Errorf("status %q", m.status)
	}
	if list, _ := m.backups.List("", file); len(list) != 0 {
		t.Error("looking at a file makes no backup")
	}
	typed(m, "d")
	saved("a = 2\n", nil)
	sees(t, m, "site.conf saved, B has the old version", "1│a = 2")
	if typed(m, "ctrl+z"); !strings.Contains(m.status, "B on the file has its old versions") {
		t.Errorf("Ctrl+Z: %q", m.status)
	}
	// While the question is open, somebody else changes the file.
	typed(m, "B", "enter")
	sees(t, m, "Save site.conf?", "a = 1", "a = 2")
	writeIn(t, file, "a = 3\n")
	typed(m, "down", "enter")
	sees(t, m, "Somebody else has changed the file", "a = 3")
	typed(m, "down", "enter")
	sees(t, m, "site.conf saved", "1│a = 1")
	if readIn(t, file) != "a = 1\n" {
		t.Errorf("after the backup %q", readIn(t, file))
	}
	typed(m, "B", "end", "enter")
	if m.menu != nil || !strings.Contains(m.status, "site.conf is like this already") {
		t.Errorf("status %q", m.status)
	}
	m.backups = transfer.Backups{}
	if saved("a = 4\n", nil); !m.statusBad || !strings.Contains(m.status, "no backup of the old version") {
		t.Errorf("status %q", m.status)
	}
	// What ssc may not write or read.
	c := m.changeOf(file)
	m.Update(fileReadMsg{asked: m.files.asked, change: c, err: os.ErrPermission})
	if m.status != "No permission to change site.conf." {
		t.Errorf("status %q", m.status)
	}
	if got := m.whyNoFile(here, os.ErrPermission, false); got != "No permission." {
		t.Error(got)
	}
}
