// Package sshconfig reads OpenSSH client configuration files.
//
// It only finds out which hosts and patterns exist and where they are written.
// Effective values always come from `ssh -G` (see Resolve), so ssc never has to
// reimplement OpenSSH's own precedence rules.
package sshconfig

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/NemesisRE/ssc/internal/xdg"
)

// maxIncludeDepth is OpenSSH's own limit for nested Include directives.
const maxIncludeDepth = 16

// Option is one directive inside a block.
type Option struct {
	Key   string
	Value string
	Line  int
}

// Block is a Host or Match section.
type Block struct {
	Match    bool
	Patterns []string // Host patterns, or the arguments of Match
	Options  []Option
	File     string
	Line     int
}

// Title is the block's header as a person would write it.
func (b Block) Title() string {
	keyword := "Host "
	if b.Match {
		keyword = "Match "
	}
	return keyword + strings.Join(b.Patterns, " ")
}

// Option returns the first value of a directive; OpenSSH also uses the first one.
func (b Block) Option(key string) (string, bool) {
	for _, o := range b.Options {
		if strings.EqualFold(o.Key, key) {
			return o.Value, true
		}
	}
	return "", false
}

// Config is everything found in one configuration file and its includes.
type Config struct {
	Path     string
	Files    []string
	Blocks   []Block
	Problems []Problem
	Digest   string // changes with the content of any of the files

	includes  []string // absolute patterns of the Includes that always apply
	finalPass bool     // "Match final all" makes ssh read the config twice for every host
}

// HomeDir returns the home directory that ssh uses. ssh asks the user database
// and ignores $HOME, so ssc does the same and only falls back to $HOME.
func HomeDir() (string, error) {
	if u, err := user.Current(); err == nil && u.HomeDir != "" {
		return u.HomeDir, nil
	}
	return os.UserHomeDir()
}

// DefaultPath returns the user's main configuration file.
func DefaultPath() (string, error) {
	home, err := HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".ssh", "config"), nil
}

type loader struct {
	cfg  *Config
	home string
	read hash.Hash // of everything that was read
}

// Load reads path and all files it includes. A missing main file is an error
// that satisfies errors.Is(err, fs.ErrNotExist).
func Load(path string) (*Config, error) {
	home, err := HomeDir()
	if err != nil {
		return nil, err
	}
	l := &loader{cfg: &Config{Path: path}, home: home, read: sha256.New()}
	if err := l.file(path, 0, nil); err != nil {
		return nil, err
	}
	l.cfg.Digest = hex.EncodeToString(l.read.Sum(nil))
	l.cfg.Problems = append(l.cfg.Problems, checkBlocks(l.cfg.Blocks)...)
	l.cfg.Problems = append(l.cfg.Problems, checkFiles(l.cfg.Files)...)
	return l.cfg, nil
}

// file parses one file. outer is the block that contains the Include, if any.
func (l *loader) file(path string, depth int, outer *Block) error {
	data, err := xdg.ReadFile(path)
	_, _ = fmt.Fprintf(l.read, "%q %q %v\n", path, data, err)
	if err != nil {
		return err
	}
	l.cfg.Files = append(l.cfg.Files, path)

	// Options before the first Host line belong to the including block. If that
	// does not apply, nothing in this file does, whatever its own blocks say.
	current := -1
	always := outer == nil || appliesToAll(*outer)
	enclosing := outer
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if n == 1 {
			line = strings.TrimPrefix(line, "\ufeff")
		}
		key, args := SplitLine(line)
		switch strings.ToLower(key) {
		case "":
			continue
		case "host", "match":
			l.cfg.Blocks = append(l.cfg.Blocks, Block{
				Match:    strings.EqualFold(key, "match"),
				Patterns: args,
				File:     path,
				Line:     n,
			})
			current = len(l.cfg.Blocks) - 1
			b := l.cfg.Blocks[current]
			if always {
				enclosing = &b
			}
			if always && b.Match && len(args) == 2 && strings.EqualFold(args[0], "final") && strings.EqualFold(args[1], "all") {
				l.cfg.finalPass = true
			}
		case "include":
			if enclosing != nil && !appliesToAll(*enclosing) {
				l.cfg.Problems = append(l.cfg.Problems, Problem{
					Kind: IncludeInBlock, Severity: Warning, File: path, Line: n,
					Subject: strings.Join(args, " "), Detail: enclosing.Title(),
				})
			}
			if current >= 0 && appliesToAll(l.cfg.Blocks[current]) && len(l.cfg.Blocks[current].Options) > 0 && depth == 0 {
				l.cfg.Problems = append(l.cfg.Problems, Problem{
					Kind: IncludeLate, Severity: Warning, File: path, Line: n,
					Subject: strings.Join(args, " "), Detail: l.cfg.Blocks[current].Title(),
				})
			}
			l.include(path, n, args, depth, enclosing)
		default:
			if current >= 0 {
				b := &l.cfg.Blocks[current]
				b.Options = append(b.Options, Option{Key: key, Value: strings.Join(args, " "), Line: n})
			}
		}
	}
	return sc.Err()
}

func (l *loader) include(from string, line int, args []string, depth int, outer *Block) {
	for _, arg := range args {
		if depth+1 >= maxIncludeDepth {
			l.cfg.Problems = append(l.cfg.Problems, Problem{
				Kind: IncludeTooDeep, Severity: Error, File: from, Line: line, Subject: arg,
			})
			return
		}
		pattern := l.expand(arg)
		if outer == nil || appliesToAll(*outer) {
			l.cfg.includes = append(l.cfg.includes, pattern)
		}
		matches, err := filepath.Glob(pattern)
		if err != nil {
			continue
		}
		for _, m := range matches {
			if skipGlobMatch(pattern, m) {
				continue
			}
			if info, err := os.Stat(m); err != nil || info.IsDir() {
				continue
			}
			if err := l.file(m, depth+1, outer); err != nil {
				l.cfg.Problems = append(l.cfg.Problems, Problem{
					Kind: Unreadable, Severity: Error, File: from, Line: line, Subject: m, Detail: err.Error(),
				})
			}
		}
	}
}

// expand turns an Include argument into an absolute glob pattern. Relative
// paths are relative to ~/.ssh, no matter where the including file is.
func (l *loader) expand(arg string) string {
	switch {
	case arg == "~":
		return l.home
	case strings.HasPrefix(arg, "~/"), runtime.GOOS == "windows" && strings.HasPrefix(arg, `~\`):
		return filepath.Join(l.home, arg[2:])
	case filepath.IsAbs(arg):
		return filepath.Clean(arg)
	}
	return filepath.Join(l.home, ".ssh", arg)
}

// skipGlobMatch hides dot files that ssh's glob(3) would not return either.
func skipGlobMatch(pattern, match string) bool {
	return strings.HasPrefix(filepath.Base(match), ".") && !strings.HasPrefix(filepath.Base(pattern), ".")
}

// SplitLine splits a configuration line into its keyword and arguments, with
// OpenSSH's rules for quotes, escapes, comments and the optional "=".
func SplitLine(line string) (key string, args []string) {
	key, args, _ = splitLine(line)
	return key, args
}

// Comment returns the comment behind an option, with the space in front of it.
func Comment(line string) string {
	key, _, comment := splitLine(line)
	switch strings.ToLower(key) {
	case "proxycommand", "localcommand", "remotecommand", "knownhostscommand":
		return "" // for ssh, all of it is the command
	}
	return comment
}

func splitLine(line string) (key string, args []string, comment string) {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' {
		return "", nil, ""
	}
	end := strings.IndexAny(line, " \t=")
	if end < 0 {
		return line, nil, ""
	}
	key = line[:end]
	rest := strings.TrimLeft(line[end:], " \t")
	if strings.HasPrefix(rest, "=") {
		rest = strings.TrimLeft(rest[1:], " \t")
	}
	args, end = splitArgs(rest)
	return key, args, rest[len(strings.TrimRight(rest[:end], " \t")):]
}

// splitArgs also returns where the arguments end and a comment begins.
func splitArgs(s string) (args []string, end int) {
	var (
		word  strings.Builder
		open  bool // a word has started, possibly an empty quoted one
		quote byte
	)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && isEscapable(s[i+1], quote):
			i++
			word.WriteByte(s[i])
			open = true
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				word.WriteByte(c)
			}
		case c == '"' || c == '\'':
			quote, open = c, true
		case c == ' ' || c == '\t':
			if open {
				args = append(args, word.String())
				word.Reset()
				open = false
			}
		case c == '#' && !open:
			return args, i
		default:
			word.WriteByte(c)
			open = true
		}
	}
	if open {
		args = append(args, word.String())
	}
	return args, len(s)
}

func isEscapable(c, quote byte) bool {
	return c == '"' || c == '\'' || c == '\\' || (quote == 0 && c == ' ')
}

// appliesToAll reports whether a block applies to every host.
func appliesToAll(b Block) bool {
	if b.Match {
		return len(b.Patterns) == 1 && strings.EqualFold(b.Patterns[0], "all")
	}
	return len(b.Patterns) == 1 && b.Patterns[0] == "*"
}

// IsLocalUser reports whether name is the user that ssh takes if the config has
// none.
func IsLocalUser(name string) bool {
	u, err := user.Current()
	if err != nil {
		return false
	}
	// Windows puts the domain or the computer in front.
	short := u.Username[strings.LastIndex(u.Username, `\`)+1:]
	return strings.EqualFold(name, u.Username) || strings.EqualFold(name, short)
}
