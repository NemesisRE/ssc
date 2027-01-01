// Package results keeps what snippets have answered for some days. It may contain secrets,
// so the files are only for their owner, and nothing stays longer than the user wants.
package results

import (
	"cmp"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// Each run has a file of its own, so that several ssc never change the same one when they
// save. All files together, and the output in each of them, have a limit.
const (
	maxAll = 8 << 20
	maxRun = 2 << 20
	ending = ".json"
)

// Run is a snippet that ran on some hosts.
type Run struct {
	Config  string // the SSH config with the hosts
	Snippet string
	List    string // the shared list with the snippet, empty for an own one
	At      time.Time
	Results []fleet.Result

	// File is its name in the folder, empty before it is saved.
	File string
	seen stamp
}

type (
	stamp struct {
		size int64
		time time.Time
	}
	// runFile is a run as it is saved. Hosts with the same output share it.
	runFile struct {
		Version int       `json:"version"`
		Config  string    `json:"config"`
		Snippet string    `json:"snippet"`
		List    string    `json:"list,omitempty"`
		At      time.Time `json:"at"`
		Outputs []output  `json:"outputs"`
		Results []result  `json:"results"`
	}
	output struct {
		Text string `json:"text"`
		Sum  string `json:"sum"` // of the whole output, see fleet.Output
	}
	result struct {
		Host   string    `json:"host"`
		At     time.Time `json:"at"`
		State  string    `json:"state"`
		Code   int       `json:"code,omitempty"`
		Reason string    `json:"reason,omitempty"`
		Took   int64     `json:"took_ms"`
		Output int       `json:"output"` // place in Outputs
	}
)

// states are those that are saved. A host where nothing was started has no result.
var states = map[fleet.State]string{
	fleet.Done: "done", fleet.Failed: "failed", fleet.Disconnected: "disconnected",
	fleet.TooSlow: "too-slow", fleet.Stopped: "stopped",
}

// DefaultDir returns the folder of the current user.
func DefaultDir() (string, error) {
	dir, err := xdg.State()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "results"), nil
}

// files returns what is in the folder. An unfinished file, which a crash has left behind,
// counts as well, because it can contain an output.
func files(dir string) []fs.FileInfo {
	entries, _ := os.ReadDir(dir) // a missing folder is an empty one
	var out []fs.FileInfo
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ending) && !strings.HasPrefix(e.Name(), ".ssc-") {
			continue
		}
		if info, err := e.Info(); err == nil {
			out = append(out, info)
		}
	}
	return out
}

func stampOf(info fs.FileInfo) stamp { return stamp{info.Size(), info.ModTime()} }

// Digest changes when a file comes, goes or changes.
func Digest(dir string) string {
	var out strings.Builder
	for _, f := range files(dir) {
		_, _ = fmt.Fprintf(&out, "%q %d %d\n", f.Name(), f.Size(), f.ModTime().UnixNano())
	}
	return out.String()
}

// Read returns the runs on hosts of an SSH config, the newest one first. It reads only the
// files that are not among the known runs. What cannot be read is left out.
func Read(dir, config string, known []Run) []Run {
	var out []Run
	for _, f := range files(dir) {
		at := slices.IndexFunc(known, func(r Run) bool { return r.File == f.Name() && r.seen == stampOf(f) })
		if at >= 0 {
			out = append(out, known[at])
			continue
		}
		if r, err := read(dir, f); err == nil && r.Config == key(config) {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b Run) int { return cmp.Or(b.At.Compare(a.At), strings.Compare(b.File, a.File)) })
	return out
}

func read(dir string, info fs.FileInfo) (Run, error) {
	if !strings.HasSuffix(info.Name(), ending) {
		return Run{}, fs.ErrInvalid
	}
	data, err := xdg.ReadFile(filepath.Join(dir, info.Name()))
	if err != nil {
		return Run{}, err
	}
	var f runFile
	if err := json.Unmarshal(data, &f); err != nil {
		return Run{}, err
	}
	if f.Version != 1 {
		return Run{}, fs.ErrInvalid
	}
	r := Run{Config: f.Config, Snippet: f.Snippet, List: f.List, At: f.At, File: info.Name(), seen: stampOf(info)}
	for _, h := range f.Results {
		next := fleet.Result{Host: h.Host, At: h.At, Code: h.Code, Reason: h.Reason, Took: time.Duration(h.Took) * time.Millisecond}
		for state, name := range states {
			if name == h.State {
				next.State = state
			}
		}
		if next.State == fleet.Waiting || h.Output < 0 || h.Output >= len(f.Outputs) {
			return Run{}, fs.ErrInvalid
		}
		o := f.Outputs[h.Output]
		sum, err := hex.DecodeString(o.Sum)
		if err != nil || len(sum) != len(next.Sum) {
			return Run{}, fs.ErrInvalid
		}
		next.Text = o.Text
		copy(next.Sum[:], sum)
		r.Results = append(r.Results, next)
	}
	return r, nil
}

// Save writes a run and returns the name of its file, which is empty if there was nothing to
// save.
func Save(dir string, r Run) (string, error) {
	r.Config = key(r.Config)
	r.File = r.At.UTC().Format("20060102-150405.000000000") + ending
	r.Results = slices.DeleteFunc(slices.Clone(r.Results), func(h fleet.Result) bool { return states[h.State] == "" })
	if len(r.Results) == 0 {
		return "", nil
	}
	return r.File, write(dir, r)
}

func write(dir string, r Run) error {
	f := runFile{Version: 1, Config: r.Config, Snippet: r.Snippet, List: r.List, At: r.At}
	places, size := map[string]int{}, 0
	for _, h := range r.Results {
		sum := hex.EncodeToString(h.Sum[:])
		at, known := places[sum+h.Text]
		if !known {
			at = len(f.Outputs)
			places[sum+h.Text] = at
			f.Outputs = append(f.Outputs, output{Text: h.Text, Sum: sum})
			size += len(h.Text)
		}
		f.Results = append(f.Results, result{
			Host: h.Host, At: h.At, State: states[h.State], Code: h.Code, Reason: h.Reason,
			Took: h.Took.Milliseconds(), Output: at,
		})
	}
	if size > maxRun {
		for i := range f.Outputs {
			f.Outputs[i].Text = shorten(f.Outputs[i].Text, maxRun/len(f.Outputs))
		}
	}
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return xdg.WriteFile(filepath.Join(dir, r.File), append(data, '\n'))
}

// shorten leaves out the middle of a text.
func shorten(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	head, tail := limit/2, len(text)-limit/2
	for head > 0 && !utf8.RuneStart(text[head]) {
		head--
	}
	for tail < len(text) && !utf8.RuneStart(text[tail]) {
		tail++
	}
	return text[:head] + "\n" + i18n.Tf("[… %d KiB left out …]", (tail-head+1023)/1024) + "\n" + text[tail:]
}

// Tidy removes runs that are older than keep, and the oldest ones if all together are too
// large. The newest one always stays, unless it is too old.
func Tidy(dir string, keep time.Duration, now time.Time) error {
	type old struct {
		name string
		at   time.Time
		size int64
	}
	var all []old
	for _, f := range files(dir) {
		at, err := time.Parse("20060102-150405", strings.SplitN(f.Name(), ".", 2)[0])
		if err != nil { // not finished
			at = f.ModTime()
		}
		all = append(all, old{f.Name(), at, f.Size()})
	}
	slices.SortFunc(all, func(a, b old) int { return b.at.Compare(a.at) })
	var errs []error
	size := int64(0)
	for i, f := range all {
		size += f.size
		if now.Sub(f.at) >= keep || size > maxAll && i > 0 {
			errs = append(errs, remove(dir, f.name))
		}
	}
	return errors.Join(errs...)
}

// remove does not mind if another ssc was faster.
func remove(dir, name string) error {
	if err := xdg.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Forget removes some hosts from the runs, and runs without any other host completely.
func Forget(dir string, runs []Run, gone func(r Run, host string) bool) error {
	var errs []error
	for _, r := range runs {
		before := len(r.Results)
		r.Results = slices.DeleteFunc(slices.Clone(r.Results), func(h fleet.Result) bool { return gone(r, h.Host) })
		switch len(r.Results) {
		case before:
		case 0:
			errs = append(errs, remove(dir, r.File))
		default:
			errs = append(errs, write(dir, r))
		}
	}
	return errors.Join(errs...)
}

// Rename gives a host another name in the runs.
func Rename(dir string, runs []Run, old, name string) error {
	var errs []error
	for _, r := range runs {
		changed := false
		r.Results = slices.Clone(r.Results)
		for i := range r.Results {
			if h := &r.Results[i]; strings.EqualFold(h.Host, old) {
				h.Host, changed = name, true
			}
		}
		if changed {
			errs = append(errs, write(dir, r))
		}
	}
	return errors.Join(errs...)
}

// Clear removes everything, also the results of other SSH configs.
func Clear(dir string) error {
	var errs []error
	for _, f := range files(dir) {
		errs = append(errs, remove(dir, f.Name()))
	}
	return errors.Join(errs...)
}

func key(config string) string {
	if abs, err := filepath.Abs(config); err == nil {
		return abs
	}
	return config
}
