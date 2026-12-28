# ssc – SSH Session Console

All hosts, patterns and jump hosts of your SSH config in one terminal window.
ssc builds on the config you already have: whatever works in ssc also works with
plain `ssh`.

> **Early version.** ssc makes a [backup](#changes-to-your-ssh-config) before it
> changes a file. Editing has not been tried by hand on Windows and macOS yet.

## What it does today

- Shows all hosts from `~/.ssh/config` and its includes in one table, with
  address, jump host and user as `ssh` really uses them
- Shows patterns such as `*.example.com` separately, with the hosts they apply to, and
  tells which pattern sets a value of a host
- Connects with Enter or a double click, then returns to the list
- Keeps a login to a jump host open, so that further connections through it ask
  no new password or one-time code, also on Windows
- Checks whether a host can be reached, also through a jump host, without a ping
- Shows when you were last connected to a host, also outside of ssc
- Starts and stops the port forwards of your config
- Creates, edits and deletes hosts, patterns, jump hosts and tunnels, with a preview
- Imports hosts from `known_hosts`, the hosts file and Ansible inventories
- Uses lists of hosts that your team shares in Git, from one or several sources
- Tags hosts and filters them by tag, jump host and source
- Finds mistakes that `ssh` accepts silently, and corrects most of them:
  - patterns that never match, such as `web0[1-2]`
  - an `Include` inside a `Host` block, or behind general settings that then win
  - short names that miss the settings of their full name
  - jump hosts that lead back to themselves
  - backup files that an `Include` loads as well
- Runs on Linux, macOS and Windows as a single file
- Speaks English and German, and is ready for more languages

## Install

Download the file for your system from the
[preview](https://github.com/NemesisRE/ssc/releases/tag/preview), which is built from
the newest state of `main`. There is no stable release yet. Or, with Go installed:

```bash
git clone https://github.com/NemesisRE/ssc
cd ssc
go build -o ssc ./cmd/ssc
```

ssc needs OpenSSH, which Windows 10 and 11 include as an optional feature.

## Use

```bash
ssc             # open the interface
ssc check       # look for problems, exit code 1 if there are errors
ssc list        # print all hosts, with --json for scripts
ssc check-team hosts.yaml   # check a team list, for example in a pipeline
ssc ssh web01   # ssh, but ssc remembers the connection
ssc -F file     # use another config
ssc help list   # explain a command, the same as ssc list --help
```

| Key | Action |
| :--- | :--- |
| `↑` `↓`, or as in Vim `k` `j` | Select |
| `←` `→`, or `h` `l` | Sideways, if `‹` or `›` beside the column titles shows that there is more |
| `Home` `End`, or `gg` `G` | First or last row |
| `PgUp` `PgDn`, or `Ctrl+B` `Ctrl+F` | One page up or down, `Ctrl+U` `Ctrl+D` for half a page |
| `Ctrl+P` `Ctrl+N` | Up or down, also while you type in a search or form |
| `Enter` | Connect |
| `s` | Search, `Esc` clears it |
| `Tab` or `1` to `5`, `0` | Hosts, jump hosts, tunnels, sockets, patterns, check |
| `x` | [Import and export](#import-and-export), `Esc` leads back |
| `n`, `e`, `d` | Create, edit, delete, in every view and for tags |
| `w` | Create a tunnel through the selected host |
| `c` | Correct the selected pattern |
| `f`, `F` | Filter, clear the filter |
| `o` | Sort, or click a column title |
| `t` | Tags of the selected host |
| `L` | Write the selected host to a team list |
| `b` | Connect or disconnect the jump host of the selected host |
| `p`, `P` | Check whether the selected host, or every host in the list, can be reached |
| `Enter`, `a` | In the check view: correct the selected problem |
| `Space`, `a`, `L`, `i` | In the import view: select, all or none, target, Ansible inventory |
| `Enter`, `d` | In the socket view: end the connection, disconnect it at once |
| `L`, `w`, `u` | In the view for team lists: choose the list, save, undo |
| `C` | Check whether your SSH config is set up for ssc |
| `r` | Read the config again |
| `m` or a right click | Everything you can do with the selected row |
| `?` | All keys that work in the current view |
| `:` | All commands by name, type to find one |
| `g` | Team lists, `e` there [edits](#create-and-edit-team-lists) one |
| `,` | Settings: theme, icons, colors, language |
| `q` | Quit |

In the jump host and tunnel views, `Enter` connects and disconnects. Everything
also works with the mouse.

### Completion

`ssc completion` prints what your shell needs to complete commands, options and, after
`ssc ssh`, all hosts of your SSH config with their aliases.

| Shell | How to use it |
| :--- | :--- |
| Bash | `eval "$(ssc completion bash)"` in `~/.bashrc` |
| Zsh | `eval "$(ssc completion zsh)"` in `~/.zshrc`, after `compinit` |
| Fish | `ssc completion fish > ~/.config/fish/completions/ssc.fish` |
| PowerShell | `ssc completion powershell \| Out-String \| Invoke-Expression` in `$PROFILE` |
| Nushell | `ssc completion nushell \| save -f ($nu.user-autoload-dirs.0 \| path join ssc.nu)` |
| [carapace](https://carapace.sh) | `ssc completion carapace`, into `ssc.yaml` in its folder `specs` |
| [lig](https://github.com/KevenGoncalves/lig) | `ssc completion lig`, into `ssc.toml` in its folder `specs` |

Use either your shell's own completion or one of the last two. Those have their own
completion for `ssh`, which `ssc ssh` then uses. Files that you save need to be written
again when a new version of ssc has new commands.

### Hosts for scripts

`ssc list --json` prints an array with `name`, `aliases`, `address`, `user`, `port`,
`jump`, `tags`, `file` and `line` of each host. A host that `ssh` cannot use also has an
`error`. For example, to pick a host with `fzf`:

```bash
ssc ssh "$(ssc list --json | jq -r '.[].name' | fzf)"
```

### Changes to your SSH config

New entries go to files of their own in `~/.ssh/config.d`, and existing ones are
edited where they are. Comments, order and permissions of a file stay as they are.

| File | Content |
| :--- | :--- |
| `00-ssc-bastions.conf`, `00-ssc-hosts.conf`, `00-ssc-tunnels.conf` | New entries, read first |
| `zz-ssc-patterns.conf` | New patterns, read last, so that yours win |
| `zz-ssc.conf` | The second pass for [short names](#short-names) |

Before each change, ssc copies the file to `~/.ssh/config.backup`, which keeps the
last 20 versions. Afterwards it asks `ssh` for the settings of all hosts. If `ssh`
reports an error or a host changes that you did not edit, ssc puts the old content
back. For patterns, the message names how many hosts have changed.

ssc needs `Include ~/.ssh/config.d/*` at the top of `~/.ssh/config`. It offers to
add the line, or to create the file if you have none. It leaves files alone that
[chezmoi](https://www.chezmoi.io) manages, and files outside of `~/.ssh`.

### Short names

`ssh` compares patterns with the name you type. With `Host web01` and `HostName
web01.example.com`, a jump host from `Host *.example.com` does not apply to
`ssh web01`. ssc finds such names. Press `0` and open the entry with `Enter` to
fix them: ssc shows what changes and then creates `~/.ssh/config.d/zz-ssc.conf`
with

```text
Match final all
```

`ssh` then reads the config a second time with the full name and fills in what is
still missing. This works in plain `ssh` too, and values of the short name itself
win. A general `Host *` also counts as set; write `Match final all` in its place if
it must not win over your patterns.

### Aliases

A host can have any number of further names, also IP addresses. The form has a field for
them, and ssc writes them to the `Host` line, so they work in plain `ssh` as well:

```text
Host test test.example.com test_example 192.0.2.7
  HostName test.example.com
```

- The search and `ssc ssh` know them, and the details of a host list them.
- An alias gets the same user, port and jump host as the host, even if no pattern matches
  it: ssc writes out what would be missing.
- ssc shows the first name without a dot in the list.
- A name can only belong to one host. The check view reports a name that stands in two
  entries with different addresses, because `ssh` always takes the first one.

### Jump hosts

`ssh` can share one login between connections if your config has a `ControlPath`:

```text
Host *
  ControlMaster auto
  ControlPath ~/.ssh/cm-%C
  ControlPersist 10m
```

A jump host that you connect in ssc stays connected until you disconnect it,
also after you leave ssc. The same is true for tunnels.

The `ssh` of Windows cannot share a connection. There, ssc logs in to the jump host
itself, keeps the login in a background process and passes connections on. Some things
are different:

- Only `ssc ssh` and what you start in ssc use this login. A plain `ssh` works as well,
  but logs in again.
- The host key of the jump host has to be known. Connect once with `ssh` for that.
- Keys work from a file or from the SSH agent. Certificates and keys on a security
  token work only through the agent, and Kerberos does not work.
- The jump host has to be reached directly, not through another one.
- Tunnels end with ssc, and they cannot ask for a password.

### Shared connections

The socket view, `4`, shows the connections that `ssh` shares through a `ControlPath`,
also those that you have opened without ssc: where they lead to, how long they are open
and which process keeps them. With OpenSSH 10.3 or newer it also shows what uses them.

`Enter` offers two ways to end a connection:

- **After the last session** (`ssh -O stop`): What runs in it goes on, but nothing new can
  use it. The connection leaves the list at once, because `ssh` can no longer be asked
  about it. If nothing uses it, it ends right away.
- **At once** (`ssh -O exit`): Everything that runs through it ends, also in other
  windows. ssc asks first and lists the hosts behind it. `d` leads there directly.

The name of a socket is often only a hash (`%C`). ssc compares it with the hosts of your
config, with earlier connections through ssc and with `known_hosts`. For others it shows
the command that started the connection, if the process still tells. A file that a crash
has left behind can be removed.

On Windows, `ssh` has no such sockets. There the view shows what ssc keeps open.

### Reachability

`p` checks the selected host and `P` all hosts in the list. ssc uses no ping, because many
networks block it. It opens a connection to the SSH port, through the jump host if there
is one (`ssh -W`), and waits for the server to name its version. It does not log in to
the host, but the server may log a connection without a login.

The list shows the result in front of each host:

| Mark | Meaning |
| :--- | :--- |
| `●` green | Reachable |
| `○` red | Not reachable |
| `·` | Not checked, or no clear result |
| `…` | Being checked |

A jump host with a shared login has to be connected first, with `b`: ssc never sends a
login in the background that may need a code.

ssc also checks by itself, if that needs no login: hosts without a jump host, and those
behind a jump host that is connected. It checks a server at most every 15 minutes, three
at a time, also over several starts, and hosts with the same address only once.

**Mind the servers:** Such a check is a connection without a login. Tools such as fail2ban
and newer versions of OpenSSH block an address for a while if it makes too many of them.
Behind a jump host, the checks of all colleagues come from the same address. If your
servers are strict, turn it off with `,` or in the [settings](#settings):

```yaml
check_reachability: false
```

### Last connected

ssc shows when you last connected to each host, and `o` sorts by it. To count
connections that you start yourself as well, let `ssc ssh` take the place of `ssh`:

```bash
alias ssh='ssc ssh'                    # bash, zsh, fish; in Nushell: alias ssh = ssc ssh
```

```powershell
function ssh { ssc ssh @args }         # PowerShell: in $PROFILE
```

`ssc ssh` gives all arguments to the real `ssh` and adds a `LocalCommand`, which `ssh`
runs after a successful login. Failed attempts therefore do not count. Your own
`LocalCommand` has priority, ssc does not remember connections to such hosts. An alias
only works in your shell: `scp`, `git`, Ansible and scripts still start `ssh` directly. On
Windows, `ssc ssh` also uses the login to the jump host that ssc keeps open.

The names and times are in [a file of their own](#files). Delete it whenever you like.

### Import and export

`x` lists hosts that you already use but that are missing in your SSH config:

- from `~/.ssh/known_hosts`, except for hashed names, which nobody can read
- from the hosts file of your system
- from an Ansible inventory, which `i` asks for: INI, YAML, a folder with both, or the
  output of `ansible-inventory --list`

The list shows the jump host and user that your patterns give each host. `Space` selects
a host, `a` all of them, and `Enter` creates the selected ones after a preview. ssc runs
no inventory scripts and ignores `ansible_user`, the user of Ansible itself.

`L` chooses where the hosts go: into your SSH config, into a [team list](#team-lists) or
into a file. For a team list, the view shows what the list lacks, including hosts of
your own config, and selects nothing by itself. `Enter` writes all selected hosts in one
commit, together with the jump hosts that they need. The preview also offers to write
the users that differ from your local one. Hosts behind several jump hosts are not
offered, because a list cannot describe them.

For a file, the view shows all hosts, also those from team lists. The file is a team
list in YAML that you can put on a jump host, for example with `scp`. Only you can read
it at first, so give others access there with `chmod`. They add it as
`bastion:/srv/ssc/hosts.yaml`, see [team lists](#team-lists). A later export replaces
the file, but ssc never replaces one that it did not export.

### Team lists

A team can share its hosts and jump hosts in a YAML file, in a Git repository such as
one on GitLab or GitHub, on a jump host, or in a local file. `g` shows your lists, `n`
adds one:

```yaml
# hosts.yaml
version: 1
jump_hosts:
  - name: bastion
    address: bastion.example.com
    domains: [example.com]     # everything below goes through it, also unlisted hosts
hosts:
  - name: web01.example.com
    jump: bastion              # also possible: address, port, user
    aliases: [shop, 192.0.2.7]
    tags: [ENV::prod, SVC:web]
```

- **Several lists:** Your own config always wins. After that, the order in the
  [settings](#settings) counts. ssc shows where the lists disagree.
- **Changes:** ssc looks for a new version when it starts, but uses it only after you
  have seen what changes. Jump hosts come first, because your logins go through them.
- **Mistakes:** An unknown name or a wrong value refuses the whole new version, and the
  last one stays in use. The same happens without a network.
- **On a jump host:** Enter `bastion:/srv/ssc/hosts.yaml` after `n`. ssc reads the file with
  your `ssh`, as soon as the jump host is connected. `l` in the list connects it if a
  code is needed. On Windows, a jump host that ssc can keep open
  needs `l`, and its own login, each time.
- **Login:** ssc runs your `git` with its own login, and stores no token. `l` fetches a
  list in the terminal, where Git can ask for one.
- **Write a single host:** `L` in the host list puts one of your own hosts into a list, `e` and `d` change hosts that
  come from one. ssc shows the change and commits it with your `git`, either for everybody
  at once or on a branch of its own for a review. Comments in the file stay. If a host
  has another user than your local one, you choose whether the list gets it. Aliases
  can be changed before you save; the import view does not add them. The
  [import](#import-and-export) view adds many hosts at once.
- **Without ssc:** The hosts are in `config.d/zz-ssc-team.conf`, for plain `ssh` as well.
  Raw SSH options such as `ProxyCommand` are not possible in a list.

A list from Ansible has the groups as tags such as `Ansible:web`. ssc only takes over
names, addresses, ports and groups, no other variables:

```bash
ansible-inventory --list | ssc export-ansible > ansible.yaml
```

### Create and edit team lists

`g` shows your lists, and `e` opens the selected one with all its hosts. In that view,
`L` changes to another list. `n`, `e` and `d` create, edit and delete hosts and jump
hosts. If a jump host gets a new name, its hosts follow, and one that is still in use
cannot be deleted. ssc collects the changes, `u` takes them back, and `w` shows them all
and saves them together. ssc keeps them only until you quit, and asks before that.

To create a list, add its address with `g` and `n`, even though there is no file yet. The first
`w` creates it, also in an empty repository.

| Place | How ssc saves | If somebody else was faster |
| :--- | :--- | :--- |
| Git | One commit, at once or on a branch for a review | Your changes go on top of theirs, and the server refuses a late push |
| On a computer with `ssh` | Replaces the file, and keeps the last one as `.bak` | Your changes go on top of theirs, and a lock lets only one person save at a time |
| Local file | Replaces the file | Your changes go on top of theirs |

If both have changed the same entry, ssc saves nothing and says so. Your changes stay in
the view.

On another computer, ssc uses `ssh` and not `scp`, which could overwrite the changes of
others unnoticed. You need a POSIX shell there and write access to the file and its
folder. Only Git shows who has changed what, so prefer it for a list that many people
change.

### Check team lists in a pipeline

`ssc check-team hosts.yaml` finds typos, invalid values and names that are listed twice.
It warns if a jump host is missing, if two hosts have the same address, or if tags
exclude each other. Each line names the file and the line in it. The exit code is 1 for
errors, with `--strict` also for warnings, and 2 if a file cannot be read. `--json`
prints the same for scripts. Neither an SSH config nor a login is needed.

```yaml
# .gitlab-ci.yml, with ssc in the image or fetched before
check-hosts:
  script:
    - ssc check-team --strict hosts.yaml
```

Name all files in one call if people use the lists together, so that a jump host of one
list counts for the others.

### Tags

A tag is plain (`important`), grouped (`SVC:web`) or scoped (`ENV::prod`). A host can
have several tags of a group, but only one value of a scoped group.

ssc suggests values for `ENV::` and `SVC:`, and all tags that you already use. It
never sets a tag by itself. To suggest others, list them in the
[settings](#settings):

```yaml
suggested_tags: ["ENV::prod", "ENV::dev", "SVC:web", "important"]
```

### Settings

ssc works without a settings file. Change a setting in ssc with `,` to create it, or
write it yourself:

```yaml
# ~/.config/ssc/config.yaml
language: de              # en, de or "" for the language of your system
theme: frames             # frames, p10k or plain
color_theme: one-dark-pro # see below
nerd_font: false          # icons, arrows and round ends
ansible_inventory: ""     # file or folder for the import
check_reachability: true  # check by itself which hosts answer
team_lists:               # the first one wins
  - name: infra
    git: https://git.example.com/infra/hosts.git
    path: hosts.yaml      # file in the repository, this is the default
  - name: ops
    ssh: bastion          # a host that your ssh knows, only for reading
    path: /srv/ssc/hosts.yaml
  - name: lab
    file: ~/lab.yaml
```

A change made in ssc shows at once and keeps your comments. The first previews used a
`config.toml`. ssc turns it into `config.yaml` once and keeps it as `config.toml.old`.

- **Theme:** `frames` has boxes around each part. `p10k` looks like the
  [powerlevel10k](https://github.com/romkatv/powerlevel10k) prompt. `plain` has no
  decoration and shows the most rows.
- **Colors:** `one-dark-pro`, `catppuccin-mocha`, `dracula`, `gruvbox-dark`, `nord`,
  `tokyo-night` and `gruvbox-light`.
- **Icons:** ssc cannot find out which font your terminal uses. Turn `nerd_font` on if
  it is one from [Nerd Fonts](https://www.nerdfonts.com), version 3 or newer.

`SSC_LANG=en ssc` uses another language for a single call.

### Files

ssc follows the
[XDG Base Directory Specification](https://specifications.freedesktop.org/basedir-spec/latest/).
Only the SSH config stays where `ssh` expects it, in `~/.ssh`.

| What | Where | Default |
| :--- | :--- | :--- |
| Settings | `$XDG_CONFIG_HOME/ssc/config.yaml` | `~/.config`, on Windows `%APPDATA%` |
| Tags | `$XDG_DATA_HOME/ssc/tags.json` | `~/.local/share`, on Windows `%APPDATA%` |
| Team lists in use | `$XDG_DATA_HOME/ssc/team` | as above |
| Filter and sorting | `$XDG_STATE_HOME/ssc/state.json` | `~/.local/state`, on Windows `%LOCALAPPDATA%` |
| Last connections | `$XDG_STATE_HOME/ssc/connections.jsonl` | as above |
| Last checks of hosts | `$XDG_STATE_HOME/ssc/checks.json` | as above |
| Tunnel sockets | `$XDG_RUNTIME_DIR/ssc` | `$XDG_STATE_HOME`, then `~/.local/state` |

## Contribute

See [CONTRIBUTING.md](CONTRIBUTING.md). Report vulnerabilities as described in
[SECURITY.md](SECURITY.md).

## License

[GPL-3.0](LICENSE)
