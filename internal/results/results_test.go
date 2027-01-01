package results

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/NemesisRE/ssc/internal/fleet"
)

var now = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

func answer(host, text string) fleet.Result {
	return fleet.Result{Host: host, State: fleet.Done, At: now, Took: 1200 * time.Millisecond, Output: fleet.Said([]byte(text))}
}

func save(t *testing.T, dir string, r Run) string {
	t.Helper()
	file, err := Save(dir, r)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func TestSaveAndRead(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "results")
	failed := answer("db01", "broken")
	failed.State, failed.Code = fleet.Failed, 3
	lost := fleet.Result{Host: "db02", State: fleet.Disconnected, Reason: "no answer", At: now}
	run := Run{Config: "/c/config", Snippet: "uptime", List: "ops", At: now, Results: []fleet.Result{
		answer("web01", "up"), answer("web02", "up"), failed, lost, {Host: "web03", State: fleet.Skipped},
	}}
	file := save(t, dir, run)
	save(t, dir, Run{Config: "/other", Snippet: "uptime", At: now.Add(time.Hour), Results: run.Results})

	data, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil || strings.Count(string(data), `"up"`) != 1 {
		t.Errorf("%v, the same output should be there once:\n%s", err, data)
	}
	if info, _ := os.Stat(filepath.Join(dir, file)); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("others can read it: %v", info.Mode())
	}
	runs := Read(dir, "/c/config", nil)
	if len(runs) != 1 || runs[0].Snippet != "uptime" || runs[0].List != "ops" || !runs[0].At.Equal(now) {
		t.Fatalf("runs %+v", runs)
	}
	if got := fmt.Sprint(runs[0].Results); got != fmt.Sprint(run.Results[:4]) {
		t.Errorf("got  %s\nwant %s", got, fmt.Sprint(run.Results[:4]))
	}
	if file := save(t, dir, Run{At: now, Results: run.Results[4:]}); file != "" {
		t.Error("nothing has run there, so there is nothing to save")
	}
	blocked := filepath.Join(dir, file) // a file instead of a folder
	if _, err := Save(blocked, run); err == nil {
		t.Error("no error although nothing was saved")
	}
}

// What ssc does not understand must not stop it, and a changed file counts at once.
func TestReadOthers(t *testing.T) {
	dir := t.TempDir()
	file := save(t, dir, Run{Config: "/c", Snippet: "a", At: now, Results: []fleet.Result{answer("web01", "x"), answer("web02", "y")}})
	sum := strings.Repeat("00", 32)
	for name, text := range map[string]string{
		"broken.json": "{",
		"newer.json":  `{"version": 2, "config": "/c"}`,
		"state.json":  `{"version": 1, "config": "/c", "outputs": [{"sum": "` + sum + `"}], "results": [{"host": "a", "state": "odd"}]}`,
		"output.json": `{"version": 1, "config": "/c", "results": [{"host": "a", "state": "done", "output": 1}]}`,
		"sum.json":    `{"version": 1, "config": "/c", "outputs": [{"sum": "zz"}], "results": [{"host": "a", "state": "done"}]}`,
		".ssc-123":    "half",
		"notes.txt":   "mine",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runs := Read(dir, "/c", nil)
	if len(runs) != 1 {
		t.Fatalf("%d runs", len(runs))
	}
	before := Digest(dir)
	if err := Forget(dir, runs, func(_ Run, host string) bool { return host == "web01" }); err != nil {
		t.Fatal(err)
	}
	if Digest(dir) == before {
		t.Error("another ssc would not notice the change")
	}
	runs = Read(dir, "/c", runs)
	if len(runs) != 1 || len(runs[0].Results) != 1 || runs[0].Results[0].Text != "y" {
		t.Fatalf("after the deletion: %+v", runs)
	}
	if err := Forget(dir, runs, func(Run, string) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, file)); err == nil {
		t.Error("a run without hosts is still there")
	}
	if err := Clear(dir); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 || left[0].Name() != "notes.txt" {
		t.Errorf("left: %v", left)
	}
}

func TestTidy(t *testing.T) {
	dir := t.TempDir()
	day := 24 * time.Hour
	for _, age := range []time.Duration{0, day, 8 * day} {
		save(t, dir, Run{Config: "/c", At: now.Add(-age), Results: []fleet.Result{answer("web01", "x")}})
	}
	// A crash has left this behind long ago.
	half := filepath.Join(dir, ".ssc-1")
	if err := os.WriteFile(half, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(half, now, now.Add(-9*day)); err != nil {
		t.Fatal(err)
	}
	left := func(keep time.Duration) int {
		t.Helper()
		if err := Tidy(dir, keep, now); err != nil {
			t.Fatal(err)
		}
		return len(files(dir))
	}
	if n := left(7 * day); n != 2 {
		t.Errorf("%d files after a week", n)
	}
	if n := left(0); n != 0 {
		t.Errorf("%d files although nothing should be kept", n)
	}
}

func TestLimits(t *testing.T) {
	dir := t.TempDir()
	var many []fleet.Result
	for i := range 40 { // 5 MiB, and no two are the same
		many = append(many, answer(fmt.Sprint("web", i), fmt.Sprint(i)+strings.Repeat("ä", 60<<10)+"end"))
	}
	for i := range 6 {
		save(t, dir, Run{Config: "/c", At: now.Add(time.Duration(i) * time.Minute), Results: many})
	}
	if err := Tidy(dir, time.Hour, now); err != nil {
		t.Fatal(err)
	}
	size := int64(0)
	for _, f := range files(dir) {
		size += f.Size()
	}
	runs := Read(dir, "/c", nil)
	if size > maxAll || len(runs) < 3 || !runs[0].At.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("%d bytes in %d runs, the newest from %v", size, len(runs), runs[0].At)
	}
	text := runs[0].Results[7].Text
	if !strings.HasPrefix(text, "7ä") || !strings.HasSuffix(text, "äend") || !strings.Contains(text, "left out") || strings.Contains(text, "\ufffd") {
		t.Errorf("shortened: %.20q … %q", text, text[len(text)-20:])
	}
}
