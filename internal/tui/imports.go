package tui

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/inventory"
	"github.com/NemesisRE/ssc/internal/natural"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// imports is what the views for import and export know. It is empty until one of
// them is opened.
type imports struct {
	rows     []importRow
	target   string // the list that rows were picked for, or ""
	ansible  string // the inventory that was read
	known    int    // hosts that are in the config already
	skipped  int    // entries that cannot be read
	errs     []string
	scanning bool
	done     bool
}

// importRow is a host that the config lacks, with the settings that patterns
// give it.
type importRow struct {
	inventory.Host
	picked   bool
	decided  bool // by the user, so a check changes nothing
	settings sshconfig.Settings
	own      *hostlist.Host // from the user's config, for a list or a file. For a tunnel, the host that it goes to.
	tunnel   *hostlist.Tunnel
	archived bool
	fromList bool // own comes from a list, so its user is meant for all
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
	survey, scan := m.survey, m.collect(m.target(), m.imports)
	return func() tea.Msg { return importMsg{scan(), survey, quiet} }
}

// collect returns what reads all sources for a target, and keeps what was selected
// for it in old.
func (m *model) collect(target string, old imports) func() imports {
	resolver, ctx := m.resolver, m.ctx
	have, own := m.importKnown(target)
	known, hosts, ansible := m.knownHosts, m.hostsFile, m.own.AnsibleInventory
	archived := m.archivedNames()
	before := map[string]importRow{} // what the user has chosen so far
	if old.target == target {        // a choice never moves on to another target
		for _, r := range old.rows {
			before[strings.ToLower(r.Address)] = r
		}
	}
	return func() imports {
		out := imports{target: target, ansible: ansible}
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

		var names []sshconfig.Host
		for _, h := range inventory.Merge(all) {
			key := strings.ToLower(h.Address)
			if have[key] {
				out.known++
				continue
			}
			out.rows = append(out.rows, importRow{Host: h, picked: before[key].picked, decided: before[key].decided})
			names = append(names, sshconfig.Host{Name: h.Address})
		}
		for i, s := range resolver.ResolveAll(ctx, names) {
			out.rows[i].settings = s
			if out.rows[i].Port != "" {
				out.rows[i].settings.Port = out.rows[i].Port
			}
		}
		for _, r := range own {
			was := before[strings.ToLower(r.Address)]
			r.picked, r.decided = was.picked, was.decided
			out.rows = append(out.rows, r)
		}
		for i, r := range out.rows {
			out.rows[i].archived = archived[strings.ToLower(r.Address)] && r.own == nil && r.tunnel == nil
		}
		slices.SortStableFunc(out.rows, func(a, b importRow) int {
			return cmp.Or(cmp.Compare(rank(a), rank(b)), natural.Compare(a.Address, b.Address))
		})
		out.done = true
		return out
	}
}

func (m *model) imported(msg importMsg) tea.Cmd {
	if msg.found.target != m.target() { // another view was opened since
		m.imports.scanning = false
		return m.scanImports(m.imports.done)
	}
	m.imports = msg.found
	m.pickReachable() // some have been checked before
	m.clamp()
	if msg.survey != m.survey || msg.found.ansible != m.own.AnsibleInventory { // something has changed since
		return m.scanImports(msg.quiet)
	}
	if !m.tab.picks() {
		return nil
	}
	if msg.quiet {
		return m.autoReach()
	}
	if len(m.imports.errs) > 0 {
		m.say(strings.Join(m.imports.errs, "; "), true)
		return m.autoReach()
	}
	text := i18n.Tf("%d new, %d in your config already", len(m.imports.rows), m.imports.known)
	switch t := m.target(); t {
	case "":
	case fileTarget:
		text = i18n.Count(len(m.imports.rows), "%d entry can go to a file", "%d entries can go to a file", len(m.imports.rows))
	default:
		text = i18n.Count(len(m.imports.rows), "%d entry is missing in the list %s", "%d entries are missing in the list %s", len(m.imports.rows), t)
	}
	if m.imports.skipped > 0 {
		text += ", " + i18n.Tf("%d hashed or unusable", m.imports.skipped)
	}
	if len(m.imports.rows) > 0 {
		text += ". " + i18n.T("P checks which ones answer.")
	}
	m.say(text, false)
	return m.autoReach()
}

// importCommand runs the keys of the views for import and export.
func (m *model) importCommand(name string) tea.Cmd {
	switch name {
	case "space":
		if i, ok := m.selected(); ok {
			m.imports.rows[i].picked, m.imports.rows[i].decided = !m.imports.rows[i].picked, true
		}
	case "a":
		m.pickNext()
	case "p":
		if i, ok := m.selected(); ok {
			return m.checkReach([]reachTarget{m.imports.rows[i].target()})
		}
	case "P":
		var all []reachTarget
		for _, i := range m.visible(m.tab) {
			all = append(all, m.imports.rows[i].target())
		}
		return m.checkReach(all)
	case "b":
		if i, ok := m.selected(); ok {
			return m.toggleBastionOf(m.imports.rows[i].target())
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
	if m.target() != "" {
		m.publishImport(false)
		return nil
	}
	if m.survey.Config.IncludedFile(edit.HostFile) == "" {
		return m.askSetup()
	}
	m.say(i18n.Count(len(list), "Preparing %d host …", "Preparing %d hosts …", len(list)), false)
	editor := m.editor()
	return func() tea.Msg {
		p, err := editor.NewHosts(m.ctx, list)
		return importPlanMsg{plan: p, count: len(list), err: err}
	}
}

func (m *model) confirmImport(msg importPlanMsg) tea.Cmd {
	m.status = ""
	title := i18n.Count(msg.count, "Create %d host?", "Create %d hosts?", msg.count)
	if n := m.pickedUnchecked(); n > 0 {
		title += " " + i18n.Tf("%d of them did not answer or were not checked.", n)
	}
	return m.confirm(title, i18n.T("Create"), msg.plan, msg.err, func() string {
		return i18n.Count(msg.count, "%d host created", "%d hosts created", msg.count)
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
