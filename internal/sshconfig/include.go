package sshconfig

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/NemesisRE/ssc/internal/i18n"
)

var versionOfSSH = regexp.MustCompile(`^OpenSSH_(?:for_Windows_)?(\d+)\.(\d+)`)

// expandsIncludes reports whether ssh replaces variables in an Include, as it does from
// OpenSSH 9.9 on. An older one looks for a file with the variable in its name.
var expandsIncludes = sync.OnceValue(func() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	said, _ := exec.CommandContext(ctx, "ssh", "-V").CombinedOutput()
	return knowsVariables(string(said))
})

func knowsVariables(version string) bool {
	m := versionOfSSH.FindStringSubmatch(version)
	if m == nil {
		return false
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	return major > 9 || major == 9 && minor >= 9
}

// expand turns an Include argument into an absolute glob pattern. Relative
// paths are relative to ~/.ssh, no matter where the including file is. If ssc cannot
// know the path, it returns why.
func (l *loader) expand(arg string) (pattern, why string) {
	if strings.Contains(arg, "%") || strings.Contains(arg, "${") {
		if !expandsIncludes() {
			return "", i18n.T("only OpenSSH 9.9 and newer replace variables here")
		}
		if arg, why = l.variables(arg); why != "" {
			return "", why
		}
	}
	if strings.HasPrefix(arg, "~") {
		end := strings.IndexFunc(arg, func(r rune) bool { return r == '/' || runtime.GOOS == "windows" && r == '\\' })
		if end < 0 {
			end = len(arg)
		}
		home := l.home
		if name := arg[1:end]; name != "" {
			u, err := user.Lookup(name)
			if err != nil || u.HomeDir == "" {
				return "", i18n.Tf("there is no user %s on this computer", name)
			}
			home = u.HomeDir
		}
		return filepath.Join(home, arg[end:]), ""
	}
	if filepath.IsAbs(arg) {
		return filepath.Clean(arg), ""
	}
	return filepath.Join(l.home, ".ssh", arg), ""
}

// variables replaces ${NAME} and the tokens that are the same for every host. What they
// stand for is not replaced again.
func (l *loader) variables(arg string) (path, why string) {
	var out strings.Builder
	for i := 0; i < len(arg); i++ {
		switch {
		case strings.HasPrefix(arg[i:], "${"):
			name, _, closed := strings.Cut(arg[i+2:], "}")
			value, ok := os.LookupEnv(name)
			if !closed || !ok {
				return "", i18n.Tf("the variable %s is not set", "${"+name+"}")
			}
			out.WriteString(value)
			i += len(name) + 2
		case arg[i] == '%':
			i++
			token := "%"
			if i < len(arg) {
				token = arg[i-1 : i+1]
			}
			value, ok := l.token(token)
			if !ok {
				return "", i18n.Tf("ssc cannot know what %s stands for", token)
			}
			out.WriteString(value)
		default:
			out.WriteByte(arg[i])
		}
	}
	return out.String(), ""
}

func (l *loader) token(token string) (string, bool) {
	switch token {
	case "%%":
		return "%", true
	case "%d":
		return l.home, true
	case "%l", "%L":
		name, err := os.Hostname()
		if token == "%L" {
			name, _, _ = strings.Cut(name, ".")
		}
		return name, err == nil
	case "%u", "%i":
		u, err := user.Current()
		if err != nil || runtime.GOOS == "windows" { // ssh has its own names there
			return "", false
		}
		if token == "%i" {
			return u.Uid, true
		}
		return u.Username, true
	}
	return "", false
}
