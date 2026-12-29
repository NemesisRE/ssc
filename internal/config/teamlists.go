package config

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"reflect"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/yamlfile"
)

const listsKey = "lists"

// AddTeamList writes a further list to the file, behind the others. The rest of
// the file stays as it is.
func AddTeamList(path string, t TeamList) error {
	data, err := os.ReadFile(path) //nolint:gosec // ssc's own file
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	data, err = yamlfile.AddItem(data, listsKey, "# Shared lists of hosts. The first one wins.\n", t)
	if err != nil {
		return errors.New(i18n.Tf("%s: %v", path, err))
	}
	return write(path, string(data), listsKey, func(all Config) bool {
		return len(all.TeamLists) > 0 && reflect.DeepEqual(all.TeamLists[len(all.TeamLists)-1], t)
	})
}

// RemoveTeamList deletes a list and leaves the rest of the file as it is.
func RemoveTeamList(path, name string) error {
	data, err := os.ReadFile(path) //nolint:gosec // ssc's own file
	if err != nil {
		return err
	}
	data, err = yamlfile.ChangeItem(data, listsKey, called(name), nil)
	if err != nil {
		return errors.New(i18n.Tf("%s: %v", path, err))
	}
	return write(path, string(data), listsKey, func(all Config) bool {
		return !slices.ContainsFunc(all.TeamLists, func(t TeamList) bool { return t.Name == name })
	})
}

func called(name string) func(*yaml.Node) bool {
	return func(item *yaml.Node) bool {
		var t TeamList
		return item.Decode(&t) == nil && t.Name == name
	}
}

// SetTunnelPorts writes the user's own local ports for the tunnels of a list.
func SetTunnelPorts(path, name string, ports map[string]int) error {
	data, err := os.ReadFile(path) //nolint:gosec // ssc's own file
	if err != nil {
		return err
	}
	data, err = yamlfile.ChangeItem(data, listsKey, called(name), func(item *yaml.Node) error {
		if len(ports) == 0 {
			return yamlfile.SetField(item, "tunnel_ports", nil)
		}
		return yamlfile.SetField(item, "tunnel_ports", ports)
	})
	if err != nil {
		return errors.New(i18n.Tf("%s: %v", path, err))
	}
	return write(path, string(data), listsKey, func(all Config) bool {
		return slices.ContainsFunc(all.TeamLists, func(t TeamList) bool { return t.Name == name && maps.Equal(t.TunnelPorts, ports) })
	})
}
