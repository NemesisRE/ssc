// Package hostkeys reads known_hosts files, asks servers for their host keys and
// compares both. It never decides to trust a key.
package hostkeys

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // the format of hashed names in known_hosts
	"encoding/base64"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// The markers that a line can start with.
const (
	Authority = "@cert-authority"
	Revoked   = "@revoked"
)

// Line is an entry of a known_hosts file.
type Line struct {
	File   string
	Number int    // counted from 1
	Marker string // empty for the key of a host
	Names  string // as they are in the file
	Key    ssh.PublicKey

	text string
}

// Hashed reports whether the file hides the name.
func (l Line) Hashed() bool { return strings.HasPrefix(l.Names, "|1|") }

// Pattern reports whether the line is meant for more than single names.
func (l Line) Pattern() bool { return !l.Hashed() && strings.ContainsAny(l.Names, "*?!") }

// Fingerprint is what ssh shows for a key.
func Fingerprint(key ssh.PublicKey) string { return ssh.FingerprintSHA256(key) }

// Kind is the short name of the type of a key, such as ED25519.
func Kind(key ssh.PublicKey) string {
	name := key.Type()
	if c, ok := key.(*ssh.Certificate); ok {
		name = c.Key.Type()
	}
	switch name {
	case ssh.KeyAlgoED25519:
		return "ED25519"
	case ssh.KeyAlgoRSA:
		return "RSA"
	case ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521:
		return "ECDSA"
	case ssh.KeyAlgoSKED25519:
		return "ED25519-SK"
	case ssh.KeyAlgoSKECDSA256:
		return "ECDSA-SK"
	}
	return strings.TrimSuffix(strings.TrimPrefix(name, "ssh-"), "@openssh.com")
}

// Read returns the usable lines of a file. ssh skips the others as well.
func Read(file string) ([]Line, error) {
	data, err := os.ReadFile(file) //nolint:gosec // the user's own config names it
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return parse(file, data), nil
}

func parse(file string, data []byte) []Line {
	var out []Line
	number := 0
	for text := range strings.Lines(string(data)) {
		number++
		text = strings.TrimRight(text, "\r\n")
		fields := strings.Fields(text)
		l := Line{File: file, Number: number, text: text}
		if len(fields) > 0 && strings.HasPrefix(fields[0], "@") {
			l.Marker, fields = fields[0], fields[1:]
		}
		if len(fields) < 3 || strings.HasPrefix(fields[0], "#") || l.Marker != "" && l.Marker != Authority && l.Marker != Revoked {
			continue
		}
		blob, err := base64.StdEncoding.DecodeString(fields[2])
		if err != nil {
			continue
		}
		if l.Key, err = ssh.ParsePublicKey(blob); err != nil || l.Key.Type() != fields[1] {
			continue
		}
		l.Names = fields[0]
		out = append(out, l)
	}
	return out
}

// Matches reports whether the line is for a name as ssh writes it, see Place.
func (l Line) Matches(name string) bool {
	name = strings.ToLower(name)
	if l.Hashed() {
		parts := strings.Split(l.Names, "|") // "", "1", salt, hash
		if len(parts) != 4 {
			return false
		}
		salt, err := base64.StdEncoding.DecodeString(parts[2])
		if err != nil {
			return false
		}
		want, err := base64.StdEncoding.DecodeString(parts[3])
		if err != nil {
			return false
		}
		mac := hmac.New(sha1.New, salt)
		mac.Write([]byte(name))
		return hmac.Equal(mac.Sum(nil), want)
	}
	found := false
	for pattern := range strings.SplitSeq(strings.ToLower(l.Names), ",") {
		rest, not := strings.CutPrefix(pattern, "!")
		if glob(rest, name) {
			if not {
				return false
			}
			found = true
		}
	}
	return found
}

// glob knows only * and ?, because an address can have square brackets.
func glob(pattern, name string) bool {
	for pattern != "" {
		switch pattern[0] {
		case '*':
			for i := range len(name) + 1 {
				if glob(pattern[1:], name[i:]) {
					return true
				}
			}
			return false
		case '?':
			if name == "" {
				return false
			}
		default:
			if name == "" || name[0] != pattern[0] {
				return false
			}
		}
		pattern, name = pattern[1:], name[1:]
	}
	return name == ""
}

// Place is where ssh looks for the key of a host.
type Place struct {
	Name     string   // under which ssh saves the key
	Fallback string   // under which it also looks, empty if there is none
	User     []string // files that ssh writes to, the first one is for new keys
	Global   []string // files of the system
	Hash     bool     // names are hidden in new lines
}

// ErrCommand means that a program knows the host keys.
var ErrCommand = errors.New("the host keys come from a KnownHostsCommand")

// PlaceOf returns the place for the settings of a host.
func PlaceOf(s sshconfig.Settings) (Place, error) {
	k := s.Known
	if s.Err != nil {
		return Place{}, s.Err
	}
	if k.Command != "" && k.Command != "none" {
		return Place{}, ErrCommand
	}
	home, err := sshconfig.HomeDir()
	if err != nil {
		return Place{}, err
	}
	p := Place{Name: strings.ToLower(s.HostName), Hash: k.Hash}
	switch {
	case k.Alias != "" && k.Alias != "none":
		p.Name = strings.ToLower(k.Alias)
	case s.Port != "" && s.Port != "22":
		p.Name, p.Fallback = "["+p.Name+"]:"+s.Port, p.Name
	}
	expand := func(name string) string {
		name = strings.Trim(name, `"`)
		if rest, ok := strings.CutPrefix(name, "~"); ok && (rest == "" || rest[0] == '/' || rest[0] == '\\') {
			name = home + rest
		}
		return filepath.FromSlash(strings.NewReplacer("%%", "%", "%d", home, "%h", s.HostName, "%r", s.User, "%p", s.Port).Replace(name))
	}
	p.User, p.Global = Files(k.User, expand), Files(k.Global, expand)
	return p, nil
}

var start = regexp.MustCompile(`^"?([~/\\%$]|[A-Za-z]:)`)

// Files splits a list of files. `ssh -G` prints names with a space without quotes,
// so the longest name that exists counts. If there is none, a name goes on until the
// next word that looks like the start of one.
func Files(list string, expand func(string) string) []string {
	var out []string
	if list == "none" {
		return nil
	}
	for words := strings.Fields(list); len(words) > 0; {
		used := 1
		for used < len(words) && !start.MatchString(words[used]) {
			used++
		}
		for n := len(words); n > 0; n-- {
			if info, err := os.Stat(expand(strings.Join(words[:n], " "))); err == nil && info.Mode().IsRegular() {
				used = n
				break
			}
		}
		out = append(out, expand(strings.Join(words[:used], " ")))
		words = words[used:]
	}
	return out
}

// Lines returns what the files say about the host. As ssh does, it looks for the
// name without the port if there is nothing else.
func (p Place) Lines(read func(string) ([]Line, error)) ([]Line, error) {
	var all []Line
	for _, file := range slices.Concat(p.User, p.Global) {
		lines, err := read(file)
		if err != nil {
			return nil, err
		}
		all = append(all, lines...)
	}
	of := func(name string) []Line {
		return slices.DeleteFunc(slices.Clone(all), func(l Line) bool { return !l.Matches(name) })
	}
	if out := of(p.Name); len(out) > 0 || p.Fallback == "" {
		return out, nil
	}
	return of(p.Fallback), nil
}

// Removable tells apart the lines of a host that ssc can take away. Certificate
// authorities, revoked keys and patterns stay, because they are not only for it,
// and so do the files of the system.
func (p Place) Removable(lines []Line) (own, others []Line) {
	for _, l := range lines {
		if l.Marker == "" && !l.Pattern() && slices.Contains(p.User, l.File) {
			own = append(own, l)
		} else {
			others = append(others, l)
		}
	}
	return own, others
}

// State is what the known lines say about the key of a server.
type State int

// Changed means that there is another key of the same type.
const (
	New State = iota
	Known
	Changed
	Bad // the key is revoked
)

// Judge compares the key of a server with the lines of the host.
func Judge(lines []Line, name string, key ssh.PublicKey) State {
	same := func(a, b ssh.PublicKey) bool { return bytes.Equal(a.Marshal(), b.Marshal()) }
	var signer ssh.PublicKey
	plain := key
	if c, ok := key.(*ssh.Certificate); ok {
		signer, plain = c.SignatureKey, c.Key
	}
	state := New
	for _, l := range lines {
		switch {
		case l.Marker == Revoked:
			if same(l.Key, plain) || signer != nil && same(l.Key, signer) {
				return Bad
			}
		case l.Marker == Authority:
			if signer != nil && same(l.Key, signer) && valid(key.(*ssh.Certificate), name) {
				state = Known
			}
		case same(l.Key, plain):
			state = Known
		case l.Key.Type() == plain.Type() && state == New:
			state = Changed
		}
	}
	return state
}

func valid(c *ssh.Certificate, name string) bool {
	host, _, err := net.SplitHostPort(name)
	if err != nil {
		host = name
	}
	return c.CertType == ssh.HostCert && new(ssh.CertChecker).CheckCert(host, c) == nil
}

// The order in which ssh prefers the types of keys.
var types = []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521, ssh.KeyAlgoRSA}

// algorithms puts the types first that are known, as ssh does. Otherwise a server
// with several keys could show one that nobody has seen yet.
func algorithms(lines []Line) []string {
	var out, rest []string
	forType := func(name string) []string {
		if name == ssh.KeyAlgoRSA {
			return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
		}
		return []string{name}
	}
	if slices.ContainsFunc(lines, func(l Line) bool { return l.Marker == Authority }) {
		out = append(out, ssh.CertAlgoED25519v01, ssh.CertAlgoECDSA256v01, ssh.CertAlgoECDSA384v01, ssh.CertAlgoECDSA521v01,
			ssh.CertAlgoRSASHA512v01, ssh.CertAlgoRSASHA256v01)
	}
	for _, name := range types {
		if slices.ContainsFunc(lines, func(l Line) bool { return l.Marker == "" && l.Key.Type() == name }) {
			out = append(out, forType(name)...)
		} else {
			rest = append(rest, forType(name)...)
		}
	}
	return append(append(out, rest...), ssh.KeyAlgoRSA) // very old servers only sign with SHA-1
}

var errSeen = errors.New("seen")

// Ask gets the key of a server and ends the connection before any login. The
// server has proven by then that it has the private key.
func Ask(ctx context.Context, conn net.Conn, lines []Line) (ssh.PublicKey, error) {
	defer func() { _ = conn.Close() }()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	var key ssh.PublicKey
	// Nothing secret goes over this connection, so old algorithms do no harm. They
	// only let ssc read the keys of old devices.
	all, old := ssh.SupportedAlgorithms(), ssh.InsecureAlgorithms()
	config := &ssh.ClientConfig{
		User:              "ssc",
		HostKeyAlgorithms: algorithms(lines),
		HostKeyCallback:   func(_ string, _ net.Addr, k ssh.PublicKey) error { key = k; return errSeen },
	}
	config.KeyExchanges = slices.Concat(all.KeyExchanges, old.KeyExchanges)
	config.Ciphers = slices.Concat(all.Ciphers, old.Ciphers)
	config.MACs = slices.Concat(all.MACs, old.MACs)
	_, _, _, err := ssh.NewClientConn(conn, "host:22", config)
	if key != nil {
		return key, nil
	}
	return nil, err
}

// NewLine returns the line that ssh would write for a key.
func (p Place) NewLine(key ssh.PublicKey) string {
	name := p.Name
	if p.Hash {
		name = knownhosts.HashHostname(name)
	}
	if c, ok := key.(*ssh.Certificate); ok {
		key = c.Key
	}
	return name + " " + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

// Target is the file for new keys.
func (p Place) Target() (string, error) {
	if len(p.User) == 0 {
		return "", errors.New(i18n.T("ssh is set to save no host keys here (UserKnownHostsFile)."))
	}
	if info, err := os.Stat(p.User[0]); err == nil && !info.Mode().IsRegular() { // such as /dev/null
		return "", errors.New(i18n.T("ssh is set to save no host keys here (UserKnownHostsFile)."))
	}
	return p.User[0], nil
}

// Add appends a key that the user trusts, in the way ssh does it.
func (p Place) Add(key ssh.PublicKey) error {
	file, err := p.Target()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	data, err := os.ReadFile(file) //nolint:gosec // the user's own config names it
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	line := p.NewLine(key) + "\n"
	if len(data) > 0 && data[len(data)-1] != '\n' {
		line = "\n" + line
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // as above
	if err != nil {
		return err
	}
	_, err = f.WriteString(line)
	return errors.Join(err, f.Close())
}

// Without returns the content of a file without some of its lines. ok is false if
// they are no longer where they were.
func Without(data []byte, remove []Line) (out []byte, ok bool) {
	gone := map[int]string{}
	for _, l := range remove {
		gone[l.Number] = l.text
	}
	number := 0
	for text := range bytes.Lines(data) {
		number++
		want, found := gone[number]
		switch {
		case !found:
			out = append(out, text...)
		case strings.TrimRight(string(text), "\r\n") != want:
			return nil, false
		default:
			delete(gone, number)
		}
	}
	return out, len(gone) == 0
}

// Timeout is how long a server has to show its key.
const Timeout = 10 * time.Second
