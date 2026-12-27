package config

import (
	"errors"
	"io/fs"
	"os"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/yamlfile"
)

const teamKey = "team_lists"

// AddTeamList writes a further list to the file, behind the others. The rest of
// the file stays as it is.
func AddTeamList(path string, t TeamList) error {
	data, err := os.ReadFile(path) //nolint:gosec // ssc's own file
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	data, err = yamlfile.AddItem(data, teamKey, "# Lists of hosts that teams share. The first one wins.\n", t)
	if err != nil {
		return errors.New(i18n.Tf("%s: %v", path, err))
	}
	return write(path, string(data), teamKey, func(all Config) bool {
		return len(all.TeamLists) > 0 && all.TeamLists[len(all.TeamLists)-1] == t
	})
}

// RemoveTeamList deletes a list and leaves the rest of the file as it is.
func RemoveTeamList(path, name string) error {
	data, err := os.ReadFile(path) //nolint:gosec // ssc's own file
	if err != nil {
		return err
	}
	data, err = yamlfile.ChangeItem(data, teamKey, func(item *yaml.Node) bool {
		var t TeamList
		return item.Decode(&t) == nil && t.Name == name
	}, nil)
	if err != nil {
		return errors.New(i18n.Tf("%s: %v", path, err))
	}
	return write(path, string(data), teamKey, func(all Config) bool {
		return !slices.ContainsFunc(all.TeamLists, func(t TeamList) bool { return t.Name == name })
	})
}
