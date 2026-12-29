package hostlist

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/natural"
)

// FromAnsible turns the output of `ansible-inventory --list` into a list. It
// keeps names, addresses, ports and groups, and drops every other variable: some
// of them are secrets. skipped says which hosts others could not use, for example
// because their address is a template.
func FromAnsible(r io.Reader) (l List, skipped []error, err error) {
	data, err := io.ReadAll(io.LimitReader(r, maxFile+1))
	if err != nil {
		return List{}, nil, err
	}
	if len(data) > maxFile {
		return List{}, nil, errors.New(i18n.T("The file is too large."))
	}
	var groups map[string]json.RawMessage
	if err := json.Unmarshal(data, &groups); err != nil {
		return List{}, nil, err
	}
	var meta struct {
		Hostvars map[string]struct {
			Host string          `json:"ansible_host"`
			Port json.RawMessage `json:"ansible_port"`
		} `json:"hostvars"`
	}
	if raw, ok := groups["_meta"]; ok {
		if err := json.Unmarshal(raw, &meta); err != nil {
			return List{}, nil, err
		}
	}
	found := map[string][]string{} // host -> tags
	for name, raw := range groups {
		var g struct {
			Hosts []string `json:"hosts"`
		}
		if name == "_meta" || json.Unmarshal(raw, &g) != nil {
			continue
		}
		for _, h := range g.Hosts {
			if name == "all" || name == "ungrouped" {
				found[h] = append(found[h], "")
			} else {
				found[h] = append(found[h], "Ansible:"+name)
			}
		}
	}
	l.Version = version
	for name, list := range found {
		list = slices.DeleteFunc(list, func(t string) bool { return t == "" })
		slices.SortFunc(list, natural.Compare)
		h := Host{Name: name, Tags: list}
		if v, ok := meta.Hostvars[name]; ok {
			if v.Host != name {
				h.Address = v.Host
			}
			_ = json.Unmarshal([]byte(strings.Trim(string(v.Port), `"`)), &h.Port) // a template stays 0
		}
		if wrong := h.Check(); len(wrong) > 0 {
			skipped = append(skipped, wrong...)
			continue
		}
		l.Hosts = append(l.Hosts, h)
	}
	if len(l.Hosts) == 0 {
		return List{}, skipped, errors.New(i18n.T("The inventory has no hosts."))
	}
	slices.SortFunc(l.Hosts, func(a, b Host) int { return natural.Compare(a.Name, b.Name) })
	return l, skipped, nil
}
