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

// TestListInGit shares a list the way GitLab and GitHub do it: git over ssh, a
// main branch that is protected at some point, and a branch for a review.
func TestListInGit(t *testing.T) {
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
	address := fmt.Sprintf("ssh://git.example.com%s", repo)
	term.send("7n")
	term.sees("step 1 of 5")
	term.pick("Create a new list")
	term.sees("step 2 of 5")
	term.pick("Git repository")
	term.sees("Address and access")
	term.send(address, enter)
	term.sees("Name of the list", "hosts.yaml")
	term.send(enter)
	term.sees("Which hosts?")
	term.pick("None yet")
	term.sees("Create the list hosts?")
	term.pick("Save for everybody at once")
	term.sees("List hosts created. n adds the first entry.")
	add := func(host string) {
		t.Helper()
		term.send("n")
		term.sees("New in the list hosts")
		term.send(enter)
		term.sees("New host in the list hosts")
		term.send(host, ctrlS)
		term.sees("1 change, w saves it.")
		term.send("w")
		term.sees("Change the list hosts?")
	}
	add("web01.example.com")
	term.pick("Save for everybody at once")
	term.sees("Use the new version of hosts")
	term.pick("Take over")
	term.sees("List hosts taken over")
	if got := git("show", "main:hosts.yaml"); !strings.Contains(got, "web01.example.com") {
		t.Errorf("list:\n%s", got)
	}

	// The server now wants a review. A refused change must not get lost.
	hook := filepath.Join(repo, "hooks", "pre-receive")
	writeFile(t, hook, "#!/bin/sh\nwhile read -r old new ref; do\n  if [ \"$ref\" = refs/heads/main ]; then echo 'main is protected'; exit 1; fi\ndone\n")
	if err := os.Chmod(hook, 0o700); err != nil {
		t.Fatal(err)
	}
	term.send("7", "\x1b[F", "e") // the last list
	term.sees("web01.example.com")
	add("db01.example.com")
	term.pick("Save for everybody at once")
	term.sees("main is protected", "If the branch is protected, save it on a branch of its own.", "Press Enter")
	term.send(enter)
	term.sees("Not saved yet", "+ db01.example.com")
	term.send("w")
	term.sees("Change the list hosts?")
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
	term.send("qq")
	term.exits()

	// After the merge, the next start offers the new version.
	git("update-ref", "refs/heads/main", branch)
	term = openSSC(t, dir, config)
	term.sees("New version of the lists: hosts")
	term.send("7", "V")
	term.sees("+ db01.example.com")
	term.pick("Take over")
	term.sees("List hosts taken over", "db01")
	term.send("qq")
	term.exits()
	if got := read(t, filepath.Join(dir, "config.d", "zz-ssc-shared-01-git-hosts.conf")); !strings.Contains(got, "db01.example.com") {
		t.Errorf("for ssh:\n%s", got)
	}

	// A second list in the same repository, with a host of the own config and a pipeline.
	// The server refuses the first try, and nothing that was entered is lost.
	term = openSSC(t, dir, config)
	term.sees("3 of 3")
	term.send("7n")
	term.sees("step 1 of 5")
	term.pick("Create a new list")
	term.sees("step 2 of 5")
	term.send(enter)
	term.sees("Which repository?", "In use: hosts") // no need to enter its address again
	term.send(enter)
	term.sees("There are already: hosts.yaml")
	term.send("customer1.yaml", enter)
	term.sees("Which hosts?")
	term.pick("Choose from your hosts")
	term.sees("Select the hosts", "▌ □ git.example.com")
	term.send(" ")
	term.sees("■ git.example.com")
	term.send(enter)
	term.sees("Create the list customer1?", "+ git.example.com")
	term.pick("Also add a pipeline for GitLab")
	term.sees(".gitlab-ci.yml checks all lists")
	term.send("\x1b[H")
	term.sees("▌ Back")
	term.pick("Save for everybody at once")
	term.sees("main is protected", "Press Enter")
	term.send(enter)
	term.sees("Create the list customer1?", ".gitlab-ci.yml checks all lists")
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	term.pick("Save for everybody at once")
	term.sees("Use the new version of customer1?")
	term.pick("Take over")
	term.sees("List customer1 taken over")
	if got := git("ls-tree", "--name-only", "main"); got != ".gitlab-ci.yml\ncustomer1.yaml\nhosts.yaml\n" {
		t.Errorf("files:\n%s", got)
	}

	// A file on another computer, which ssc creates there.
	term.send("n") // the lists are still open
	term.sees("step 1 of 5")
	term.pick("Create a new list")
	term.sees("step 2 of 5")
	term.pick("On a jump host or another computer")
	term.sees("Address and access")
	remote := filepath.Join(dir, "remote.yaml")
	term.send("git.example.com", "\t", remote, enter)
	term.sees("Which hosts?")
	term.pick("None yet")
	term.sees("Create the list remote?")
	term.pick("Save on git.example.com")
	term.sees("List remote created.")
	if got := read(t, remote); got != "version: 1\n" {
		t.Errorf("on the other computer:\n%s", got)
	}
	term.send("qq")
	term.exits()
}
