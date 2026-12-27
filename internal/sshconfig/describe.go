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
	case IncludeTooDeep:
		return i18n.Tf("Include %s is nested too deeply and is ignored", p.Subject)
	case Unreadable:
		return i18n.Tf("cannot read %s: %s", p.Subject, p.Detail)
	case BackupLoaded:
		return i18n.Tf("%s looks like a backup, but an Include loads it as well", p.Subject)
	case ResolveFailed:
		return i18n.Tf("ssh cannot use %q: %s", p.Subject, p.Detail)
	case AliasDiffers:
		return i18n.Tf("%s and %s are the same host, but ssh uses different values: %s", p.Subject, p.Detail, strings.Join(p.Suggestions, ", "))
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
	case IncludeInBlock:
		return []string{i18n.T("move the Include to the top of the file")}
	case BackupLoaded:
		return []string{i18n.T("move backups to a folder that no Include covers, e.g. ~/.ssh/config.backup")}
	case AliasDiffers:
		return []string{i18n.T("set these values in the Host block itself, a pattern only matches the name as typed")}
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
