package hostlist

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/i18n"
)

// Pipeline is a file that checks the lists of a repository after every change.
type Pipeline struct {
	Kind   string // for people, such as GitLab
	Path   string
	Text   string // the whole file
	Exists bool   // there is another one already, which ssc never changes
}

const (
	gitlabFile = ".gitlab-ci.yml"
	githubFile = ".github/workflows/ssc-lists.yml"
)

// Pipelines returns what fits a repository: one of GitLab or GitHub if that is
// clear, otherwise both. It returns none if a pipeline checks the lists already. list
// is the file of the new list, build the version of ssc that runs.
func (s Source) Pipelines(ctx context.Context, f Found, list, build string) []Pipeline {
	files, fetch := checked(f, list), download(build)
	gitlab := Pipeline{Kind: "GitLab", Path: gitlabFile, Exists: slices.Contains(f.Paths, gitlabFile), Text: `# Checks the shared lists of ssc. One call for all of them, so that a jump host of one
# list counts for the others. Add --strict to fail for warnings as well.
check-ssc-lists:
  image: alpine:3
  before_script:
    - wget -qO /tmp/ssc.tar.gz ` + fetch + `
    - tar -xzf /tmp/ssc.tar.gz -C /tmp ssc
  script:
    - /tmp/ssc check-list ` + files + `
`}
	github := Pipeline{Kind: "GitHub", Path: githubFile, Exists: slices.Contains(f.Paths, githubFile), Text: `# Checks the shared lists of ssc. One call for all of them, so that a jump host of one
# list counts for the others. Add --strict to fail for warnings as well.
name: Shared lists
on:
  push:
  pull_request:
permissions:
  contents: read
jobs:
  check:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - run: curl -fsSLo /tmp/ssc.tar.gz ` + fetch + `
      - run: tar -xzf /tmp/ssc.tar.gz -C /tmp ssc
      - run: /tmp/ssc check-list ` + files + `
`}
	has := func(dir string) bool {
		return slices.ContainsFunc(f.Paths, func(p string) bool { return strings.HasPrefix(p, dir) })
	}
	address := strings.ToLower(s.Git)
	var out []Pipeline
	switch {
	case strings.Contains(address, "github"):
		out = []Pipeline{github}
	case strings.Contains(address, "gitlab"), has(gitlabFile):
		out = []Pipeline{gitlab}
	case has(".github/"):
		out = []Pipeline{github}
	default:
		out = []Pipeline{gitlab, github}
	}
	for _, p := range f.Paths {
		if p != gitlabFile && !strings.HasPrefix(p, ".github/workflows/") {
			continue
		}
		if text, err := s.git(ctx, "cat-file", "blob", fetchedRef+":"+p).Output(); err == nil && strings.Contains(string(text), "check-list") {
			return nil
		}
	}
	return out
}

// checked names the files for the pipeline: with a pattern that also finds later
// lists, unless a folder has other YAML files as well.
func checked(f Found, list string) string {
	lists := []string{list}
	for _, l := range f.Files {
		if !slices.Contains(lists, l.Path) {
			lists = append(lists, l.Path)
		}
	}
	var out []string
	for _, l := range lists {
		pattern := word(path.Dir(l)) + "/*" + path.Ext(l)
		if path.Dir(l) == "." {
			pattern = "./*" + path.Ext(l) // not an option, whatever its name is
		}
		others := slices.ContainsFunc(f.Paths, func(p string) bool {
			return path.Dir(p) == path.Dir(l) && path.Ext(p) == path.Ext(l) && !strings.HasPrefix(path.Base(p), ".") && !slices.Contains(lists, p)
		})
		if others {
			pattern = word(l)
		}
		if !slices.Contains(out, pattern) {
			out = append(out, pattern)
		}
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// word quotes a path for the shell if it needs that.
func word(text string) string {
	if plainPath.MatchString(text) {
		return text
	}
	return quote(text)
}

var plainPath = regexp.MustCompile(`^[A-Za-z0-9_./][A-Za-z0-9_./-]*$`)

// download is the address of the same version of ssc that runs here.
func download(build string) string {
	tag, name := "preview", "preview"
	if number, ok := strings.CutPrefix(build, "v"); ok && !strings.ContainsAny(number, " ()") {
		tag, name = build, number
	}
	return "https://github.com/NemesisRE/ssc/releases/download/" + tag + "/ssc_" + name + "_linux_amd64.tar.gz"
}

// ValidPath reports what is wrong with the path of a new list in a repository.
func ValidPath(file string) string {
	switch {
	case !isYAML(file):
		return i18n.T("The name of the file must end in .yaml or .yml.")
	case path.IsAbs(file) || path.Clean(file) != file || strings.HasPrefix(file, "../") || strings.HasPrefix(path.Base(file), ".") ||
		strings.ContainsAny(file, "\\:*?\"'<>|\n\t"):
		return i18n.T("This is not the path of a file in the repository.")
	}
	return ""
}
