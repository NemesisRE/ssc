package edit

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"strings"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Team plans the file with the hosts from the team lists. Without text, the file
// goes away.
func (e Editor) Team(text string) (*Plan, error) {
	path := e.Survey.Config.IncludedFile(sshconfig.TeamFile)
	if path == "" {
		return nil, ErrNoInclude
	}
	p := &Plan{Wide: true}           // the lists can have patterns
	before, err := os.ReadFile(path) //nolint:gosec // ssc's own file in the SSH folder
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	c := FileChange{Path: path, before: before, exists: err == nil, after: []byte(text), remove: text == ""}
	if (c.exists || !c.remove) && (c.remove || !c.exists || !bytes.Equal(before, c.after)) {
		p.Changes = []FileChange{c}
	}
	return p, nil
}

// Own returns a function that reports whether the user's config has a name, apart
// from the team lists.
func (e Editor) Own() func(name string) bool {
	names := map[string]bool{}
	for _, b := range e.Survey.Config.Blocks {
		if b.Match || sshconfig.IsTeamFile(b.File) {
			continue
		}
		for _, n := range namesOf(b) {
			names[strings.ToLower(n)] = true
		}
	}
	return func(name string) bool { return names[strings.ToLower(name)] }
}
