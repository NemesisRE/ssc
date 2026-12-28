package hold

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/NemesisRE/ssc/internal/hostkeys"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

const (
	connectTimeout = 20 * time.Second
	attempts       = 3 // for a passphrase, a password or a code
)

// Asker asks the user. An empty answer cancels.
type Asker func(question string, visible bool) (string, error)

var errCanceled = errors.New("canceled")

// Supported reports whether ssc can log in to a jump host itself.
func Supported(s sshconfig.Settings) bool {
	return s.Err == nil && len(sshconfig.JumpHosts(s.ProxyJump)) == 0 &&
		(s.ProxyCommand == "" || s.ProxyCommand == "none")
}

// Login logs in with the options that `ssh -G` printed for the jump host.
func Login(ctx context.Context, dest string, o sshconfig.Options, ask Asker) (*ssh.Client, error) {
	home, err := sshconfig.HomeDir()
	if err != nil {
		return nil, err
	}
	l := &login{options: o, home: home, ask: ask}
	host := o.First("hostname")
	address := net.JoinHostPort(host, o.First("port"))
	check, algorithms, known, err := l.hostKeys(dest)
	if err != nil {
		return nil, err
	}
	conn, err := (&net.Dialer{Timeout: connectTimeout}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	defer l.close()
	sshConn, channels, requests, err := ssh.NewClientConn(conn, known, &ssh.ClientConfig{
		User:              o.First("user"),
		HostKeyCallback:   check,
		HostKeyAlgorithms: algorithms,
		BannerCallback:    func(text string) error { fmt.Println(cleanLines(text)); return nil },
		Auth: []ssh.AuthMethod{
			ssh.PublicKeysCallback(l.signers),
			ssh.RetryableAuthMethod(ssh.KeyboardInteractive(l.questions), attempts),
			ssh.RetryableAuthMethod(ssh.PasswordCallback(func() (string, error) {
				return l.answer(i18n.Tf("Password for %s: ", o.First("user")+"@"+host), false)
			}), attempts),
		},
	})
	if err != nil {
		_ = conn.Close()
		if l.canceled {
			return nil, errors.New(i18n.T("The login was canceled."))
		}
		return nil, errors.Join(append([]error{err}, l.skipped...)...)
	}
	return ssh.NewClient(sshConn, channels, requests), nil
}

type login struct {
	options  sshconfig.Options
	home     string
	ask      Asker
	agent    net.Conn
	skipped  []error // keys that could not be used
	canceled bool
}

func (l *login) close() {
	if l.agent != nil {
		_ = l.agent.Close()
	}
}

func (l *login) answer(question string, visible bool) (string, error) {
	text, err := l.ask(question, visible)
	if err == nil && text == "" {
		err = errCanceled
	}
	if err != nil {
		l.canceled = true
	}
	return text, err
}

func (l *login) questions(name, instruction string, questions []string, echos []bool) ([]string, error) {
	for _, text := range []string{name, instruction} {
		if text = cleanLines(text); text != "" {
			fmt.Println(text)
		}
	}
	answers := make([]string, len(questions))
	for i, q := range questions {
		var err error
		if answers[i], err = l.answer(cleanLines(q), echos[i]); err != nil {
			return nil, err
		}
	}
	return answers, nil
}

// cleanLines drops control characters from what the server sends.
func cleanLines(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\r\n"), "\n")
	for i := range lines {
		lines[i] = sshconfig.Clean(strings.TrimSuffix(lines[i], "\r"))
	}
	return strings.Join(lines, "\n")
}

// path expands what ssh allows in the names of keys and known_hosts files.
func (l *login) path(s string) string {
	s = strings.Trim(s, `"`)
	if rest, ok := strings.CutPrefix(s, "~"); ok && (rest == "" || rest[0] == '/' || rest[0] == '\\') {
		s = l.home + rest
	}
	return filepath.FromSlash(strings.NewReplacer("%%", "%", "%d", l.home,
		"%h", l.options.First("hostname"), "%r", l.options.First("user"), "%p", l.options.First("port")).Replace(s))
}

// hostKeys returns the check of the host key, and the kinds of keys that are
// known, so that the server shows one of them. address is the name of the server
// for the check.
func (l *login) hostKeys(dest string) (check ssh.HostKeyCallback, algorithms []string, address string, err error) {
	o := l.options
	place, err := hostkeys.PlaceOf(sshconfig.Settings{HostName: o.First("hostname"), Port: o.First("port"), User: o.First("user"), Known: o.Known()})
	if err != nil {
		return nil, nil, "", err
	}
	var files []string
	for _, file := range slices.Concat(place.User, place.Global) {
		if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() {
			files = append(files, file)
		}
	}
	known, err := knownhosts.New(files...)
	if err != nil {
		return nil, nil, "", err
	}
	var keyError *knownhosts.KeyError
	for _, name := range []string{place.Name, place.Fallback} {
		if name == "" {
			continue
		}
		at := name
		if _, _, err := net.SplitHostPort(name); err != nil {
			at = net.JoinHostPort(name, "22")
		}
		if err := known(at, &net.TCPAddr{}, noKey{}); !errors.As(err, &keyError) {
			return nil, nil, "", errors.Join(errors.New(i18n.T("The known host keys cannot be read.")), err)
		}
		if address == "" || len(keyError.Want) > 0 {
			address = at
		}
		if len(keyError.Want) > 0 {
			break
		}
	}
	for _, k := range keyError.Want {
		if k.Key.Type() == ssh.KeyAlgoRSA {
			algorithms = append(algorithms, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256)
		} else {
			algorithms = append(algorithms, k.Key.Type())
		}
	}
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		err := known(hostname, remote, key)
		var keyError *knownhosts.KeyError
		switch {
		case !errors.As(err, &keyError):
			return err
		case len(keyError.Want) > 0:
			return errors.New(i18n.Tf("The host key of %s has changed. Somebody may be listening. Nothing was sent.", dest) + " " +
				i18n.T("H in ssc compares the keys."))
		}
		return l.askKey(dest, place, key)
	}, algorithms, address, nil
}

// askKey asks as ssh does whether to trust an unknown key.
func (l *login) askKey(dest string, place hostkeys.Place, key ssh.PublicKey) error {
	if strict := l.options.First("stricthostkeychecking"); strict == "yes" || strict == "true" {
		return errors.New(i18n.Tf("The host key of %s is not known, and StrictHostKeyChecking forbids to ask.", dest))
	}
	fmt.Println(i18n.Tf("The host key of %s is not known yet:", dest))
	fmt.Println("  " + hostkeys.Kind(key) + "  " + hostkeys.Fingerprint(key))
	fmt.Println(i18n.T("Compare it with what the administrator of the server tells you."))
	yes := i18n.T("yes")
	for range attempts {
		text, err := l.answer(i18n.Tf("Do you trust this key? Type %q to save it, Enter cancels: ", yes), true)
		if err != nil {
			return err
		}
		if text = strings.TrimSpace(text); strings.EqualFold(text, yes) || strings.EqualFold(text, "yes") {
			if err := place.Add(key); err != nil {
				fmt.Println(i18n.Tf("The key was not saved: %v", err))
			}
			return nil
		}
	}
	l.canceled = true
	return errCanceled
}

// noKey is a host key that no file lists.
type noKey struct{}

func (noKey) Type() string                        { return "none" }
func (noKey) Marshal() []byte                     { return []byte("none") }
func (noKey) Verify([]byte, *ssh.Signature) error { return errors.New("not a key") }

// signers returns the keys in the order in which ssh tries them: the ones of the
// config, preferably from the agent, then the others of the agent.
func (l *login) signers() ([]ssh.Signer, error) {
	held := l.agentSigners()
	var out []ssh.Signer
	seen := func(key ssh.PublicKey) bool {
		return slices.ContainsFunc(out, func(s ssh.Signer) bool { return same(s.PublicKey(), key) })
	}
	for _, file := range l.options["identityfile"] {
		file = l.path(file)
		public, signer, err := readKey(file, l.answer)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				l.skipped = append(l.skipped, fmt.Errorf("%s: %w", file, err))
			}
			if public == nil {
				continue
			}
		}
		if i := slices.IndexFunc(held, func(s ssh.Signer) bool { return same(s.PublicKey(), public) }); i >= 0 {
			signer = held[i]
		}
		if signer != nil && !seen(public) {
			out = append(out, signer)
		}
	}
	if l.options.First("identitiesonly") != "yes" {
		for _, s := range held {
			if !seen(s.PublicKey()) {
				out = append(out, s)
			}
		}
	}
	return out, nil
}

func same(a, b ssh.PublicKey) bool { return bytes.Equal(a.Marshal(), b.Marshal()) }

func (l *login) agentSigners() []ssh.Signer {
	socket := l.options.First("identityagent")
	switch {
	case socket == "none":
		return nil
	case socket == "" || socket == "SSH_AUTH_SOCK":
		socket = agentSocket()
	case strings.HasPrefix(socket, "$"):
		socket = os.Getenv(strings.Trim(socket, "${}"))
	default:
		socket = l.path(socket)
	}
	if socket == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	conn, err := dial(ctx, socket)
	if err != nil {
		return nil // no agent is running
	}
	l.agent = conn
	signers, err := agent.NewClient(conn).Signers()
	if err != nil {
		return nil
	}
	return signers
}

// readKey reads a private key. Without one, its public key still tells which key
// of the agent is meant.
func readKey(file string, ask Asker) (ssh.PublicKey, ssh.Signer, error) {
	data, err := os.ReadFile(file) //nolint:gosec // the user's own config names it
	if err == nil {
		signer, parseErr := ssh.ParsePrivateKey(data)
		if parseErr == nil {
			return signer.PublicKey(), signer, nil
		}
		err = parseErr
		var locked *ssh.PassphraseMissingError
		if errors.As(parseErr, &locked) && locked.PublicKey != nil {
			return locked.PublicKey, &lockedKey{file: file, data: data, public: locked.PublicKey, ask: ask}, nil
		}
	}
	text, publicErr := os.ReadFile(strings.TrimSuffix(file, ".pub") + ".pub")
	if publicErr != nil {
		return nil, nil, err
	}
	public, _, _, _, publicErr := ssh.ParseAuthorizedKey(text)
	if publicErr != nil {
		return nil, nil, err
	}
	return public, nil, err
}

// lockedKey asks for the passphrase only when the server accepts the key.
type lockedKey struct {
	file   string
	data   []byte
	public ssh.PublicKey
	ask    Asker
	open   ssh.Signer
}

func (k *lockedKey) PublicKey() ssh.PublicKey { return k.public }

func (k *lockedKey) Sign(r io.Reader, data []byte) (*ssh.Signature, error) {
	return k.SignWithAlgorithm(r, data, "")
}

func (k *lockedKey) SignWithAlgorithm(_ io.Reader, data []byte, algorithm string) (*ssh.Signature, error) {
	for try := 1; k.open == nil; try++ {
		passphrase, err := k.ask(i18n.Tf("Passphrase for %s: ", k.file), false)
		if err != nil {
			return nil, err
		}
		if k.open, err = ssh.ParsePrivateKeyWithPassphrase(k.data, []byte(passphrase)); err != nil && try == attempts {
			return nil, err
		}
	}
	if s, ok := k.open.(ssh.AlgorithmSigner); ok {
		return s.SignWithAlgorithm(rand.Reader, data, algorithm)
	}
	return k.open.Sign(rand.Reader, data)
}
