package diagnose

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/detach"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// loginTimeout is long enough for servers that look up the name of the client.
const loginTimeout = 25 * time.Second

// Login tries once to log in, with the real ssh and what works without a question. It
// opens no session, so nothing runs on the host.
func (r *Run) Login(ctx context.Context) {
	r.Offer = Nothing
	log, err := r.attempt(ctx)
	if err != nil {
		r.set(r.loginIdx, Unclear, line(err.Error()), "")
		return
	}
	state, text, advice := judgeLogin(log, r.Settings.User)
	r.set(r.loginIdx, state, text, advice)
}

// attempt returns what ssh writes about the login. Its own messages go to a file,
// because the ssh for a jump host writes the same ones to the error output.
func (r *Run) attempt(ctx context.Context) (string, error) {
	dir, err := os.MkdirTemp("", "ssc-login-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	file := filepath.Join(dir, "log")
	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()
	options := append([]string{
		"-v", "-E", file, "-N", "-T",
		"-o", "LogLevel=DEBUG1",
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=yes", // never save a key here
		"-o", "UpdateHostKeys=no",
		"-o", "ControlMaster=no",
		"-o", "ControlPath=none", // a shared connection would prove nothing
		"-o", "PermitLocalCommand=no",
		"-o", "ClearAllForwardings=yes",
	}, r.Via...)
	ssh := r.Checker.SSH
	cmd := exec.CommandContext(ctx, ssh.Program(), ssh.Args(r.Host, options...)...) //nolint:gosec // no shell, the host follows "--"
	detach.FromTerminal(cmd)
	cmd.WaitDelay = time.Second
	var other strings.Builder
	cmd.Stderr = &other
	if err := cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	for ended := false; ; {
		data, _ := os.ReadFile(file) //nolint:gosec // our own file
		log := string(data)
		if authenticated.MatchString(log) || ended {
			cancel()
			<-done
			if !strings.Contains(log, "\n") { // ssh did not get far enough to use the file
				log = other.String()
			}
			return log, nil
		}
		select {
		case <-done:
			ended = true
		case <-time.After(100 * time.Millisecond):
		}
	}
}

var (
	authenticated = regexp.MustCompile(`(?m)^(?:debug1: )?Authenticated to .* using "([^"]+)"\.?\r?$`)
	partial       = regexp.MustCompile(`(?m)^(?:debug1: )?Authenticated using "[^"]+" with partial success`)
	offered       = regexp.MustCompile(`(?m)^debug1: Offering public key: (.+?)\r?$`)
	accepted      = regexp.MustCompile(`(?m)^debug1: Server accepts key: (.+?)\r?$`)
	denied        = regexp.MustCompile(`(?m)Permission denied \(([^)]*)\)`)
	tooOpen       = regexp.MustCompile(`(?m)^Permissions \d+ for ['"](.+)['"] are too open`)
)

// keyName leaves out the fingerprint and what follows it.
func keyName(text string) string {
	text, _, _ = strings.Cut(text, " SHA256:")
	return sshconfig.Clean(text)
}

func judgeLogin(log, user string) (state State, text, advice string) {
	var tried []string
	for _, m := range offered.FindAllStringSubmatch(log, -1) {
		tried = append(tried, keyName(m[1]))
	}
	taken := ""
	if all := accepted.FindAllStringSubmatch(log, -1); len(all) > 0 {
		taken = keyName(all[len(all)-1][1])
	}
	open := ""
	if m := tooOpen.FindStringSubmatch(log); m != nil {
		open = i18n.Tf("ssh ignores the key %s, because others can read it. chmod 600 helps.", sshconfig.Clean(m[1]))
	}
	keys := i18n.T("ssh had no key to offer. Is the right one in the agent (ssh-add -l) or set as IdentityFile?")
	if len(tried) > 0 {
		keys = i18n.Tf("Offered: %s.", strings.Join(tried, ", "))
	}
	if open != "" {
		keys = open + " " + keys
	}
	if m := authenticated.FindStringSubmatch(log); m != nil {
		text = i18n.T("works")
		if taken != "" && m[1] == "publickey" {
			text = i18n.Tf("works with the key %s", taken)
		}
		return Good, text, i18n.T("If a session still ends at once, look at the account on the server, such as its shell.")
	}
	last := ""
	for l := range strings.Lines(log) {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "debug") && !strings.HasPrefix(l, "OpenSSH_") &&
			!strings.HasPrefix(l, "Transferred: ") && !strings.HasPrefix(l, "Bytes per second: ") {
			last = l
		}
	}
	refusal := denied.FindStringSubmatch(log)
	switch {
	case strings.Contains(log, "Too many authentication failures"):
		return Bad, i18n.T("too many keys"), i18n.T("The server stopped before the right key came. Set IdentityFile and IdentitiesOnly for this host.") + " " + keys
	case strings.Contains(log, "Host key verification failed"):
		return Bad, i18n.T("ssh does not trust the host key"), i18n.T("H compares the keys.")
	case strings.Contains(log, "Unable to negotiate"):
		return Bad, i18n.T("no common encryption"), sshconfig.Clean(last) + " " + i18n.T("The server only knows methods that ssh does not use anymore. An update of the server is the best way out.")
	case refusal != nil && partial.MatchString(log):
		return Good, i18n.T("the key is right, the server then asks for more"), i18n.T("It wants a password or a one-time code as well. This check does not ask for one, a normal connection does.")
	case refusal != nil && taken != "":
		return Notice, i18n.Tf("the server accepts the key %s, but ssh cannot use it without a question", taken), i18n.T("It has a passphrase and is not in the agent. A normal connection asks for it, ssh-add loads it for all.")
	case refusal != nil && (strings.Contains(refusal[1], "password") || strings.Contains(refusal[1], "keyboard-interactive")):
		return Notice, i18n.T("no key is accepted, but the server also asks questions"), i18n.T("It may let you in with a password or a one-time code. This check does not ask for one, a normal connection does.") + " " + keys
	case refusal != nil:
		return Bad, i18n.Tf("the server refuses the user %s", user), keys + " " + i18n.T("The server gives the same answer for a wrong user name, a key that it does not know and a locked account.")
	case last != "":
		return Bad, sshconfig.Clean(last), ""
	}
	return Bad, i18n.T("no answer"), ""
}
