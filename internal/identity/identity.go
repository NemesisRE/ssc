// Package identity finds the keys that ssh offers to a host, in the order in which it
// offers them. It reads only what a key file tells without its passphrase, and never
// asks for one.
package identity

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/NemesisRE/ssc/internal/hostkeys"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

const agentTimeout = 3 * time.Second

// ServerLimit is how many keys most servers accept before they hang up. It is the
// default of MaxAuthTries in sshd.
const ServerLimit = 6

// State tells what ssh can do with a key.
type State int

// The states of a key.
const (
	Ready      State = iota // in the agent, or a file without a passphrase
	Locked                  // a file that needs its passphrase
	Missing                 // the config names a file that does not exist
	PublicOnly              // only the public key is there, and the agent does not have it
	TooOpen                 // others may read the file, so ssh does not use it
	Unreadable              // not a private key, or no access
	Expired                 // a certificate that is not valid now
)

// Usable reports whether ssh can log in with the key.
func (s State) Usable() bool { return s == Ready || s == Locked }

// Key is one key that ssh offers, or would offer if something was not wrong with it.
type Key struct {
	File        string // empty if only the agent has the key
	Comment     string // from the agent
	Type        string // as in ssh-keygen: ED25519, RSA-CERT
	Fingerprint string
	InAgent     bool
	Hardware    bool // on a security key, which wants to be touched
	Until       time.Time
	State       State

	public ssh.PublicKey
	first  bool // from CertificateFile
}

// Agent tells how it stands with the agent.
type Agent int

// The states of the agent.
const (
	NoAgent     Agent = iota // none is running, or none is set
	AgentOff                 // IdentityAgent none
	AgentSilent              // it is set but does not answer
	AgentOn
)

// Keys are the keys for one host.
type Keys struct {
	Offered []Key // in the order of ssh
	Useless []Key // named in the config, but ssh cannot use them
	Agent   Agent
	Held    int  // keys in the agent
	Only    bool // IdentitiesOnly: other keys of the agent are not offered
	Off     bool // PubkeyAuthentication no
	AddKeys bool // AddKeysToAgent: the agent keeps a key after its first use
}

// For finds the keys with the options that `ssh -G` printed for the host.
func For(ctx context.Context, o sshconfig.Options) (Keys, error) {
	home, err := sshconfig.HomeDir()
	if err != nil {
		return Keys{}, err
	}
	k := Keys{Only: o.First("identitiesonly") == "yes", Off: slices.Contains([]string{"no", "false"}, o.First("pubkeyauthentication"))}
	add := o.First("addkeystoagent")
	k.AddKeys = add != "" && add != "no" && add != "false"
	held := k.askAgent(ctx, o, home)
	k.Held = len(held)
	k.sort(files(o, home), held)
	return k, nil
}

func (k *Keys) askAgent(ctx context.Context, o sshconfig.Options, home string) []Key {
	ctx, cancel := context.WithTimeout(ctx, agentTimeout)
	defer cancel()
	conn, err := DialAgent(ctx, o, home)
	switch {
	case errors.Is(err, errOff):
		k.Agent = AgentOff
		return nil
	case errors.Is(err, errNone):
		return nil
	case err != nil:
		k.Agent = AgentSilent
		if errors.Is(err, os.ErrNotExist) {
			k.Agent = NoAgent
		}
		return nil
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(agentTimeout))
	list, err := agent.NewClient(conn).List()
	if err != nil {
		k.Agent = AgentSilent
		return nil
	}
	k.Agent = AgentOn
	var out []Key
	for _, a := range list {
		public, err := ssh.ParsePublicKey(a.Blob)
		if err != nil {
			continue
		}
		key := newKey(public)
		key.Comment, key.InAgent = a.Comment, true
		out = append(out, key)
	}
	return out
}

// sort brings the keys into the order of ssh: what CertificateFile names, then what the
// agent has of the config, then the others of the agent, then the files that are not in
// the agent.
func (k *Keys) sort(files, held []Key) {
	var certs, inAgent, onlyFiles []Key
	place := func(key Key) int {
		return slices.IndexFunc(held, func(h Key) bool { return same(h.public, key.public) })
	}
	taken := map[string]bool{}
	for _, f := range files {
		if f.public == nil {
			k.Useless = append(k.Useless, f)
			continue
		}
		id := string(f.public.Marshal())
		if taken[id] {
			continue
		}
		taken[id] = true
		if at := place(f); at >= 0 {
			f.InAgent, f.Comment = true, held[at].Comment
			if f.State != Expired {
				f.State = Ready
			}
		}
		switch {
		case !f.State.Usable():
			k.Useless = append(k.Useless, f)
		case f.first:
			certs = append(certs, f)
		case f.InAgent:
			inAgent = append(inAgent, f)
		default:
			onlyFiles = append(onlyFiles, f)
		}
	}
	slices.SortStableFunc(inAgent, func(a, b Key) int { return place(a) - place(b) })
	if !k.Only {
		for _, h := range held {
			if !taken[string(h.public.Marshal())] {
				inAgent = append(inAgent, h)
			}
		}
	}
	for _, key := range slices.Concat(certs, inAgent, onlyFiles) {
		if key.State.Usable() {
			k.Offered = append(k.Offered, key)
		} else { // a certificate in the agent that is not valid now
			k.Useless = append(k.Useless, key)
		}
	}
}

func same(a, b ssh.PublicKey) bool { return bytes.Equal(a.Marshal(), b.Marshal()) }

func newKey(public ssh.PublicKey) Key {
	k := Key{public: public, Type: kind(public), Fingerprint: ssh.FingerprintSHA256(public), Hardware: strings.HasPrefix(public.Type(), "sk-")}
	if c, ok := public.(*ssh.Certificate); ok {
		k.Fingerprint = ssh.FingerprintSHA256(c.Key) // as ssh-keygen shows it
		if c.ValidBefore != ssh.CertTimeInfinity && c.ValidBefore < 1<<40 {
			k.Until = time.Unix(int64(c.ValidBefore), 0)
		}
		now := uint64(time.Now().Unix()) //nolint:gosec // after 1970
		if now >= c.ValidBefore || now < c.ValidAfter {
			k.State = Expired
		}
	}
	return k
}

// kind names a key like ssh-keygen does.
func kind(key ssh.PublicKey) string {
	name := hostkeys.Kind(key)
	if _, ok := key.(*ssh.Certificate); ok {
		name += "-CERT"
	}
	return name
}

// files reads the keys and certificates that the config names. Of the names that ssh
// tries without being told, only those that exist count.
func files(o sshconfig.Options, home string) []Key {
	var out []Key
	for _, name := range o["certificatefile"] {
		if name != "none" {
			c := readCertificate(Path(o, home, name))
			c.first = true
			out = append(out, c)
		}
	}
	names := o["identityfile"]
	for _, name := range names {
		if name == "none" {
			continue
		}
		file := Path(o, home, name)
		key := read(file)
		if key.State == Missing && slices.Contains(defaults, filepath.Base(file)) && len(names) > 1 {
			continue
		}
		out = append(out, key)
		cert := file + "-cert.pub"
		if _, err := os.Stat(cert); err == nil && key.State != Missing && len(o["certificatefile"]) == 0 {
			c := readCertificate(cert)
			if c.State == Ready {
				c.State = key.State
			}
			out = append(out, c)
		}
	}
	return out
}

var defaults = []string{"id_rsa", "id_ecdsa", "id_ecdsa_sk", "id_ed25519", "id_ed25519_sk", "id_xmss", "id_dsa"}

func readCertificate(file string) Key {
	k := Key{File: file, State: Unreadable}
	data, err := os.ReadFile(file) //nolint:gosec // the user's own config names it
	if errors.Is(err, os.ErrNotExist) {
		k.State = Missing
	}
	if err != nil {
		return k
	}
	public, _, _, _, err := ssh.ParseAuthorizedKey(data)
	if err != nil {
		return k
	}
	k = newKey(public)
	k.File = file
	return k
}

func read(file string) Key {
	k := Key{File: file, State: Missing}
	info, err := os.Stat(file)
	var data []byte
	if err == nil {
		data, err = os.ReadFile(file) //nolint:gosec // the user's own config names it
	}
	var public ssh.PublicKey
	switch {
	case err == nil:
		public, k.State = parse(data)
		if public != nil && k.State != PublicOnly && tooOpen(info) {
			k.State = TooOpen
		}
	case !errors.Is(err, os.ErrNotExist):
		k.State = Unreadable
	}
	if public == nil {
		text, err := os.ReadFile(strings.TrimSuffix(file, ".pub") + ".pub")
		if err != nil {
			return k
		}
		if public, _, _, _, err = ssh.ParseAuthorizedKey(text); err != nil {
			return k
		}
		if k.State == Missing {
			k.State = PublicOnly
		}
	}
	state := k.State
	k = newKey(public)
	k.File, k.State = file, state
	return k
}

// parse reads what a key file tells without a passphrase.
func parse(data []byte) (ssh.PublicKey, State) {
	key, err := ssh.ParsePrivateKey(data)
	if err == nil {
		return key.PublicKey(), Ready
	}
	if locked, ok := errors.AsType[*ssh.PassphraseMissingError](err); ok {
		return locked.PublicKey, Locked // the old format does not tell the public key
	}
	if public, _, _, _, err := ssh.ParseAuthorizedKey(data); err == nil {
		return public, PublicOnly
	}
	return nil, Unreadable
}

// Path expands what ssh allows in the names of keys and known_hosts files.
func Path(o sshconfig.Options, home, s string) string {
	s = strings.Trim(s, `"`)
	if rest, ok := strings.CutPrefix(s, "~"); ok && (rest == "" || rest[0] == '/' || rest[0] == '\\') {
		s = home + rest
	}
	if strings.Contains(s, "${") {
		s = os.ExpandEnv(s)
	}
	if !strings.Contains(s, "%") {
		return filepath.FromSlash(s)
	}
	me, uid := "", ""
	if u, err := user.Current(); err == nil {
		me, uid = u.Username[strings.LastIndexByte(u.Username, '\\')+1:], u.Uid
	}
	long, _ := os.Hostname()
	short, _, _ := strings.Cut(long, ".")
	host := o.First("hostname")
	alias := o.First("hostkeyalias")
	if alias == "" {
		alias = host
	}
	return filepath.FromSlash(strings.NewReplacer("%%", "%", "%d", home, "%h", host, "%k", alias, "%n", o.First("host"),
		"%r", o.First("user"), "%p", o.First("port"), "%u", me, "%i", uid, "%l", long, "%L", short).Replace(s))
}

var (
	errOff  = i18n.Error("the config turns the agent off")
	errNone = i18n.Error("no agent is set")
)

// DialAgent connects to the agent that ssh uses for the host.
func DialAgent(ctx context.Context, o sshconfig.Options, home string) (net.Conn, error) {
	socket := o.First("identityagent")
	switch {
	case socket == "none":
		return nil, errOff
	case socket == "" || socket == "SSH_AUTH_SOCK":
		socket = agentSocket()
	case strings.HasPrefix(socket, "$") && !strings.Contains(socket, "/"):
		socket = os.Getenv(strings.Trim(socket, "${}"))
	default:
		socket = Path(o, home, socket)
	}
	if socket == "" {
		return nil, errNone
	}
	return dial(ctx, socket)
}
