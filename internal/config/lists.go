package config

import (
	"errors"
	"io/fs"
	"maps"
	"reflect"
	"slices"

	"go.yaml.in/yaml/v4"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/xdg"
	"github.com/NemesisRE/ssc/internal/yamlfile"
)

const listsKey = "lists"

// AddList writes a further list to the file, behind the others. The rest of
// the file stays as it is.
func AddList(path string, t List) error {
	data, err := xdg.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	data, err = yamlfile.AddItem(data, listsKey, "# Shared lists of hosts. The first one wins.\n", t)
	if err != nil {
		return errors.New(i18n.Tf("%s: %v", path, err))
	}
	return write(path, string(data), listsKey, func(all Config) bool {
		return len(all.Lists) > 0 && reflect.DeepEqual(all.Lists[len(all.Lists)-1], t)
	})
}

// RemoveList deletes a list and leaves the rest of the file as it is.
func RemoveList(path, name string) error {
	data, err := xdg.ReadFile(path)
	if err != nil {
		return err
	}
	data, err = yamlfile.ChangeItem(data, listsKey, called(name), nil)
	if err != nil {
		return errors.New(i18n.Tf("%s: %v", path, err))
	}
	return write(path, string(data), listsKey, func(all Config) bool {
		return !slices.ContainsFunc(all.Lists, func(t List) bool { return t.Name == name })
	})
}

func called(name string) func(*yaml.Node) bool {
	return func(item *yaml.Node) bool {
		var t List
		return item.Decode(&t) == nil && t.Name == name
	}
}

// SetTunnelPorts writes the user's own local ports for the tunnels of a list.
func SetTunnelPorts(path, name string, ports map[string]int) error {
	data, err := xdg.ReadFile(path)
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
		return slices.ContainsFunc(all.Lists, func(t List) bool { return t.Name == name && maps.Equal(t.TunnelPorts, ports) })
	})
}
