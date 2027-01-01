package cli

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
)

// listed is a host in the output for scripts. They depend on it: names stay, new
// ones can come. They are those of a list where it has them too.
type listed struct {
	Name    string   `json:"name" yaml:"name"`
	Aliases []string `json:"aliases" yaml:"aliases"`
	Address string   `json:"address" yaml:"address"`
	User    string   `json:"user" yaml:"user"`
	Port    string   `json:"port" yaml:"port"`
	Jump    string   `json:"jump" yaml:"jump"` // as in ProxyJump, empty for a direct connection
	Tags    []string `json:"tags" yaml:"tags"`
	File    string   `json:"file" yaml:"file"`
	Line    int      `json:"line" yaml:"line"`
	Error   string   `json:"error,omitempty" yaml:"error,omitempty"`
}

func listFor(f format, stdout, stderr io.Writer, s *sshconfig.Survey, own config.Config) int {
	code := exitOK
	tagsOf := hostTags(stderr, s, own)
	out := make([]listed, len(s.Hosts))
	for i, h := range s.Hosts {
		set := s.Settings[i]
		out[i] = listed{
			Name: h.Name, Aliases: append([]string{}, h.Aliases...), Address: set.HostName, User: set.User, Port: set.Port,
			Jump: set.ProxyJump, Tags: append([]string{}, tagsOf(h, set)...), File: h.File, Line: h.Line,
		}
		if set.Err != nil {
			out[i].Error, code = clean(set.Err.Error()), exitProblems
		}
	}
	if err := encode(stdout, f, out); err != nil {
		return fail(stderr, err)
	}
	return code
}

// hostTags returns a function for the tags of a host, those of the lists, the user's own
// and those of the patterns that apply to it.
func hostTags(stderr io.Writer, survey *sshconfig.Survey, own config.Config) func(sshconfig.Host, sshconfig.Settings) []string {
	var store *tags.Store
	if file, err := tags.DefaultPath(); err == nil {
		if store, err = tags.Open(file); err != nil { // the hosts are worth more
			_, _ = fmt.Fprintln(stderr, "ssc:", clean(i18n.Tf("The tags cannot be read: %v", err)))
		}
	}
	shared := map[string][]string{}
	if dir, err := hostlist.DefaultDir(); err == nil {
		var lists []hostlist.Named
		for _, t := range own.Lists {
			s := t.Source(dir)
			l, _ := s.Accepted()
			lists = append(lists, s.Named(l))
		}
		for _, h := range hostlist.Combine(lists, func(string) bool { return true }).Hosts {
			shared[strings.ToLower(h.Name)] = h.Tags
		}
	}
	return func(h sshconfig.Host, set sshconfig.Settings) []string {
		var list []string
		for _, n := range h.Names() {
			if t, ok := shared[strings.ToLower(n)]; ok {
				list = t
				break
			}
		}
		if store != nil {
			list, _ = hostlist.JoinTags(list, store.Get(h.Names()))
			for _, b := range survey.Patterns {
				if more := store.Get([]string{b.Title()}); len(more) > 0 && survey.Config.Applies(b, h, set) {
					list, _ = hostlist.JoinTags(list, more)
				}
			}
		}
		return list
	}
}

func list(stdout, stderr io.Writer, s *sshconfig.Survey) int {
	code := exitOK
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, i18n.T("NAME\tADDRESS\tJUMP HOST\tSOURCE"))
	for i, h := range s.Hosts {
		set := s.Settings[i]
		row := []string{h.Name, set.HostName, set.ProxyJump, h.File}
		if set.Err != nil {
			row[1], row[2] = "?", "?"
			code = exitProblems
			_, _ = fmt.Fprintf(stderr, "ssc: %s\n", clean(i18n.Tf("ssh cannot use %q: %s", h.Name, set.Err.Error())))
		}
		for j, v := range row {
			if row[j] = clean(v); row[j] == "" {
				row[j] = "-"
			}
		}
		_, _ = fmt.Fprintln(tw, strings.Join(row, "\t"))
	}
	if err := tw.Flush(); err != nil {
		return fail(stderr, err)
	}
	return code
}
