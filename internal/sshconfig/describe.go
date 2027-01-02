package sshconfig

import (
	"strconv"
	"strings"

	"github.com/NemesisRE/ssc/internal/i18n"
)

// Message explains the problem in the user's language.
func (p Problem) Message() string {
	switch p.Kind {
	case BracketPattern:
		return i18n.Tf("%q never matches: ssh knows only * and ? in patterns", p.Subject)
	case IncludeInBlock:
		return i18n.Tf("Include %s only applies inside %q", p.Subject, p.Detail)
	case IncludeLate:
		return i18n.Tf("Include %s comes after %q, whose values win", p.Subject, p.Detail)
	case IncludeTooDeep:
		return i18n.Tf("Include %s is nested too deeply and is ignored", p.Subject)
	case IncludeUnknown:
		return i18n.Tf("ssc does not read Include %s: %s", p.Subject, p.Detail)
	case Unreadable:
		return i18n.Tf("cannot read %s: %s", p.Subject, p.Detail)
	case BackupLoaded:
		return i18n.Tf("%s looks like a backup, but an Include loads it as well", p.Subject)
	case ResolveFailed:
		return i18n.Tf("ssh cannot use %q: %s", p.Subject, p.Detail)
	case AliasDiffers:
		return i18n.Tf("%s and %s are the same host, but ssh uses different values: %s", p.Subject, p.Detail, strings.Join(p.Suggestions, ", "))
	case NameTwice:
		return i18n.Tf("two hosts have the name %s, ssh always takes the first entry: %s", p.Subject, p.Detail)
	case ShortNamesDiffer:
		return i18n.Tf("these names miss settings that ssh uses for their full names: %s", p.Subject)
	case JumpLoop:
		return i18n.Tf("the jump host %s leads back to itself, ssh would start itself without end", p.Subject)
	case SlowExec:
		return i18n.Tf("reading the config takes long: ssh runs the command of %q for every host", p.Subject)
	}
	return string(p.Kind)
}

// Advice lists ways to fix the problem.
func (p Problem) Advice() []string {
	switch p.Kind {
	case BracketPattern:
		out := make([]string, 0, len(p.Suggestions))
		for _, s := range p.Suggestions {
			out = append(out, "Host "+s)
		}
		return out
	case IncludeInBlock, IncludeLate:
		return []string{i18n.T("move the Include to the top of the file")}
	case BackupLoaded:
		return []string{i18n.T("move backups to a folder that no Include covers, e.g. ~/.ssh/config.backup")}
	case AliasDiffers:
		return []string{
			i18n.T("set HostName to the full name in the Host block"),
			i18n.T("if a general Host * sets the value, write Match final all in its place"),
		}
	case NameTwice:
		return []string{i18n.Tf("remove %s from one of the two Host lines", p.Subject)}
	case JumpLoop:
		return []string{i18n.Tf("set ProxyJump none for %s, before the pattern that sets the jump host", p.Subject)}
	case SlowExec:
		return []string{i18n.T("write host or originalhost with the names in front of exec, then ssh runs the command only for them")}
	case ShortNamesDiffer:
		var out []string
		if len(p.Suggestions) > 0 {
			out = append(out, i18n.Tf("set ProxyJump none for %s first, or it would lead to itself", strings.Join(p.Suggestions, ", ")))
		}
		return append(out, i18n.T("open this entry in the messages of ssc, or add the line Match final all to your SSH config"))
	}
	return nil
}

// Label names the severity.
func (s Severity) Label() string {
	if s == Error {
		return i18n.T("error")
	}
	return i18n.T("warning")
}

// Where returns "file:line".
func (p Problem) Where() string {
	if p.Line == 0 {
		return p.File
	}
	return p.File + ":" + strconv.Itoa(p.Line)
}
