package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
)

// command describes a subcommand. The help and the completions are made from it,
// so that they cannot miss one.
type command struct {
	name    string
	args    string // what follows it
	summary string
	details string // more than the summary, for its own help
	flags   []option
	words   []string // what its argument can be
	files   bool     // it takes any number of files
}

type option struct {
	name, value, summary string
	choices              []string // what the value can be, otherwise it is a file
}

func configOption() option {
	return option{name: "-F", value: i18n.T("file"), summary: i18n.T("use this SSH config instead of ~/.ssh/config")}
}

func commands() []command {
	config := configOption()
	list := []command{
		{
			name: "check", summary: i18n.T("look for problems in your SSH config"),
			details: i18n.T("The exit code is 1 if there are errors, so that scripts can use it."),
			flags:   []option{config},
		},
		{
			name: "list", summary: i18n.T("print all hosts"),
			details: i18n.T("The values are those that ssh really uses. With --format, each host also has the user,\nthe port, further names and the tags. If ssh cannot use a host, it has an error, and\nthe exit code is 1. The output is no shared list, not even as YAML: X in the interface\nwrites one."),
			flags:   []option{config, formatOption()},
		},
		{
			name: "ssh", args: "...", summary: i18n.T("run ssh and remember when you connected to which host"),
			details: i18n.T("All arguments go to ssh. To use it for every ssh at the prompt:\n\n  alias ssh='ssc ssh'"),
		},
		{
			name: "export-ansible", args: "< " + i18n.T("file"),
			summary: i18n.T("turn the output of \"ansible-inventory --list\" into a list of hosts"),
		},
		{
			name: "check-list", args: "<" + i18n.T("file") + "> ...", summary: i18n.T("check lists, for example in a pipeline"),
			details: i18n.T("- reads the standard input. Several files are checked as lists that are used together.\nThe exit code is 1 if there are errors, so that a pipeline fails. It needs neither an\nSSH config nor a terminal.") + `

  ssc check-list hosts.yaml`,
			flags: []option{{name: "--strict", summary: i18n.T("treat warnings as errors")}, formatOption()},
			files: true,
		},
		{
			name: "completion", args: "<" + i18n.T("shell") + ">", summary: i18n.T("print the completion for a shell"),
			details: i18n.T("How to use it:") + `

  bash        eval "$(ssc completion bash)"            # ~/.bashrc
  zsh         eval "$(ssc completion zsh)"             # ~/.zshrc, ` + i18n.T("after compinit") + `
  fish        ssc completion fish > ~/.config/fish/completions/ssc.fish
  powershell  ssc completion powershell | Out-String | Invoke-Expression   # $PROFILE
  nushell     ssc completion nushell | save -f ($nu.user-autoload-dirs.0 | path join ssc.nu)
  carapace    ssc completion carapace > ~/.config/carapace/specs/ssc.yaml
  lig         ssc completion lig > ~/.config/lig/specs/ssc.toml`,
			words: shells(),
		},
		{
			name: "paths", summary: i18n.T("print where ssc keeps its files, and what is in them"),
			details: i18n.T("The paths are those of this system, so they follow the XDG variables. ssc creates a\nfile only when it needs it."),
			flags:   []option{config},
		},
		{name: "version", summary: i18n.T("print the version")},
		{name: "help", args: "[" + i18n.T("command") + "]", summary: i18n.T("explain ssc or one of its commands")},
	}
	for _, c := range list {
		list[len(list)-1].words = append(list[len(list)-1].words, c.name)
	}
	return list
}

func find(name string) (command, bool) {
	list := commands()
	i := slices.IndexFunc(list, func(c command) bool { return c.name == name })
	if i < 0 {
		return command{}, false
	}
	return list[i], true
}

// useANSI reports whether w can display ANSI color escapes cleanly.
func useANSI(w io.Writer, getenv func(string) string, isTerminal func(*os.File) bool, enable func(*os.File) bool) bool {
	if getenv("NO_COLOR") != "" || getenv("TERM") == "dumb" {
		return false
	}
	f, ok := w.(*os.File)
	if !ok || !isTerminal(f) {
		return false
	}
	return enable(f)
}

// usage is the help for all of ssc.
func usage(w io.Writer) {
	rows := [][2]string{{"ssc", i18n.T("open the interface")}}
	for _, c := range commands() {
		rows = append(rows, [2]string{strings.TrimSpace("ssc " + c.name + " " + c.args), c.summary})
	}
	logo := draw.LogoText()
	if useANSI(w, os.Getenv, func(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }, enableANSI) {
		logo = draw.LogoANSI()
	}
	_, _ = fmt.Fprintf(w, "%s\n\nssc - SSH Session Console\n\n%s\n", logo, i18n.T("Usage:"))
	table(w, rows)
	_, _ = fmt.Fprintf(w, "\n%s\n", i18n.T("Options:"))
	optionTable(w, []option{configOption()})
	_, _ = fmt.Fprintf(w, "\n%s\n", i18n.T("The language follows your system. To change it, press , in the interface or set\nlanguage in ~/.config/ssc/config.yaml; SSC_LANG=de changes it for one call."))
}

func (c command) help(w io.Writer) {
	line := "ssc " + c.name
	if len(c.flags) > 0 {
		line += " [" + i18n.T("options") + "]"
	}
	_, _ = fmt.Fprintf(w, "%s\n\n%s\n  %s\n", c.summary, i18n.T("Usage:"), strings.TrimSpace(line+" "+c.args))
	if len(c.flags) > 0 {
		_, _ = fmt.Fprintf(w, "\n%s\n", i18n.T("Options:"))
		optionTable(w, c.flags)
	}
	if c.details != "" {
		_, _ = fmt.Fprintf(w, "\n%s\n", c.details)
	}
}

func optionTable(w io.Writer, list []option) {
	var rows [][2]string
	for _, o := range list {
		rows = append(rows, [2]string{strings.TrimSpace(o.name + " " + o.value), o.summary})
	}
	table(w, rows)
}

func table(w io.Writer, rows [][2]string) {
	width := 0
	for _, r := range rows {
		width = max(width, ansi.StringWidth(r[0]))
	}
	for _, r := range rows {
		_, _ = fmt.Fprintf(w, "  %s%s  %s\n", r[0], strings.Repeat(" ", width-ansi.StringWidth(r[0])), r[1])
	}
}

// settable is what the options set.
type settable struct {
	config string
	format format
	strict bool
}

// most is how many arguments a command takes, or -1 for any number.
func (c command) most() int {
	switch {
	case c.files:
		return -1
	case c.words != nil:
		return 1
	}
	return 0
}

// parse reads the options of a command. They can stand before or after it.
func (c command) parse(args []string, set *settable) ([]string, error) {
	flags := flag.NewFlagSet(c.name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	for _, o := range c.flags {
		switch o.name {
		case "-F":
			flags.StringVar(&set.config, "F", set.config, "")
		case "--format":
			flags.Var(&set.format, "format", "")
		case "--strict":
			flags.BoolVar(&set.strict, "strict", false, "")
		}
	}
	err := flags.Parse(args)
	return flags.Args(), err
}
