// Package vpn stores the user's own VPNs and host assignments, checks whether
// VPNs are connected using portable checks, and resolves required VPNs along
// ProxyJump chains.
package vpn

import (
	"cmp"
	"errors"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/xdg"
)

const title = "# Your own VPNs and host assignments for ssc.\nversion: 1\n"

// Store holds the user's own VPN definitions and local host-to-VPN mappings.
// The file uses the shared-list format so entries can be copied to a shared list.
type Store struct {
	path  string
	saves int // counts changes, see Saves
	list  hostlist.List
	hosts map[string]string // lower-case host name -> VPN name
}

// HostEntry pairs all known names of a host with its local VPN assignment.
// An empty VPN removes the assignment, and None says that the host needs no VPN.
type HostEntry struct {
	Names []string
	VPN   string
}

// DefaultPath returns the VPN file of the current user.
func DefaultPath() (string, error) {
	dir, err := xdg.Data()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "vpns.yaml"), nil
}

// Open reads the store. A missing or empty file is an empty store.
func Open(path string) (*Store, error) {
	_, list, err := read(path)
	if err != nil {
		return nil, err
	}
	return makeStore(path, list), nil
}

func makeStore(path string, list hostlist.List) *Store {
	hosts := make(map[string]string, len(list.Hosts))
	for _, h := range list.Hosts {
		hosts[strings.ToLower(h.Name)] = cmp.Or(h.VPN, None)
	}
	return &Store{path: path, list: list, hosts: hosts}
}

func read(path string) ([]byte, hostlist.List, error) {
	data, err := xdg.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && len(data) == 0) {
		return []byte(title), hostlist.List{Version: 1}, nil
	}
	if err != nil {
		return nil, hostlist.List{}, err
	}
	l, err := hostlist.Parse(data)
	if err != nil {
		return nil, hostlist.List{}, err
	}
	if len(l.JumpHosts)+len(l.Tunnels)+len(l.Snippets) > 0 {
		return nil, hostlist.List{}, errors.New(i18n.Tf("%s can only have VPNs and host VPN assignments", path))
	}
	for _, h := range l.Hosts {
		if h.Address != "" || len(h.Aliases) > 0 || h.Port != 0 || h.User != "" || h.Jump != "" || len(h.Tags) > 0 {
			return nil, hostlist.List{}, errors.New(i18n.Tf("%s: %s can only have name and vpn", path, h.Name))
		}
	}
	return data, l, nil
}

// Saves tells whether the store has changed since an earlier look.
func (s *Store) Saves() int { return s.saves }

func (s *Store) use(list hostlist.List) {
	next := makeStore(s.path, list)
	next.saves = s.saves + 1
	*s = *next
}

// VPNs returns the user's own VPN definitions in the order of the file.
func (s *Store) VPNs() []hostlist.VPN { return slices.Clone(s.list.VPNs) }

// List returns the file content for validating edits against.
func (s *Store) List() hostlist.List {
	return hostlist.List{
		Version: 1,
		VPNs:    slices.Clone(s.list.VPNs),
		Hosts:   slices.Clone(s.list.Hosts),
	}
}

// HostVPN returns the local VPN assigned to any of names, None, or "" without an assignment.
func (s *Store) HostVPN(names []string) string {
	for _, n := range identity(names) {
		if v, ok := s.hosts[strings.ToLower(n)]; ok {
			return v
		}
	}
	return ""
}

// AllHostVPNs returns a copy of all local host-to-VPN assignments.
func (s *Store) AllHostVPNs() map[string]string {
	out := make(map[string]string, len(s.hosts))
	maps.Copy(out, s.hosts)
	return out
}

// ChangeVPN applies a VPN edit on top of what another window may have saved.
func (s *Store) ChangeVPN(c hostlist.VPNChange) error {
	data, _, err := read(s.path)
	if err != nil {
		return err
	}
	if data, err = c.Apply(data); err != nil {
		return err
	}
	if err := xdg.WriteFile(s.path, data); err != nil {
		return err
	}
	now, err := hostlist.Parse(data)
	if err != nil {
		return err
	}
	s.use(now)
	return nil
}

// SetHostVPN assigns vpnName (or clears it when empty) for a single host.
func (s *Store) SetHostVPN(names []string, vpnName string) error {
	return s.SetAllHostVPNs([]HostEntry{{Names: names, VPN: vpnName}})
}

// SetAllHostVPNs updates local VPN assignments for several hosts at once,
// storing each under the last (most complete) name so it survives short-name changes.
func (s *Store) SetAllHostVPNs(entries []HostEntry) error {
	entries = slices.DeleteFunc(slices.Clone(entries), func(e HostEntry) bool { return len(e.Names) == 0 })
	if len(entries) == 0 {
		return nil
	}
	data, list, err := read(s.path)
	if err != nil {
		return err
	}
	changed := false
	for _, e := range entries {
		names := identity(e.Names) // an IP address can be that of another host as well
		target := names[len(names)-1]
		vpnName := strings.TrimSpace(e.VPN)
		saved := strings.TrimPrefix(vpnName, None)
		updated := false
		for i := len(list.Hosts) - 1; i >= 0; i-- {
			old := list.Hosts[i]
			if !matchesAny(old.Name, names) {
				continue
			}
			if !updated && vpnName != "" && strings.EqualFold(old.Name, target) {
				updated = true
				if old.VPN == saved {
					continue
				}
				next := hostlist.Host{Name: old.Name, VPN: saved}
				if data, err = (hostlist.Change{Old: &old, New: &next}).Apply(data); err != nil {
					return err
				}
				list.Hosts[i] = next
				changed = true
				continue
			}
			if data, err = (hostlist.Change{Old: &old}).Apply(data); err != nil {
				return err
			}
			list.Hosts = slices.Delete(list.Hosts, i, i+1)
			changed = true
		}
		if !updated && vpnName != "" {
			next := hostlist.Host{Name: target, VPN: saved}
			if data, err = (hostlist.Change{New: &next}).Apply(data); err != nil {
				return err
			}
			list.Hosts = append(list.Hosts, next)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if err := xdg.WriteFile(s.path, data); err != nil {
		return err
	}
	now, err := hostlist.Parse(data)
	if err != nil {
		return err
	}
	s.use(now)
	return nil
}

func matchesAny(name string, names []string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(name, n) })
}
