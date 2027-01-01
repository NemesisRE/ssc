package tui

import (
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Guessing only starts when nothing else fits, and never where a search removes all it found.
func TestSearchGuessesLast(t *testing.T) {
	m := start(t, 130, 30)
	names := func() string {
		var out []string
		for _, i := range m.visible(tabHosts) {
			out = append(out, m.survey.Hosts[i].Name)
		}
		return strings.Join(out, " ")
	}
	m.survey.Hosts = []sshconfig.Host{{Name: "k8s-worker-2"}, {Name: "k8s-worker-10"}, {Name: "k8sw-1"}}
	m.survey.Settings = make([]sshconfig.Settings, 3)
	m.repeats = make([]bool, 3)
	for query, want := range map[string]string{
		"k8sw":       "k8sw-1",
		"k8swo":      "k8s-worker-2 k8s-worker-10",
		"k8s*worker": "k8s-worker-2 k8s-worker-10",
		`/r-\d$`:     "k8s-worker-2",
	} {
		if m.query = query; names() != want {
			t.Errorf("%q finds %q instead of %q", query, names(), want)
		}
	}
	m.query = "/k8s("
	if s := screen(m); !strings.Contains(s, "expression not complete") || m.rowCount() != 0 {
		t.Errorf("%d rows\n%s", m.rowCount(), s)
	}
}

// Searching for a jump host finds itself, not everything behind it.
func TestSearchColumns(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	for _, tab := range []tab{tabHosts, tabBastions, tabTunnels, tabPatterns, tabSnippets, tabNetworks, tabResults, tabKeys, tabMessages, tabShared, tabList, tabImport} {
		for name, at := range searchFields(tab) {
			if at >= len(m.header(tab)) {
				t.Errorf("%s= has no column in %s", name, m.tabTitles()[tab].name)
			}
		}
	}
	jump := ""
	for _, s := range m.survey.Settings {
		if v := jumpValue(s); v != noJump {
			jump = v
		}
	}
	count := func(query string) int { m.query = query; return m.rowCount() }
	if n, behind := count(jump), count("jump="+jump); jump == "" || n != 1 || behind == 0 {
		t.Errorf("%q finds %d hosts, with jump= %d", jump, n, behind)
	}
	if all, direct := count(""), count("jump=none"); direct == 0 || direct == all {
		t.Errorf("%d of %d are direct", direct, all)
	}
	host := m.survey.Hosts[0].Names()
	if err := m.tags.Set(host, []string{"ENV::prod", "SVC:shop"}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"tag=prod", "tag=ENV::prod", "tag=shop tag=prod", "tag=/^svc:"} {
		if count(q) != 1 {
			t.Errorf("%q finds %d", q, m.rowCount())
		}
	}
	if count("shop") != 0 || !strings.Contains(screen(m), "tag=") {
		t.Errorf("a tag needs its name:\n%s", screen(m))
	}
	if count("port=22") == 0 {
		t.Error("no port")
	}
}

// A search for a snippet also finds words of its command, unless it asks for the name.
func TestSearchSnippets(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addSnippets(t, m)
	m.tab = tabSnippets
	for query, want := range map[string]int{"reboot": 1, "HOME": 1, "host=reboot": 1, "host=HOME": 0, "source=local": 2, "source=list": 0} {
		if m.query = query; m.rowCount() != want {
			t.Errorf("%q finds %d instead of %d", query, m.rowCount(), want)
		}
	}
}
