package tui

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/inventory"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// imports is what the import tab knows. It is empty until the tab is opened.
type imports struct {
	rows     []importRow
	known    int // hosts that are in the config already
	skipped  int // entries that cannot be read
	errs     []string
	scanning bool
	done     bool
}

// importRow is a host that the config lacks, with the settings that patterns
// give it.
type importRow struct {
	inventory.Host
	picked   bool
	settings sshconfig.Settings
}

type (
	importMsg struct {
		found  imports
		survey *sshconfig.Survey // what it was compared with
		quiet  bool
	}
	importPlanMsg struct {
		plan  *edit.Plan
		count int
		err   error
	}
)

// scanImports reads all sources in the background. It says what it found, unless
// quiet.
func (m *model) scanImports(quiet bool) tea.Cmd {
	if m.survey == nil || m.imports.scanning {
		return nil
	}
	m.imports.scanning = true
	survey, resolver, ctx := m.survey, m.resolver, m.ctx
	known, hosts, ansible := m.knownHosts, m.hostsFile, m.own.AnsibleInventory
	before := map[string]bool{} // what the user has chosen so far
	for _, r := range m.imports.rows {
		before[strings.ToLower(r.Address)] = r.picked
	}
	return func() tea.Msg {
		var out imports
		var all []inventory.Host
		add := func(l inventory.List, err error) {
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				out.errs = append(out.errs, oneLine(err.Error()))
			}
			all = append(all, l.Hosts...)
			out.skipped += l.Skipped
		}
		read := func(path string, parse func([]byte, string) inventory.List) {
			if path == "" {
				return
			}
			data, err := os.ReadFile(path) //nolint:gosec // known_hosts and the hosts file
			add(parse(data, filepath.Base(path)), err)
		}
		if ansible != "" {
			l, err := inventory.Ansible(ansible)
			if errors.Is(err, fs.ErrNotExist) { // the user has named it, so say it
				err = errors.New(oneLine(err.Error()))
			}
			add(l, err)
		}
		read(known, inventory.KnownHosts)
		read(hosts, inventory.HostsFile)

		have := map[string]bool{}
		for i, h := range survey.Hosts {
			have[strings.ToLower(survey.Settings[i].HostName)] = true
			for _, n := range h.Names() {
				have[strings.ToLower(n)] = true
			}
		}
		for _, b := range survey.Bastions {
			have[strings.ToLower(b.Name)], have[strings.ToLower(b.Settings.HostName)] = true, true
		}
		var names []sshconfig.Host
		for _, h := range inventory.Merge(all) {
			key := strings.ToLower(h.Address)
			if have[key] {
				out.known++
				continue
			}
			picked, seen := before[key]
			out.rows = append(out.rows, importRow{Host: h, picked: picked || !seen && h.Full()})
			names = append(names, sshconfig.Host{Name: h.Address})
		}
		for i, s := range resolver.ResolveAll(ctx, names) {
			out.rows[i].settings = s
			if out.rows[i].Port != "" {
				out.rows[i].settings.Port = out.rows[i].Port
			}
		}
		out.done = true
		return importMsg{out, survey, quiet}
	}
}

func (m *model) imported(msg importMsg) tea.Cmd {
	m.imports = msg.found
	m.clamp()
	if msg.survey != m.survey { // the config has changed since
		return m.scanImports(msg.quiet)
	}
	if msg.quiet || m.tab != tabImport {
		return nil
	}
	if len(m.imports.errs) > 0 {
		m.say(strings.Join(m.imports.errs, "; "), true)
		return nil
	}
	text := i18n.Tf("%d new, %d in your config already", len(m.imports.rows), m.imports.known)
	if m.imports.skipped > 0 {
		text += ", " + i18n.Tf("%d hashed or unusable", m.imports.skipped)
	}
	m.say(text, false)
	return nil
}

// importCommand runs the keys of the import tab.
func (m *model) importCommand(name string) tea.Cmd {
	switch name {
	case "space":
		if i, ok := m.selected(); ok {
			m.imports.rows[i].picked = !m.imports.rows[i].picked
		}
	case "a":
		rows := m.visible(tabImport)
		all := !slices.ContainsFunc(rows, func(i int) bool { return !m.imports.rows[i].picked })
		for _, i := range rows {
			m.imports.rows[i].picked = !all
		}
	case "i":
		m.askInventory()
	}
	return nil
}

func (m *model) picked() []edit.Entry {
	var out []edit.Entry
	for _, r := range m.imports.rows {
		if r.picked {
			out = append(out, edit.Entry{Name: r.Name, Address: r.Address, Port: r.Port})
		}
	}
	return out
}

// planImport prepares the new entries, which takes a moment for many hosts.
func (m *model) planImport() tea.Cmd {
	list := m.picked()
	if len(list) == 0 {
		m.say(i18n.T("Nothing is selected, the space key does that"), false)
		return nil
	}
	if m.survey.Config.IncludedFile(edit.HostFile) == "" {
		return m.askSetup()
	}
	m.say(i18n.Tf("Preparing %d hosts …", len(list)), false)
	editor := m.editor()
	return func() tea.Msg {
		p, err := editor.NewHosts(m.ctx, list)
		return importPlanMsg{plan: p, count: len(list), err: err}
	}
}

func (m *model) confirmImport(msg importPlanMsg) tea.Cmd {
	m.status = ""
	return m.confirm(i18n.Tf("Create %d hosts?", msg.count), i18n.T("Create"), msg.plan, msg.err, func() string {
		return i18n.Tf("%d hosts created", msg.count)
	})
}

// askInventory asks for an Ansible inventory and remembers it.
func (m *model) askInventory() {
	m.prompt = newPrompt(i18n.T("Ansible inventory, a file or a folder:"), m.own.AnsibleInventory, inventory.Places(), func(path string) tea.Cmd {
		path = strings.TrimSpace(path)
		if path != "" {
			if _, err := inventory.Ansible(path); err != nil {
				m.prompt.err = oneLine(err.Error())
				return nil
			}
			if abs, err := filepath.Abs(inventory.Expand(path)); err == nil && !strings.HasPrefix(path, "~") {
				path = abs
			}
		}
		m.prompt, m.status = nil, ""
		m.own.AnsibleInventory = path
		if m.settings != "" {
			if err := config.Set(m.settings, "ansible_inventory", path); err != nil {
				m.say(oneLine(err.Error()), true)
			}
		}
		return m.scanImports(false)
	})
}
