# Guidelines for AI coding agents

Read `CONTRIBUTING.md` first; its principles are binding.

## Verify

```bash
go vet ./... && go test ./... && golangci-lint run
GOOS=windows golangci-lint run && GOOS=darwin golangci-lint run
```

The end-to-end tests need `sshd`. As root, `/run/sshd` must exist.

## Layout

| Path | Purpose |
| :--- | :--- |
| `cmd/ssc` | Entry point |
| `internal/cli` | Commands without interface, their help and the shell completion |
| `internal/sshconfig` | Reads config files, finds problems, asks `ssh -G` |
| `internal/edit` | Changes config files: plan, backup, write, check, undo |
| `internal/archive` | Hosts that were taken out of the SSH config, and what stays despite a suggestion |
| `internal/inventory` | Finds hosts in `known_hosts`, the hosts file and Ansible inventories |
| `internal/control` | Shared connections to jump hosts and tunnels, and those that others have started |
| `internal/reach` | Checks whether the SSH server of a host answers |
| `internal/diagnose` | Finds out step by step why a host does not connect |
| `internal/connect` | `ssc ssh`: starts the real `ssh` and learns of successful logins |
| `internal/hostkeys` | Reads `known_hosts`, asks servers for their host keys, compares both |
| `internal/identity` | Finds the keys that `ssh` offers to a host, and the agent |
| `internal/hold` | Keeps the login to a jump host open on Windows, hands on connections and sessions |
| `internal/hostlist` | Shared lists of hosts: fetch, check, combine, change, save, write for `ssh` |
| `internal/detach` | Runs programs that must not use the terminal |
| `internal/snippets` | The user's own snippets and their file |
| `internal/fleet` | Runs a command on several hosts, with limits, and collects the results |
| `internal/results` | Saves what snippets have answered for some days, and deletes it |
| `internal/transfer` | Looks into folders and files here and on hosts, copies with rsync, over SFTP or with scp, changes files, also with sudo |
| `internal/panes` | Opens several sessions side by side, in tmux, Zellij, Windows Terminal or kitty |
| `internal/tags` | Tags and their file |
| `internal/favorites` | Entries with a star and their file |
| `internal/network` | The user's own networks (VPN, LAN) and their file, checks whether a network is connected, and which one a host needs |
| `internal/config` | ssc's own settings, `config.yaml` |
| `internal/yamlfile` | Reads YAML written by hand, strictly |
| `internal/release` | Asks GitHub for a newer ssc |
| `internal/state` | Sorting and details of the last session, last connections, may be lost |
| `internal/sshtest` | Small SSH server for tests, also with one-time codes |
| `internal/theme` | Themes and color schemes, only their values |
| `internal/draw` | How the interface looks: styles, frames, SSH config and other files in colors |
| `internal/search` | Finds rows by what somebody types |
| `internal/terminal` | Runs programs that take over the terminal |
| `internal/desktop` | Browser and clipboard |
| `internal/xdg` | Folders for ssc's own files |
| `internal/paths` | Lists all files and folders that ssc uses, for `ssc paths` and the key `.` |
| `internal/tui` | Interface (Bubble Tea v2) |
| `internal/natural` | Order of names: web2 before web10 |
| `internal/keyboard` | Keys on keyboards without Latin letters |
| `internal/i18n` | Texts, English is the key, translations in `locales`. `go run ./internal/i18n/translate fr` creates or fills one |
| `e2e` | Tests that use ssc like a person: `sees` waits for the screen, `pick` chooses in a menu |
| `docs` | Everything that is too long for the README, with its pictures |

## Rules with a reason

- `ssh` takes the home directory from the user database, not from `$HOME`. Use
  `sshconfig.HomeDir`, and `-F` with absolute paths in tests.
- `Host web[1-2]` never matches in OpenSSH, only `*` and `?` do.
- Patterns match the name as typed. A short name and its FQDN can therefore get
  different settings.
- Pass host names to `ssh` after `--`, never through a shell.
- The same goes for the programs in `internal/panes`: they get the name of a host only through
  `label` or encoded by `Job.command`, because each has other rules for quotes.
- Everything in the repository is in English, except `internal/i18n/locales`.
- ssc's own files go to the folders from `internal/xdg`. A new one also gets a line in
  `internal/paths` and in the table in `docs/settings.md`.
- Start `ssh -f` in its own process group (`runDetached` in
  `internal/terminal`). Otherwise the `ssh` it
  starts for a `ProxyJump` dies with the terminal, and the tunnel with it.
- Run text from files through `sshconfig.Clean` before showing it.
- Change SSH config files only through `internal/edit`. It keeps every line that is
  not affected and takes a change back if other hosts change without warning.
- Never connect with a config whose jump host leads back to itself, not even in a
  test: `ssh` then starts itself without end. `ssh -G` is safe.
- A change of the config that runs in the background goes through `writeLock`, so that
  ssc cannot end between writing and checking.
- Whatever changes a file for the user calls `remember` in `internal/tui/undo.go`, or `noUndo`
  if it cannot be taken back. Otherwise `Ctrl+Z` silently undoes the change before it.
- What starts something on hosts goes through `ifAnswered` in `internal/tui/silent.go`. Otherwise it
  hangs if the open connection to a jump host is dead.
- A new menu, question, form or key follows the section "Interface" in `CONTRIBUTING.md`.
- Never save or replace a host key without the user's answer, and never let shared lists
  bring host keys along. Everybody decides alone which host to trust.
- A command from a shared list is code of somebody else: show all of it before it can be used,
  with invisible characters visible, and never start one without a question that names the hosts.
- Whatever does something on several hosts at once goes through `productionAmong` in
  `internal/tui/production.go`, in the question that it has anyway and not in a second one.
- Never change a file without a backup in `~/.ssh/config.backup/`.
- An output of a command can contain secrets. It goes only to the files of `internal/results`,
  never to a log, a message or an export.
- Say in the pull request what was not tested, for example on real Windows.
