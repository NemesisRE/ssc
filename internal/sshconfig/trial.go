package sshconfig

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Trial returns a resolver for a copy of the config in which some files have
// another content, by path, and a function that removes the copy. Nothing in the
// user's files changes.
func (r Resolver) Trial(path string, files map[string][]byte) (Resolver, func(), error) {
	home, err := HomeDir()
	if err != nil {
		return r, func() {}, err
	}
	dir, err := os.MkdirTemp("", "ssc-*")
	if err != nil {
		return r, func() {}, err
	}
	t := &trial{home: home, dir: dir, files: files, copies: map[string]string{}}
	remove := func() { _ = os.RemoveAll(dir) }
	main, err := t.copy(path)
	if err == nil {
		main, err = wrap("", main, r.Config == "", "")
	}
	if err != nil {
		remove()
		return r, func() {}, err
	}
	return Resolver{SSH: r.SSH, Config: main}, func() { _ = os.Remove(main); remove() }, nil
}

type trial struct {
	loader

	dir    string
	files  map[string][]byte
	copies map[string]string // path -> its copy
}

// copy writes a file whose Includes lead to copies as well.
func (t *trial) copy(path string) (string, error) {
	if name, ok := t.copies[path]; ok {
		return name, nil
	}
	name := filepath.Join(t.dir, strconv.Itoa(len(t.copies))+".conf")
	t.copies[path] = name // first, so that files which include each other come to an end
	data, changed := t.files[path]
	if !changed {
		var err error
		if data, err = os.ReadFile(path); err != nil { //nolint:gosec // a file of the user's SSH config
			return "", err
		}
	}
	lines := strings.Split(string(data), "\n")
	for i, l := range lines {
		key, args := SplitLine(strings.TrimPrefix(l, "\ufeff"))
		if !strings.EqualFold(key, "include") {
			continue
		}
		var includes []string
		for _, arg := range args {
			pattern, why := t.expand(arg)
			if why != "" { // only ssh can tell, for each host
				includes = append(includes, `Include "`+arg+`"`)
				continue
			}
			for _, file := range t.matches(pattern) {
				name, err := t.copy(file)
				if errors.Is(err, os.ErrPermission) {
					continue // ssh cannot read it either
				}
				if err != nil {
					return "", err
				}
				includes = append(includes, `Include "`+filepath.ToSlash(name)+`"`)
			}
		}
		lines[i] = strings.Join(includes, "\n")
	}
	return name, os.WriteFile(name, []byte(strings.Join(lines, "\n")), 0o600) //nolint:gosec // in our own folder
}

// matches returns the files of an Include in the order of ssh, also those that
// exist only in the trial.
func (t *trial) matches(pattern string) []string {
	var out []string
	found, _ := filepath.Glob(pattern)
	for _, m := range found {
		if info, err := os.Stat(m); err == nil && !info.IsDir() && !skipGlobMatch(pattern, m) { //nolint:gosec // as ssh does
			out = append(out, m)
		}
	}
	pattern = filepath.FromSlash(pattern) // Windows accepts both
	for file := range t.files {
		known := slices.ContainsFunc(out, func(f string) bool { return filepath.Clean(f) == filepath.Clean(file) })
		if ok, err := filepath.Match(pattern, file); err == nil && ok && !known && !skipGlobMatch(pattern, file) {
			out = append(out, file)
		}
	}
	slices.Sort(out)
	return out
}
