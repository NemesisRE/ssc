package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestProposals(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config")
	text := "Host web01 192.0.2.7\nHost *.example.com\nHost gate\nHost $(reboot)\n"
	if err := os.WriteFile(config, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	hosts := "192.0.2.7 gate web01"
	tests := []struct{ word, before, want string }{
		{"", "", "check check-list completion export-ansible help list paths ssh version"},
		{"-", "", "--help -F"},
		{"", "-F", ""},
		{"-", "list", "--format --help -F"},
		{"", "list --format", "json yaml"},
		{"", "check-list --format", "json yaml"},
		{"-", "check-list", "--format --help --strict"},
		{"", "list", ""},
		{"", "list -F", ""},
		{"", "help", "check check-list completion export-ansible help list paths ssh version"},
		{"", "help list", ""},
		{"", "completion", "bash carapace fish lig nushell powershell zsh"},
		{"", "nonsense", ""},
		{"", "ssh", hosts},
		{"", "ssh -v -p 22", hosts},
		{"", "ssh --", hosts},
		{"me@w", "ssh", "me@192.0.2.7 me@gate me@web01"},
		{"", "ssh -J", hosts},
		{"gate,", "ssh -J", "gate,192.0.2.7 gate,gate gate,web01"},
		{"", "ssh -i", ""},
		{"", "ssh -O", "cancel check exit forward proxy stop"},
		{"", "ssh web01", ""},
	}
	for _, tt := range tests {
		before := strings.Fields(tt.before)
		if len(before) > 0 && before[0] == "ssh" {
			before = append([]string{"-F", config}, before...)
		}
		var got []string
		for _, p := range proposals(tt.word, before) {
			got = append(got, p.value)
		}
		slices.Sort(got)
		if strings.Join(got, " ") != tt.want {
			t.Errorf("%q after %q: got %q, want %q", tt.word, tt.before, got, tt.want)
		}
	}
}

func TestCompletionFiles(t *testing.T) {
	for _, shell := range shells() {
		script, err := completion(shell)
		if err != nil || len(script) == 0 {
			t.Errorf("%s: %v", shell, err)
		}
	}
	spec, err := completion("carapace")
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Commands []struct{ Name string } }
	if err := yaml.Unmarshal(spec, &got); err != nil || len(got.Commands) != len(commands()) {
		t.Errorf("got %d commands, %v", len(got.Commands), err)
	}
}
