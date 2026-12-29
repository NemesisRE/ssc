package identity

import (
	"context"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/sshtest"
)

type file struct {
	signer ssh.Signer
	path   string
}

func newFile(t *testing.T, dir, name, passphrase string) file {
	t.Helper()
	signer, data := sshtest.Key(t, passphrase)
	path := filepath.Join(dir, name)
	write(t, path, data)
	return file{signer: signer, path: path}
}

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func certify(t *testing.T, f file, until time.Time) []byte {
	t.Helper()
	authority, _ := sshtest.Key(t, "")
	c := &ssh.Certificate{Key: f.signer.PublicKey(), CertType: ssh.UserCert, ValidPrincipals: []string{"me"}, ValidBefore: uint64(until.Unix())}
	if err := c.SignCert(strings.NewReader(strings.Repeat("random", 100)), authority); err != nil {
		t.Fatal(err)
	}
	return ssh.MarshalAuthorizedKey(c)
}

func names(keys []Key) []string {
	var out []string
	for _, k := range keys {
		name := filepath.Base(k.File)
		if k.File == "" {
			name = "agent:" + k.Comment
		}
		out = append(out, name)
	}
	return out
}

func states(keys []Key) map[string]State {
	out := map[string]State{}
	for _, k := range keys {
		out[filepath.Base(k.File)] = k.State
	}
	return out
}

// TestFiles covers what a key file can be, without an agent.
func TestFiles(t *testing.T) {
	dir := t.TempDir()
	plain, locked := newFile(t, dir, "plain", ""), newFile(t, dir, "locked", "secret")
	public := newFile(t, dir, "public", "")
	write(t, public.path, ssh.MarshalAuthorizedKey(public.signer.PublicKey()))
	moved := newFile(t, dir, "moved", "")
	write(t, moved.path+".pub", ssh.MarshalAuthorizedKey(moved.signer.PublicKey()))
	if err := os.Remove(moved.path); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "text"), []byte("hello"))
	old := filepath.Join(dir, "old") // the old format does not tell the public key
	write(t, old, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Headers: map[string]string{"Proc-Type": "4,ENCRYPTED", "DEK-Info": "AES-128-CBC,00"}, Bytes: []byte("x")}))
	write(t, old+".pub", ssh.MarshalAuthorizedKey(newFile(t, dir, "other", "").signer.PublicKey()))
	ended := newFile(t, dir, "ended", "")
	write(t, ended.path+"-cert.pub", certify(t, ended, time.Now().Add(-time.Hour)))

	list := []string{
		plain.path, locked.path, public.path, moved.path, filepath.Join(dir, "text"), old, ended.path,
		filepath.Join(dir, "gone"), filepath.Join(dir, "id_rsa"), plain.path, "none",
	}
	k, err := For(context.Background(), sshconfig.Options{"identityfile": list, "identityagent": {"none"}, "addkeystoagent": {"true"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(k.Offered); !slices.Equal(got, []string{"plain", "locked", "old", "ended"}) {
		t.Errorf("offered: %q", got)
	}
	want := map[string]State{"public": PublicOnly, "moved": PublicOnly, "text": Unreadable, "ended-cert.pub": Expired, "gone": Missing}
	if got := states(k.Useless); len(got) != len(want) || !slices.Equal(names(k.Useless)[len(want)-1:], []string{"gone"}) {
		t.Errorf("useless: %v", got)
	} else {
		for name, state := range want {
			if got[name] != state {
				t.Errorf("%s is %d, not %d", name, got[name], state)
			}
		}
	}
	if s := states(k.Offered); s["plain"] != Ready || s["locked"] != Locked || s["old"] != Locked {
		t.Errorf("states: %v", s)
	}
	if k.Agent != AgentOff || !k.AddKeys || k.Only || k.Off {
		t.Errorf("got %+v", k)
	}
	if first := k.Offered[0]; first.Type != "ED25519" || first.Fingerprint != ssh.FingerprintSHA256(plain.signer.PublicKey()) {
		t.Errorf("got %+v", first)
	}

	if runtime.GOOS != "windows" {
		if err := os.Chmod(plain.path, 0o644); err != nil {
			t.Fatal(err)
		}
		k, _ = For(context.Background(), sshconfig.Options{"identityfile": {plain.path}, "identityagent": {"none"}})
		if len(k.Offered) != 0 || k.Useless[0].State != TooOpen {
			t.Errorf("a file that others may read: %+v", k)
		}
	}
}

func TestPath(t *testing.T) {
	t.Setenv("SSC_TEST_DIR", "keys")
	o := sshconfig.Options{"hostname": {"web01.example.com"}, "host": {"web01"}, "user": {"me"}, "port": {"22"}}
	for in, want := range map[string]string{
		"~/.ssh/id": "/home/me/.ssh/id", "/k/%h-%r-%p%%": "/k/web01.example.com-me-22%", "%d/%n": "/home/me/web01",
		"/${SSC_TEST_DIR}/%k": "/keys/web01.example.com", `"/a b/c"`: "/a b/c", "~other/x": "~other/x",
	} {
		if got := filepath.ToSlash(Path(o, "/home/me", in)); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

var attempt = regexp.MustCompile(`Will attempt key: .*(SHA256:\S+)`)

// TestSameOrderAsSSH asks the real ssh what it offers and compares.
func TestSameOrderAsSSH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs an agent on a socket")
	}
	program, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("needs ssh")
	}
	dir, err := os.MkdirTemp("", "ssc") // short, for the socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	var files []file
	for i := range 4 {
		files = append(files, newFile(t, dir, "key"+strconv.Itoa(i), map[bool]string{true: "secret"}[i == 0]))
	}
	write(t, files[3].path+"-cert.pub", certify(t, files[3], time.Now().Add(time.Hour)))
	write(t, files[1].path+".cert", certify(t, files[1], time.Now().Add(time.Hour)))
	stranger := newFile(t, dir, "stranger", "")
	socket := filepath.Join(dir, "agent")
	sshtest.Agent(t, socket, map[string][]byte{"stranger": readFile(t, stranger.path), "key2": readFile(t, files[2].path), "key1": readFile(t, files[1].path)}, "stranger", "key2", "key1")

	host, _ := sshtest.Key(t, "")
	nobody, _ := sshtest.Key(t, "")
	port := sshtest.Serve(t, sshtest.Only(nobody.PublicKey(), nil), host, nil)
	for _, c := range [][2]string{{"no", ""}, {"yes", ""}, {"no", " CertificateFile " + files[1].path + ".cert\n"}} {
		only := c[0]
		config := filepath.Join(dir, "config-"+only)
		text := "Host web\n HostName 127.0.0.1\n Port " + strconv.Itoa(port) + "\n IdentityAgent " + socket + "\n IdentitiesOnly " + only +
			"\n StrictHostKeyChecking no\n UserKnownHostsFile /dev/null\n BatchMode yes\n" + c[1]
		for _, f := range files {
			text += " IdentityFile " + f.path + "\n"
		}
		write(t, config, []byte(text))
		log, _ := exec.Command(program, "-F", config, "-v", "web", "true").CombinedOutput()
		var want []string
		for _, m := range attempt.FindAllStringSubmatch(string(log), -1) {
			want = append(want, m[1])
		}
		o, err := sshconfig.Resolver{Config: config}.Options(context.Background(), "web")
		if err != nil {
			t.Fatal(err)
		}
		k, err := For(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, key := range k.Offered {
			got = append(got, key.Fingerprint)
		}
		if len(want) < 5 || !slices.Equal(got, want) {
			t.Errorf("%q: got %q\n%q\nssh says %q\n%s", c, names(k.Offered), got, want, log)
		}
		if k.Agent != AgentOn || k.Held != 3 || k.Only != (only == "yes") {
			t.Errorf("got %+v", k)
		}
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
