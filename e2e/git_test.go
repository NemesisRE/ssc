//go:build !windows

package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

// TestTeamListInGit shares a list the way GitLab and GitHub do it: git over ssh, a
// main branch that is protected at some point, and a branch for a review.
func TestTeamListInGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	dir := shortDir(t)
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	key := keygen(t, dir, "id", "")
	port := sshd(t, dir, "server", key+".pub")
	config := filepath.Join(dir, "config")
	writeFile(t, config, fmt.Sprintf(`Include %s/config.d/*
Host git.example.com
  HostName 127.0.0.1
  Port %d
  User %s
  IdentityFile %s
  IdentitiesOnly yes
  UserKnownHostsFile %s
  StrictHostKeyChecking accept-new
`, dir, port, me.Username, key, filepath.Join(dir, "known_hosts")))
	if err := os.Mkdir(filepath.Join(dir, "config.d"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_SSH_COMMAND", "ssh -F "+config)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "gitconfig"))
	writeFile(t, filepath.Join(dir, "gitconfig"), "[user]\n  name = Test\n  email = test@example.com\n[init]\n  defaultBranch = main\n")
	repo := filepath.Join(dir, "infra", "hosts.git")
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, out)
		}
		return string(out)
	}
	if out, err := exec.Command("git", "init", "-q", "--bare", repo).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	// The first list, in an empty repository.
	term := openSSC(t, dir, config, offline)
	term.sees("1 of 1")
	term.send("gn")
	term.sees("Git repository or YAML file")
	term.send(fmt.Sprintf("ssh://git.example.com%s", repo), enter)
	term.sees("File in the repository: hosts.yaml")
	term.send(enter)
	term.sees("Press Enter")
	term.send(enter, "ge")
	term.sees("This list does not exist yet")
	add := func(host string) {
		t.Helper()
		term.send("n")
		term.sees("New in the team list hosts")
		term.send(enter)
		term.sees("New host in the team list hosts")
		term.send(host, enter)
		term.sees("1 changes, w saves them.")
		term.send("w")
		term.sees("Change the team list hosts?")
	}
	add("web01.example.com")
	term.pick("Save for everybody at once")
	term.sees("Use the new version of hosts")
	term.pick("Take over")
	term.sees("Team list hosts taken over")
	if got := git("show", "main:hosts.yaml"); !strings.Contains(got, "web01.example.com") {
		t.Errorf("list:\n%s", got)
	}

	// The server now wants a review. A refused change must not get lost.
	hook := filepath.Join(repo, "hooks", "pre-receive")
	writeFile(t, hook, "#!/bin/sh\nwhile read -r old new ref; do\n  if [ \"$ref\" = refs/heads/main ]; then echo 'main is protected'; exit 1; fi\ndone\n")
	if err := os.Chmod(hook, 0o700); err != nil {
		t.Fatal(err)
	}
	term.send("ge")
	term.sees("web01.example.com")
	add("db01.example.com")
	term.pick("Save for everybody at once")
	term.sees("main is protected", "If the branch is protected, save it on a branch of its own.", "Press Enter")
	term.send(enter)
	term.sees("Not saved yet", "+ db01.example.com")
	term.send("w")
	term.sees("Change the team list hosts?")
	term.pick("Save on a branch of its own")
	term.sees("-> ssc/", "Press Enter")
	term.send(enter)
	term.sees("It counts once it is merged.")
	term.misses("Not saved yet")
	branch := strings.TrimSpace(git("for-each-ref", "--format=%(refname)", "refs/heads/ssc"))
	if got := git("show", branch+":hosts.yaml"); !strings.Contains(got, "db01.example.com") || !strings.Contains(got, "web01.example.com") {
		t.Errorf("branch %s:\n%s", branch, got)
	}
	if got := git("show", "main:hosts.yaml"); strings.Contains(got, "db01") {
		t.Errorf("main has changed:\n%s", got)
	}
	term.send("q")
	term.exits()

	// After the merge, the next start offers the new version.
	git("update-ref", "refs/heads/main", branch)
	term = openSSC(t, dir, config)
	term.sees("New version of the team lists: hosts")
	term.send("g", enter)
	term.sees("+ db01.example.com")
	term.pick("Take over")
	term.sees("Team list hosts taken over", "db01")
	term.send("q")
	term.exits()
	if got := read(t, filepath.Join(dir, "config.d", "zz-ssc-team.conf")); !strings.Contains(got, "db01.example.com") {
		t.Errorf("for ssh:\n%s", got)
	}
}
