package tui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/sshtest"
	"github.com/NemesisRE/ssc/internal/transfer"
)

// filesLab has a model with the hosts of sshtest.Lab, and a folder with files, in which ssc
// has been started. All hosts have the files of this computer.
func filesLab(t *testing.T) (m *model, dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the test server needs a shell of Unix")
	}
	if _, err := exec.LookPath("scp"); err != nil {
		t.Skip("needs scp")
	}
	i18n.SetLanguage("en")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"src/index.html": "new", "src/robots.txt": "same", "src/assets/app.js": "js", "src/assets/more.js": "more",
		"web/index.html": "old text", "web/uploads/a.png": "png", "web/uploads/b.png": "png",
	} {
		writeIn(t, filepath.Join(dir, filepath.FromSlash(name)), text)
	}
	t.Chdir(filepath.Join(dir, "src"))
	config := sshtest.Lab(t)
	m = newModel(context.Background(), config, sshconfig.Resolver{Config: config})
	m.control.Children = false
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	settle(m, m.load(false))
	t.Cleanup(m.endFiles)
	return m, dir
}

func writeIn(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// someFiles shows files without any connection.
func someFiles(m *model) {
	f := &m.files
	if f.stop != nil {
		f.stop()
	}
	*f = filesState{targets: []fleet.Target{{Host: "web01"}, {Host: "db01"}}, session: &transfer.Session{}, has: map[string]fleet.Result{"web01": {State: fleet.Done}, "db01": {State: fleet.Failed}}}
	f.ctx, f.stop = context.WithCancel(m.ctx)
	list := []transfer.Entry{{Name: "conf", Dir: true}, {Name: "echo", Size: 1 << 20, Time: time.Unix(1e9, 0)}, {Name: "free", Size: 12}}
	f.sides = [2]filesSide{{dir: "/root/work", list: list}, {dir: "/root", list: list}}
}

func sees(t *testing.T, m *model, want ...string) {
	t.Helper()
	s := screen(m)
	for _, text := range want {
		if !strings.Contains(s, text) {
			t.Fatalf("%q is missing, status %q:\n%s", text, m.status, s)
		}
	}
}

func goes(m *model, dir string) { typed(m, "s", dir, "enter") }

func readIn(t *testing.T, path ...string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func fileAt(m *model) string {
	r, _ := m.selectedFile()
	return r.Name
}

// open shows the files of the hosts that a search finds, the folders src and web.
func open(t *testing.T, m *model, dir, hosts string) {
	t.Helper()
	typed(m, "s", hosts, "enter", "a", "z", "tab")
	goes(m, filepath.Join(dir, "web"))
	typed(m, "tab")
}

func TestUpload(t *testing.T) {
	m, dir := filesLab(t)
	open(t, m, dir, "web")
	sees(t, m, "From: this computer", "To: 2 hosts", "shown: web01", "● web01   ● web02", "uploads/", "assets/")
	typed(m, "a")
	sees(t, m, "3 selected", "upload (3)", "■ robots.txt")
	typed(m, "z")
	sees(t, m, "Copy to 2 hosts?", "▌ Cancel", "4 files, 13 B", "web01, web02:", "index.html", " -- ")
	if typed(m, "enter"); m.tab != tabFiles || readIn(t, dir, "web", "index.html") != "old text" {
		t.Fatal("Cancel has copied something")
	}
	typed(m, "z", "down", "enter")
	sees(t, m, "Copying: 2 ok, 0 not", "copied", "4 files, 13 B")
	if readIn(t, dir, "web", "index.html") != "new" || readIn(t, dir, "web", "assets", "app.js") != "js" {
		t.Error("the files are not there")
	}
	if typed(m, "enter"); !strings.Contains(screen(m), "no output") {
		t.Errorf("the output:\n%s", screen(m))
	}
	typed(m, "esc", "esc")
	sees(t, m, "From: this computer")
	if len(m.files.sides[here].marks) > 0 {
		t.Error("what has been copied is still selected")
	}
	if typed(m, "ctrl+z"); !strings.Contains(m.status, "does not undo copying") {
		t.Errorf("Ctrl+Z: %q", m.status)
	}
	if typed(m, "esc"); m.tab != tabHosts || m.files.session != nil {
		t.Error("Esc leads back to the hosts, and ends the connections")
	}
	// The same hosts again show the same folders.
	typed(m, "z")
	sees(t, m, "assets/", filepath.Join(filepath.Base(dir), "web"))
}

// Enter is for the way through the folders. It must never copy a file.
func TestEnterOnlyOpensFolders(t *testing.T) {
	m, dir := filesLab(t)
	open(t, m, dir, "web01")
	typed(m, "down", "enter")
	sees(t, m, "app.js", filepath.Join(filepath.Base(dir), "src", "assets"))
	typed(m, "down")
	if fileAt(m) != "app.js" {
		t.Fatalf("cursor on %q", fileAt(m))
	}
	before := screen(m)
	for _, a := range m.actions() {
		if a.key.Code == tea.KeyEnter {
			t.Errorf("Enter on a file: %q", a.text)
		}
	}
	if typed(m, "enter"); m.menu != nil || screen(m) != before {
		t.Errorf("Enter on a file did something:\n%s", screen(m))
	}
	if typed(m, "backspace"); fileAt(m) != "assets" {
		t.Errorf("after the way up, the cursor is on %q", fileAt(m))
	}
	typed(m, "home", "enter")
	sees(t, m, "src/", "web/")
	// The other side has its own cursor, and the arrows lead there as well.
	typed(m, "right", "end")
	if fileAt(m) != "index.html" {
		t.Errorf("at the right: %q", fileAt(m))
	}
	if typed(m, "left"); fileAt(m) != "src" {
		t.Errorf("at the left again: %q", fileAt(m))
	}
}

func TestMissingFolder(t *testing.T) {
	m, dir := filesLab(t)
	open(t, m, dir, "web")
	typed(m, "tab", "down", "enter")
	sees(t, m, "a.png")
	if err := os.RemoveAll(filepath.Join(dir, "web", "uploads")); err != nil {
		t.Fatal(err)
	}
	typed(m, "Q", "down", "enter") // where the folder is gone, the next one above is shown
	sees(t, m, "shown: web02", "uploads is missing, this is the folder above")
	m.files.sides[there].dir = filepath.Join(dir, "web", "uploads")
	typed(m, "tab", "end", "z")
	sees(t, m, "Copy to 2 hosts?", "the folder is not there:", "Create the missing folder on 2 hosts")
	if strings.Contains(screen(m), " -- ") {
		t.Error("there is no host to copy to")
	}
	typed(m, "down", " ")
	sees(t, m, "■ Create the missing folder", " -- ")
	if d := m.menu; !d.items[d.cursor].toggle {
		t.Error("the cursor does not stay on what was changed")
	}
	typed(m, "home", "down", "enter")
	sees(t, m, "Copying: 2 ok")
	if readIn(t, dir, "web", "uploads", "robots.txt") != "same" {
		t.Error("the file is not there")
	}
}

func TestTrialRun(t *testing.T) {
	m, dir := filesLab(t)
	open(t, m, dir, "web")
	typed(m, "a", "z")
	sees(t, m, "■ Copy only what differs", "Trial run")
	typed(m, "down", "down", "enter")
	sees(t, m, "This would be copied", "web01, web02", "+ assets/app.js", "~ index.html", "+ new, ~ replaced")
	if readIn(t, dir, "web", "index.html") != "old text" {
		t.Fatal("the trial run has changed something")
	}
	if typed(m, "esc"); m.menu == nil || m.menu.title != "Copy to 2 hosts?" {
		t.Fatal("Esc leads back to the first question")
	}
	typed(m, "enter")
	sees(t, m, "This would be copied")
	typed(m, "down", "enter")
	sees(t, m, "Copying: 2 ok")
	typed(m, "esc", "a", "z")
	sees(t, m, "Overwritten files", "None")
	typed(m, "down", "down", "enter")
	sees(t, m, "Nothing to do on these hosts")
	if strings.Contains(screen(m), "Copy like this") {
		t.Error("there is nothing to copy")
	}
	typed(m, "esc", "up", "enter") // the cursor is still at the trial run
	sees(t, m, "Copying: 2 ok", "nothing was different")
	typed(m, "esc", "a", "z", "down", "down", "down", " ")
	sees(t, m, "□ Copy only what differs", "scp -rp", "assets/app.js")
	typed(m, "esc", "z") // scp stays chosen
	sees(t, m, "□ Copy only what differs", "scp -rp")
}

// Each host gets the files in the best way that it allows, in the same run.
func TestWaysToCopy(t *testing.T) {
	m, dir := filesLab(t)
	typed(m, "s", "web", "enter", "a", "s", "esc", "s", "old", "enter", " ", "s", "esc", "z")
	job := transfer.Job{Up: true, From: filepath.Join(dir, "src"), Names: []string{"index.html"}, To: filepath.Join(dir, "web")}
	targets := []fleet.Target{{Host: "old"}, {Host: "web01"}, {Host: "web02"}}
	plans, err := m.files.session.Check(t.Context(), targets, job)
	if err != nil {
		t.Fatal(err)
	}
	plans[0].NoRsync, plans[2].NoRsync = "no rsync on the host", "no rsync on the host"
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 60}) // the paths of a Mac are long
	ask := func() { m.Update(filesCheckedMsg{asked: m.files.asked, plans: plans}) }
	ask()
	sees(t, m, "With scp, because these hosts have no SFTP", "scp -rp", "none, ssc copies by itself over SFTP")
	if m.files.session.HasRsync() {
		sees(t, m, "Without rsync", "no rsync on the host:", "rsync -rLpt")
	}
	typed(m, "down", "down", "enter")
	sees(t, m, "This would be copied", "web01, web02", "~ index.html", "Not tried, scp copies everything")
	typed(m, "down", "enter")
	sees(t, m, "Copying: 3 ok")
	typed(m, "end")
	sees(t, m, "none, ssc copies by itself over SFTP")
	typed(m, "enter")
	sees(t, m, "none, ssc copies by itself over SFTP", "no output")
	typed(m, "esc")
	m.runs = runState{}
	m.show(tabFiles)
	plans = plans[:1]
	ask()
	if s := screen(m); !strings.Contains(s, "Copy to old?") || strings.Contains(s, "Copy only what differs") || strings.Contains(s, "Trial") {
		t.Errorf("scp copies everything:\n%s", s)
	}
}

func TestDownload(t *testing.T) {
	m, dir := filesLab(t)
	open(t, m, dir, "web")
	typed(m, "a", "tab", "down", " ") // selecting at the other side ends the selection here
	sees(t, m, "To: this computer", "From: 2 hosts", "download (1)")
	if len(m.files.sides[here].marks) > 0 {
		t.Error("both sides have a selection")
	}
	typed(m, "tab", "z")
	sees(t, m, "Copy from 2 hosts?", "with a folder for each host", "web01 (2 files, 6 B)", "None")
	typed(m, "down", "enter")
	sees(t, m, "Copying: 2 ok")
	for _, host := range []string{"web01", "web02"} {
		if readIn(t, dir, "src", host, "uploads", "a.png") != "png" {
			t.Errorf("the files of %s are not there", host)
		}
	}
}

func TestHostWithoutSFTP(t *testing.T) {
	m, dir := filesLab(t)
	typed(m, "s", "old", "enter", "z")
	sees(t, m, "This host has no SFTP", "To: old")
	typed(m, "tab")
	goes(m, filepath.ToSlash(filepath.Join(dir, "web")))
	sees(t, m, filepath.Join(filepath.Base(dir), "web"))
	typed(m, "backspace", "tab", "down", "down", "z")
	sees(t, m, "Copy to old?", "not known, because the host has no SFTP")
	typed(m, "down", "enter")
	sees(t, m, "Copying: 1 ok")
	if readIn(t, dir, "web", "index.html") != "new" {
		t.Error("the file is not there")
	}
}

func TestHostsThatDoNotAnswer(t *testing.T) {
	m, dir := filesLab(t)
	typed(m, "a", "z") // the first one is off
	sees(t, m, "shown: off", "Connection refused", "No access to off")
	typed(m, "end", "z")
	if m.menu != nil || !strings.Contains(m.status, "no folder to copy to") {
		t.Errorf("status %q", m.status)
	}
	typed(m, "Q", "down", "down", "enter", "tab")
	goes(m, filepath.Join(dir, "web"))
	sees(t, m, "○ off", "● web01", "● web02", "No access to off")
	typed(m, "tab", "z")
	sees(t, m, "Copy to 4 hosts?", "Not on these hosts", "Connection refused:")
	typed(m, "esc", "tab")
	goes(m, "/no/such/folder")
	if !strings.Contains(m.status, "/no/such/folder is not there") || !strings.Contains(screen(m), "uploads/") {
		t.Errorf("status %q:\n%s", m.status, screen(m))
	}
	goes(m, "~")
	if home, _ := os.Getwd(); m.files.sides[there].dir != home { // where the server starts
		t.Errorf("~ leads to %q", m.files.sides[there].dir)
	}
	m.query, m.searching = "", false
	m.closeFiles()
	typed(m, "r", "z") // nothing may use a connection that is gone
}

func TestSearchFiles(t *testing.T) {
	m, dir := filesLab(t)
	open(t, m, dir, "web01")
	typed(m, "s", "robo", "enter")
	sees(t, m, "1 of 3", "▌ robots.txt")
	if typed(m, " ", "esc"); m.query != "" || fileAt(m) != "robots.txt" {
		t.Errorf("Esc clears the search first, cursor on %q", fileAt(m))
	}
	if typed(m, "esc"); len(m.files.active().marks) > 0 || m.tab != tabFiles {
		t.Error("then the selection")
	}
	typed(m, "s", "/tmp")
	sees(t, m, "3 of 3", "open the folder")
	typed(m, "esc", "end", "d")
	sees(t, m, "this computer", "4 B")
	if typed(m, "esc", "s", "nothing like this"); !strings.Contains(screen(m), "Nothing found.") {
		t.Error("no word about an empty search")
	}
	typed(m, "esc")
	empty := filepath.Join(dir, "empty")
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	goes(m, empty)
	sees(t, m, "This folder is empty.")
	if typed(m, "z"); !strings.Contains(m.status, "Select what to copy") {
		t.Errorf("status %q", m.status)
	}
	for _, key := range []string{"n", "e", "D", "x", "t", "J"} { // keys of other views
		if typed(m, key); m.menu != nil || m.form != nil || m.prompt != nil {
			t.Errorf("%s does something in the view for files", key)
		}
	}
}

func TestMouseInFiles(t *testing.T) {
	m, dir := filesLab(t)
	open(t, m, dir, "web01")
	above, _ := m.filesShape()
	first := m.layout().rows + above
	right, _ := m.sidePlace(there)
	click := func(x, y int, button tea.MouseButton) {
		_, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: button})
		settle(m, cmd)
	}
	if click(right+10, first+1, tea.MouseLeft); m.files.at != there || fileAt(m) != "uploads" {
		t.Fatalf("a click selects at the other side, not %q", fileAt(m))
	}
	click(right+10, first+1, tea.MouseLeft)
	sees(t, m, "a.png")
	click(10, first+2, tea.MouseLeft)
	typed(m, " ")
	if click(4, first+3, tea.MouseLeft); len(m.files.active().marks) != 2 {
		t.Errorf("a click on the box selects, not %v", m.files.active().marks)
	}
	if click(right+10, first+1, tea.MouseRight); m.menu == nil || m.menu.title != "a.png" {
		t.Error("a right click shows what can be done")
	}
	typed(m, "esc")
	_, cmd := m.Update(tea.MouseWheelMsg{X: 5, Y: first, Button: tea.MouseWheelDown})
	if settle(m, cmd); m.files.at != here {
		t.Error("the wheel moves where the mouse is")
	}
	// A narrow window has one side, a low one fewer lines.
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 14})
	sees(t, m, "From: this computer", "robots.txt")
	if strings.Contains(screen(m), "a.png") {
		t.Error("there is no room for both sides")
	}
	typed(m, "tab")
	sees(t, m, "a.png")
}

func TestSizeText(t *testing.T) {
	for size, want := range map[int64]string{0: "0 B", 999: "999 B", 1000: "1.0 KB", 4096: "4.0 KB", 15 << 10: "15 KB", 1000 << 10: "1.0 MB", 3 << 40: "3.0 TB"} {
		if got := sizeText(size); got != want {
			t.Errorf("%d is %q, not %q", size, got, want)
		}
	}
}

func TestAskBeforeShowingFiles(t *testing.T) {
	m, _ := realConfig(t, "Include @DIR@/config.d/*\n", "Host gate\n  HostName 192.0.2.1\n  ControlPath /nope/%C\n\nHost db01 db02\n  ProxyJump gate\n\nHost web01\n")
	typed(m, "s", "db", "enter", "a", "z")
	sees(t, m, "A jump host is not connected yet", "Connect gate and go on", "Not connected to gate")
	typed(m, "esc", "esc", "a", "s", "01", "enter")
	if typed(m, "z"); m.menu == nil {
		t.Fatal("no question, although hosts are left out")
	}
	sees(t, m, "Show the files of 1 host?", "web01", "2 selected hosts are hidden")
	if typed(m, "esc"); m.tab != tabHosts {
		t.Error("Esc opens the view")
	}
}

// An answer that comes late must not open a question over something else.
func TestLateAnswers(t *testing.T) {
	m := start(t, 120, 34)
	m.tab = tabFiles
	someFiles(m)
	plans := []transfer.Plan{{Host: "web01", Job: transfer.Job{Up: true}}}
	m.Update(filesCheckedMsg{asked: 7, plans: plans})
	m.Update(filesTriedMsg{asked: 7, plans: plans, trials: []transfer.Trial{{Host: "web01"}}})
	if m.menu != nil {
		t.Error("an old answer has opened a question")
	}
	if m.Update(filesCheckedMsg{err: errors.New("some are gone")}); m.status != "some are gone" {
		t.Errorf("status %q", m.status)
	}
	m.Update(filesReadMsg{side: here, number: 9, dir: "/other"})
	if m.files.sides[here].dir != "/root/work" {
		t.Error("an old answer has changed the folder")
	}
	m.files.sides[there].reading = 3
	if typed(m, "end", "z"); !strings.Contains(m.status, "still reading") {
		t.Errorf("status %q", m.status)
	}
	m.Update(filesReadMsg{side: there, number: 3, host: "web01", dir: "/secret", err: os.ErrPermission})
	if m.status != "no permission for /secret" {
		t.Errorf("status %q", m.status)
	}
	m.Update(filesTriedMsg{plans: plans, trials: []transfer.Trial{{Host: "web01", Err: "rsync: 12"}}})
	sees(t, m, "The trial run did not work", "rsync: 12")
}

func TestOverwritten(t *testing.T) {
	now := time.Unix(1e9, 0)
	file := func(name string, old *transfer.Entry) transfer.File {
		return transfer.File{Name: name, Time: now, Path: name, Old: old}
	}
	i18n.SetLanguage("en")
	files := []transfer.File{file("a", nil), file("b", &transfer.Entry{Time: now.Add(time.Hour)}), file("c", &transfer.Entry{Dir: true})}
	m := start(t, 120, 34)
	someFiles(m)
	got := m.overwritten([]transfer.Plan{{Files: files, More: true}}, true)
	if want := "b (newer there), c (a folder there), maybe more"; len(got) != 1 || got[0] != want {
		t.Errorf("%q, not %q", got, want)
	}
	files = []transfer.File{file("same", &transfer.Entry{Time: now}), file("link", &transfer.Entry{Time: now, Size: 1})}
	got = m.overwritten([]transfer.Plan{{Host: "a", Files: files}, {Host: "b", Files: files, Blind: true}}, false)
	if want := "a: |  link|b: |  not known, because the host has no SFTP"; strings.ReplaceAll(strings.Join(got, "|"), ":|", ": |") != want {
		t.Errorf("%q, not %q", got, want)
	}
	files = []transfer.File{file("a", nil), file("b", nil), file("c", nil)}
	var many []string
	for range mostFiles + 2 {
		many = append(many, "x")
	}
	if got := shortList(many); !strings.HasSuffix(got, "x, and 2 more") {
		t.Errorf("%q", got)
	}
	if got := filesText(files, true); got != "more than 3 files, 0 B" {
		t.Errorf("%q", got)
	}
}

func TestCopyResults(t *testing.T) {
	m := start(t, 120, 34)
	someFiles(m)
	c := &copyRun{session: &transfer.Session{}, job: transfer.Job{From: "/srv", To: "/root", Names: []string{"a"}}, commands: map[string]string{"web01": "scp a"}}
	run := fleet.Each(m.ctx, nil, nil)
	m.runs = runState{run: run, copy: c, snippet: snippetRow{Snippet: hostlist.Snippet{Name: "Copying"}}, results: []fleet.Result{
		{Host: "web01", State: fleet.Running}, {Host: "db01", State: fleet.Running}, {Host: "gate", State: fleet.Failed, Code: 1, Text: "disk full"},
	}}
	m.runs.group()
	m.show(tabResults)
	news := func(r fleet.Result) { m.Update(fleetMsg{run: run, results: []fleet.Result{r}}) }
	news(fleet.Result{Host: "web01", State: fleet.Running, Text: "45"})
	sees(t, m, "█████████░░░░░░░░░░░ 45 %", "failed", "disk full")
	news(fleet.Result{Host: "web01", State: fleet.Done})
	news(fleet.Result{Host: "web01", State: fleet.Running, Text: "99"}) // it was on its way
	news(fleet.Result{Host: "db01", State: fleet.Stopped})
	if s := screen(m); strings.Contains(s, "99 %") || !strings.Contains(s, "One file may not be complete.") {
		t.Errorf("results:\n%s", s)
	}
	m.files.targets[0].Host = "web01"
	m.tab = tabFiles
	m.files.at = here
	if typed(m, "end", "z"); !strings.Contains(m.status, "Copying is still running") {
		t.Errorf("status %q", m.status)
	}
	m.show(tabResults)
	if typed(m, "D"); !strings.Contains(m.status, "may not be complete") {
		t.Errorf("status %q", m.status)
	}
	typed(m, "end", "up", "enter")
	typed(m, "esc")
	for _, g := range m.runs.groups {
		if g.State == fleet.Stopped && !strings.Contains(g.explain(), "You have stopped it") {
			t.Errorf("%q", g.explain())
		}
	}
}
