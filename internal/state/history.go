package state

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/NemesisRE/ssc/internal/xdg"
)

// A history is a file with a line of JSON for each event, oldest first. Several ssc
// and ssh can add lines at the same time, which an embedded database either forbids or
// pays for with a large library. Two that shorten the file at once may lose a line.

const (
	// maxLog is the size at which the history of the checks loses its oldest lines.
	maxLog = 1 << 20
	// maxConnections is the same for the connections. Even right after that, a year with 40 of
	// them each day is left.
	maxConnections = 4 << 20
	// noteEvery is how often a host that stays the same gets a new line.
	noteEvery = time.Hour
	// sameNetwork is how close another answer has to be, to know that a host that
	// does not answer is not just out of reach for this computer.
	sameNetwork = 15 * time.Minute
)

type answer struct {
	At     time.Time `json:"at"`
	Target string    `json:"target"` // address, port and jump host
	Up     bool      `json:"up"`
	Reason string    `json:"reason,omitempty"` // why it is not up
}

// HistoryPath returns the file that lists when hosts did or did not answer.
func HistoryPath() (string, error) {
	dir, err := xdg.State()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "reachability.jsonl"), nil
}

// AddHistory notes the checks that say something new, and returns when each target
// has last answered, which the file knows to within noteEvery. Without any answer around the
// same time, the network was probably down, so a check that failed then does not count.
func AddHistory(path string, checks map[string]Check) (map[string]time.Time, error) {
	events, size := readLines[answer](path)
	last, up := map[string]answer{}, map[string]time.Time{}
	for _, a := range events {
		if !a.At.Before(last[a.Target].At) {
			last[a.Target] = a
		}
		if a.Up && a.At.After(up[a.Target]) {
			up[a.Target] = a.At
		}
	}
	var fresh []answer
	for target, c := range checks {
		at, before := c.At.UTC().Truncate(time.Second), last[target]
		if c.Up && at.After(up[target]) {
			up[target] = at
		}
		if !at.After(before.At) || c.Up == before.Up && at.Sub(before.At) < noteEvery || !c.Up && !anyUp(checks, c.At) {
			continue
		}
		fresh = append(fresh, answer{At: at, Target: target, Up: c.Up, Reason: c.Reason})
	}
	if size > maxLog {
		// The first and the last line say it all while a host stays the same.
		return up, shorten(path, maxLog, changes(append(events, fresh...)), func(a answer) string {
			if a.Up {
				return a.Target + " up"
			}
			return a.Target
		})
	}
	return up, appendLines(path, fresh...)
}

// Record is what the history knows about a target.
type Record struct {
	First    time.Time // the first check that counts
	Answered time.Time // the last answer, zero if none is known
	// Since and Until are the first and the last check after that answer. They are zero if
	// the target answered when it was checked last.
	Since, Until time.Time
}

// Records sums up the history by target. alive says which reasons for a check that failed
// still prove that something is there.
func Records(path string, alive func(reason string) bool) map[string]Record {
	events, _ := readLines[answer](path)
	slices.SortStableFunc(events, func(a, b answer) int { return a.At.Compare(b.At) }) // several ssc can write
	out := map[string]Record{}
	for _, a := range events {
		r, known := out[a.Target]
		if !known {
			r.First = a.At
		}
		switch {
		case a.Up || alive(a.Reason):
			r.Answered, r.Since, r.Until = a.At, time.Time{}, time.Time{}
		case r.Since.IsZero():
			r.Since, r.Until = a.At, a.At
		default:
			r.Until = a.At
		}
		out[a.Target] = r
	}
	return out
}

func anyUp(checks map[string]Check, at time.Time) bool {
	for _, c := range checks {
		if c.Up && c.At.Sub(at).Abs() <= sameNetwork {
			return true
		}
	}
	return false
}

// changes leaves out the lines between two others that say the same about a target.
func changes(events []answer) []answer {
	type run struct{ last, before int } // places in out, before is -1 at the start of a run
	runs := map[string]run{}
	var out []answer
	drop := map[int]bool{}
	for _, a := range events {
		r, known := runs[a.Target]
		at := len(out)
		out = append(out, a)
		if !known || out[r.last].Up != a.Up {
			runs[a.Target] = run{at, -1}
			continue
		}
		if r.before >= 0 {
			drop[r.last] = true
		}
		runs[a.Target] = run{at, r.last}
	}
	kept := out[:0]
	for i, a := range out {
		if !drop[i] {
			kept = append(kept, a)
		}
	}
	return kept
}

// readLines returns the events of a history and the size of the file. A broken line
// must not hide the others.
func readLines[T any](path string) (events []T, size int) {
	data, err := xdg.ReadFile(path)
	if err != nil {
		return nil, 0
	}
	for line := range bytes.Lines(data) {
		var e T
		if json.Unmarshal(line, &e) == nil {
			events = append(events, e)
		}
	}
	return events, len(data)
}

func appendLines[T any](path string, events ...T) error {
	if len(events) == 0 {
		return nil
	}
	var text bytes.Buffer
	for _, e := range events {
		line, err := json.Marshal(e)
		if err != nil {
			return err
		}
		text.Write(append(line, '\n'))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // ssc's own file
	if err != nil {
		return err
	}
	_, err = f.Write(text.Bytes())
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// shorten writes the newest events, up to half of the limit, and the last one of each
// key however old it is.
func shorten[T any](path string, limit int, events []T, key func(T) string) error {
	var lines [][]byte
	seen, size := map[string]bool{}, 0
	for _, e := range slices.Backward(events) {
		line, err := json.Marshal(e)
		if err != nil {
			return err
		}
		k := key(e)
		if size += len(line) + 1; size > limit/2 && seen[k] {
			continue
		}
		seen[k] = true
		lines = append(lines, append(line, '\n'))
	}
	var text bytes.Buffer
	for _, line := range slices.Backward(lines) {
		text.Write(line)
	}
	return xdg.WriteFile(path, text.Bytes())
}
