package cli

import (
	"bytes"
	"embed"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/NemesisRE/ssc/internal/connect"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// completeCommand is what the scripts below run at each Tab. It gets the current
// word with a + in front, because some shells drop empty arguments, and then the
// words before it. It prints a value per line, and a description after a tab.
// Without any output, the shells offer files.
const completeCommand = "internal-complete"

//go:embed completions
var scripts embed.FS

var scriptFiles = map[string]string{
	"bash": "ssc.bash", "zsh": "ssc.zsh", "fish": "ssc.fish", "powershell": "ssc.ps1", "nushell": "ssc.nu",
}

func shells() []string {
	return []string{"bash", "zsh", "fish", "powershell", "nushell", "carapace", "lig"}
}

// completion returns the script for a shell, or the description of ssc for a
// program that completes in several shells.
func completion(shell string) ([]byte, error) {
	switch shell {
	case "carapace":
		return carapace()
	case "lig":
		return lig(), nil
	case "pwsh":
		shell = "powershell"
	case "nu":
		shell = "nushell"
	}
	file, ok := scriptFiles[shell]
	if !ok {
		return nil, fmt.Errorf("%s", i18n.Tf("there is no completion for %q, only for %s", shell, strings.Join(shells(), ", ")))
	}
	return scripts.ReadFile("completions/" + file)
}

// carapace knows ssh well, so ssc hands the arguments of `ssc ssh` over to it.
func carapace() ([]byte, error) {
	type completion struct {
		Flag          map[string][]string `yaml:"flag,omitempty"`
		Positional    [][]string          `yaml:"positional,omitempty,flow"`
		PositionalAny []string            `yaml:"positionalany,omitempty,flow"`
	}
	type spec struct {
		Name        string            `yaml:"name"`
		Description string            `yaml:"description"`
		Parsing     string            `yaml:"parsing,omitempty"`
		Flags       map[string]string `yaml:"flags,omitempty"`
		Completion  *completion       `yaml:"completion,omitempty"`
		Commands    []spec            `yaml:"commands,omitempty"`
	}
	flags := func(list []option) (map[string]string, map[string][]string) {
		names, values := map[string]string{}, map[string][]string{}
		for _, o := range list {
			if o.value != "" {
				from := o.choices
				if from == nil {
					from = []string{"$files"}
				}
				names[o.name+"="], values[strings.TrimLeft(o.name, "-")] = o.summary, from
			} else {
				names[o.name] = o.summary
			}
		}
		return names, values
	}
	top := spec{Name: "ssc", Description: "SSH Session Console", Completion: &completion{}}
	top.Flags, top.Completion.Flag = flags([]option{configOption()})
	for _, c := range commands() {
		s := spec{Name: c.name, Description: c.summary}
		switch {
		case c.name == "ssh":
			s.Parsing, s.Completion = "disabled", &completion{PositionalAny: []string{"$carapace.bridge.CarapaceBin([ssh])"}}
		case c.words != nil:
			s.Completion = &completion{Positional: [][]string{c.words}}
		case c.flags != nil:
			s.Completion = &completion{}
			s.Flags, s.Completion.Flag = flags(c.flags)
			if c.files {
				s.Completion.PositionalAny = []string{"$files"}
			}
		}
		top.Commands = append(top.Commands, s)
	}
	var b bytes.Buffer
	b.WriteString("# yaml-language-server: $schema=https://carapace.sh/schemas/command.json\n# ssc completion carapace\n")
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	err := enc.Encode(top)
	return b.Bytes(), err
}

func lig() []byte {
	var b strings.Builder
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(&b, format+"\n", args...) }
	options := func(table string, list []option) {
		for _, o := range list {
			line("\n[[%s]]\nname = %q\ndescription = %s", table, o.name, strconv.Quote(o.summary))
			switch {
			case o.choices != nil:
				line("args = { name = %q, suggestions = [%s] }", strings.TrimLeft(o.name, "-"), quoted(o.choices))
			case o.value != "":
				line("args = { name = %q, template = \"filepaths\" }", o.value)
			}
		}
	}
	line("# ssc completion lig\nname = \"ssc\"\ndescription = \"SSH Session Console\"")
	options("options", []option{configOption()})
	for _, c := range commands() {
		line("\n[[subcommands]]\nname = %q\ndescription = %s", c.name, strconv.Quote(c.summary))
		switch {
		case c.name == "ssh":
			line("loadSpec = \"ssh\"")
		case c.files:
			line("args = { name = %q, template = \"filepaths\", isVariadic = true }", i18n.T("file"))
		case c.words != nil:
			line("args = { name = %s, suggestions = [%s] }", strconv.Quote(strings.Trim(c.args, "[]<>")), quoted(c.words))
		}
		options("subcommands.options", c.flags)
	}
	return []byte(b.String())
}

func quoted(words []string) string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = strconv.Quote(w)
	}
	return strings.Join(out, ", ")
}

// proposal is a value that fits the current word.
type proposal struct{ value, text string }

// complete prints the proposals. It never complains: that would end up in the
// middle of the user's input.
func complete(w io.Writer, args []string) {
	if len(args) == 0 {
		return
	}
	for _, p := range proposals(strings.TrimPrefix(args[0], "+"), args[1:]) {
		_, _ = fmt.Fprintf(w, "%s\t%s\n", p.value, p.text)
	}
}

func proposals(word string, before []string) []proposal {
	config := ""
	for len(before) > 0 && strings.HasPrefix(before[0], "-") {
		if before[0] != "-F" {
			before = before[1:]
			continue
		}
		if len(before) == 1 {
			return nil // a file
		}
		config, before = before[1], before[2:]
	}
	dash := strings.HasPrefix(word, "-")
	if len(before) == 0 {
		if dash {
			return optionProposals([]option{configOption(), {name: "--help", summary: i18n.T("show this help")}})
		}
		var out []proposal
		for _, c := range commands() {
			out = append(out, proposal{c.name, c.summary})
		}
		return out
	}
	name, before := before[0], before[1:]
	c, ok := find(name)
	if ok && len(before) > 0 {
		for _, o := range c.flags {
			if o.name == before[len(before)-1] && o.choices != nil {
				var out []proposal
				for _, value := range o.choices {
					out = append(out, proposal{value: value})
				}
				return out
			}
		}
	}
	switch {
	case !ok, len(before) > 0 && before[len(before)-1] == "-F" && name != "ssh":
		return nil
	case name == "ssh":
		return sshProposals(word, before, config)
	case dash:
		return optionProposals(append(c.flags, option{name: "--help", summary: i18n.T("show this help")}))
	case len(before) > 0:
		return nil
	}
	var out []proposal
	for _, w := range c.words {
		text := ""
		if about, ok := find(w); ok {
			text = about.summary
		}
		out = append(out, proposal{w, text})
	}
	return out
}

func optionProposals(list []option) []proposal {
	var out []proposal
	for _, o := range list {
		out = append(out, proposal{o.name, o.summary})
	}
	return out
}

func sshProposals(word string, before []string, config string) []proposal {
	at := connect.At(before)
	if at.Config != "" {
		config = at.Config
	}
	switch {
	case at.Option == 'J':
		return hostProposals(word, config)
	case at.Option == 'O':
		return []proposal{{"check", ""}, {"forward", ""}, {"cancel", ""}, {"proxy", ""}, {"exit", ""}, {"stop", ""}}
	case at.Option != 0, at.Host != "":
		return nil
	case strings.HasPrefix(word, "-") && !at.Ended:
		return optionProposals(sshOptions())
	}
	return hostProposals(word, config)
}

// sshOptions are those that people type. ssh has some more.
func sshOptions() []option {
	return []option{
		{name: "-4", summary: i18n.T("only IPv4")},
		{name: "-6", summary: i18n.T("only IPv6")},
		{name: "-A", summary: i18n.T("forward the agent")},
		{name: "-C", summary: i18n.T("compress")},
		{name: "-D", summary: i18n.T("open a SOCKS proxy on a local port")},
		{name: "-F", summary: i18n.T("use this SSH config instead of ~/.ssh/config")},
		{name: "-f", summary: i18n.T("go to the background after the login")},
		{name: "-G", summary: i18n.T("print the settings and do not connect")},
		{name: "-i", summary: i18n.T("key file")},
		{name: "-J", summary: i18n.T("connect through a jump host")},
		{name: "-L", summary: i18n.T("forward a local port")},
		{name: "-l", summary: i18n.T("user")},
		{name: "-N", summary: i18n.T("run no command, only forward ports")},
		{name: "-O", summary: i18n.T("control a shared connection")},
		{name: "-o", summary: i18n.T("set an option of the SSH config")},
		{name: "-p", summary: i18n.T("port")},
		{name: "-q", summary: i18n.T("show no warnings")},
		{name: "-R", summary: i18n.T("forward a port of the server")},
		{name: "-T", summary: i18n.T("no terminal")},
		{name: "-t", summary: i18n.T("always a terminal")},
		{name: "-V", summary: i18n.T("print the version")},
		{name: "-v", summary: i18n.T("show what ssh does")},
		{name: "-W", summary: i18n.T("connect input and output with a host and port")},
		{name: "-X", summary: i18n.T("forward X11")},
	}
}

// shellSafe leaves out names that a shell would take apart.
var shellSafe = regexp.MustCompile(`^[\pL\pN_.:%+][\pL\pN_.:%+-]*$`)

// hostProposals reads only the files: at a Tab, there is no time to ask ssh about
// every host.
func hostProposals(word, config string) []proposal {
	if config == "" {
		var err error
		if config, err = sshconfig.DefaultPath(); err != nil {
			return nil
		}
	} else if rest, ok := strings.CutPrefix(config, "~/"); ok {
		if home, err := sshconfig.HomeDir(); err == nil {
			config = filepath.Join(home, rest)
		}
	}
	c, err := sshconfig.Load(config)
	if err != nil {
		return nil
	}
	// What is in front of the host stays: a user, or the jump hosts before it.
	prefix := word[:strings.LastIndexAny(word, "@,")+1]
	var out []proposal
	for _, h := range c.Hosts() {
		for i, n := range h.Names() {
			if !shellSafe.MatchString(n) {
				continue
			}
			text := i18n.T("host")
			if i > 0 {
				text = i18n.Tf("alias of %s", sshconfig.Clean(h.Name))
			}
			out = append(out, proposal{prefix + n, text})
		}
	}
	return out
}
