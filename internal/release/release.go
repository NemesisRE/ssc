// Package release finds out whether there is a newer ssc. It only asks GitHub for
// the public list of releases, and never downloads or replaces anything.
package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/xdg"
)

const (
	repository = "NemesisRE/ssc"
	previewTag = "preview" // a prerelease that moves with main

	// Page is where a person gets a new version.
	Page = "https://github.com/" + repository + "/releases"

	every   = 24 * time.Hour
	timeout = 10 * time.Second
)

// Release is one that GitHub offers.
type Release struct {
	Tag    string    `json:"tag"`
	Commit string    `json:"commit,omitempty"` // only of a preview
	Date   time.Time `json:"date"`             // of the commit, not of the release
}

// Preview reports whether this is the prerelease.
func (r Release) Preview() bool { return r.Tag == previewTag }

// URL is the page of the release.
func (r Release) URL() string { return Page + "/tag/" + r.Tag }

// Build is a program that can have a newer version.
type Build struct {
	Version string
	date    time.Time // of the commit
}

// Current describes the running program, which has the commit from the Go compiler.
func Current(version string) Build {
	b := Build{Version: version}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.time" {
				b.date, _ = time.Parse(time.RFC3339, s.Value)
			}
		}
	}
	return b
}

var (
	number  = regexp.MustCompile(`^v(\d{1,9})\.(\d{1,9})\.(\d{1,9})$`)
	preview = regexp.MustCompile(`^preview \(([0-9a-f]{7,40}), (\d{4}-\d\d-\d\d)\)$`) // see .goreleaser.yaml
)

// Known reports whether this is a release or a preview. A program that somebody has
// built from the source has nothing to compare.
func (b Build) Known() bool { return number.MatchString(b.Version) || preview.MatchString(b.Version) }

// Newer returns the releases that are newer than the program. One with a number is
// only interested in others with a number.
func (b Build) Newer(all []Release) []Release {
	var out []Release
	own := preview.FindStringSubmatch(b.Version)
	date := b.date
	if own != nil && date.IsZero() {
		date, _ = time.Parse(time.DateOnly, own[2])
	}
	for _, r := range all {
		var newer bool
		switch {
		case own == nil:
			newer = !r.Preview() && higher(r.Tag, b.Version)
		case r.Preview():
			newer = !strings.HasPrefix(r.Commit, own[1]) && !r.Date.Before(date)
		default:
			newer = r.Date.After(date)
		}
		if newer {
			out = append(out, r)
		}
	}
	return out
}

// higher compares two versions with three numbers.
func higher(a, b string) bool {
	x, y := number.FindStringSubmatch(a), number.FindStringSubmatch(b)
	if x == nil || y == nil {
		return false
	}
	for i := 1; i < len(x); i++ {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m > n
		}
	}
	return false
}

// Source is where the releases come from and where the last answer is kept.
type Source struct {
	API  string // empty for GitHub
	File string // empty keeps nothing
}

// DefaultPath returns the file with the last answer.
func DefaultPath() (string, error) {
	dir, err := xdg.State()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "releases.json"), nil
}

type answer struct {
	At       time.Time `json:"at"`
	Releases []Release `json:"releases"`
}

// Kept returns the last answer, and whether it is time to ask again.
func (s Source) Kept(now time.Time) (list []Release, old bool) {
	var a answer
	if data, err := os.ReadFile(s.File); err != nil || json.Unmarshal(data, &a) != nil {
		return nil, true
	}
	for _, r := range a.Releases {
		if r.valid() {
			list = append(list, r)
		}
	}
	age := now.Sub(a.At)
	return list, age >= every || age < 0
}

// Ask gets the newest release and the preview and keeps the answer. The request says
// nothing about the user, not even which version runs here.
func (s Source) Ask(ctx context.Context, now time.Time) ([]Release, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var out []Release
	for _, path := range []string{"latest", "tags/" + previewTag} {
		r, err := s.get(ctx, path)
		if err != nil {
			return nil, err
		}
		if r != nil {
			out = append(out, *r)
		}
	}
	if s.File != "" {
		if data, err := json.Marshal(answer{At: now, Releases: out}); err == nil {
			_ = xdg.WriteFile(s.File, append(data, '\n')) // then the next start asks again
		}
	}
	return out, nil
}

// get returns nil if there is no such release, or if its files are not there yet.
func (s Source) get(ctx context.Context, path string) (*Release, error) {
	api := s.API
	if api == "" {
		api = "https://api.github.com"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api+"/repos/"+repository+"/releases/"+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "ssc") // GitHub wants one
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, nil //nolint:nilnil // no release is no error
	default:
		return nil, fmt.Errorf("%s: %s", req.URL.Host, res.Status)
	}
	var found struct {
		Tag    string            `json:"tag_name"`
		Commit string            `json:"target_commitish"`
		Date   time.Time         `json:"created_at"` // GitHub takes the date of the commit
		Assets []json.RawMessage `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&found); err != nil {
		return nil, err
	}
	if len(found.Assets) == 0 {
		return nil, nil //nolint:nilnil // the files follow some minutes after the release
	}
	r := &Release{Tag: found.Tag, Date: found.Date}
	if r.Preview() {
		r.Commit = found.Commit
	}
	if !r.valid() {
		return nil, errors.New(i18n.Tf("unexpected answer from %s", req.URL.Host))
	}
	return r, nil
}

var commit = regexp.MustCompile(`^[0-9a-f]{40}$`)

// valid keeps everything else away from the terminal.
func (r Release) valid() bool {
	return !r.Date.IsZero() && (number.MatchString(r.Tag) || r.Preview() && commit.MatchString(r.Commit))
}
