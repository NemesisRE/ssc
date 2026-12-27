# ssc – SSH Session Console

All hosts, patterns and jump hosts of your SSH config in one terminal window.
ssc builds on the config you already have: whatever works in ssc also works with
plain `ssh`.

> **Early version.** ssc reads and checks your config and connects to hosts. It
> can create one small file for [short names](#short-names); it does not edit your
> SSH config yet.

## What it does today

- Shows all hosts from `~/.ssh/config` and its includes in one table, with
  address, jump host and user as `ssh` really uses them
- Shows patterns such as `*.example.com` separately
- Connects with Enter or a double click, then returns to the list
- Keeps a login to a jump host open, so that further connections through it ask
  no new password or one-time code (not on Windows yet)
- Starts and stops the port forwards of your config
- Tags hosts and filters them by tag, jump host and source
- Finds mistakes that `ssh` accepts silently:
  - patterns that never match, such as `web0[1-2]`
  - an `Include` that only applies inside a `Host` block
  - short names that miss the settings of their full name, which ssc can fix
  - jump hosts that lead back to themselves
  - backup files that an `Include` loads as well
- Runs on Linux, macOS and Windows as a single file
- Speaks English and German, and is ready for more languages

Planned for 1.0: add and edit hosts, patterns, jump hosts and tunnels, import from
`known_hosts`, Ansible and `/etc/hosts`, and the shared login on Windows.

## Install

There is no release yet. With Go installed:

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
ssc list        # print all hosts
ssc -F file     # use another config
```

| Key | Action |
| :--- | :--- |
| `↑` `↓` | Select |
| `Enter` | Connect |
| `s` | Search, `Esc` clears it |
| `Tab` or `1` to `5` | Hosts, patterns, jump hosts, tunnels, check |
| `f`, `F` | Filter, clear the filter |
| `o` | Sort, or click a column title |
| `t`, `x` | Add a tag, remove a tag |
| `b` | Connect or disconnect the jump host of the selected host |
| `a` | In the check view: fix short names |
| `r` | Read the config again |
| `l` | Change the language |
| `q` | Quit |

In the jump host and tunnel views, `Enter` connects and disconnects. Everything
also works with the mouse.

### Short names

`ssh` compares patterns with the name you type. With `Host web01` and `HostName
web01.example.com`, a jump host from `Host *.example.com` does not apply to
`ssh web01`. ssc finds such names. Press `a` in the check view to fix them: ssc
shows what changes and then creates `~/.ssh/config.d/zz-ssc.conf` with

```text
Match final all
```

`ssh` then reads the config a second time with the full name and fills in what is
still missing. This works in plain `ssh` too, and values of the short name itself
win. A general `Host *` also counts as set; write `Match final all` in its place if
it must not win over your patterns.

### Jump hosts

`ssh` can share one login between connections if your config has a `ControlPath`:

```text
Host *
  ControlMaster auto
  ControlPath ~/.ssh/cm-%C
  ControlPersist 10m
```

A jump host that you connect in ssc stays connected until you disconnect it,
also after you leave ssc. The same is true for tunnels. On Windows, tunnels end
with ssc, and they cannot ask for a password.

### Tags

A tag is plain (`important`), grouped (`Service:Web`) or scoped
(`Environment::Prod`). A host can have several tags of a group, but only one value
of a scoped group.

### Settings

ssc works without a settings file. Pressing `l` creates it, or write it yourself:

```toml
# ~/.config/ssc/config.toml
language = "de" # "en", "de" or "" for the language of your system
```

`SSC_LANG=en ssc` uses another language for a single call.

### Files

ssc follows the
[XDG Base Directory Specification](https://specifications.freedesktop.org/basedir-spec/latest/).
Only the SSH config stays where `ssh` expects it, in `~/.ssh`.

| What | Where | Default |
| :--- | :--- | :--- |
| Settings | `$XDG_CONFIG_HOME/ssc/config.toml` | `~/.config`, on Windows `%APPDATA%` |
| Tags | `$XDG_DATA_HOME/ssc/tags.json` | `~/.local/share`, on Windows `%APPDATA%` |
| Filter and sorting | `$XDG_STATE_HOME/ssc/state.json` | `~/.local/state`, on Windows `%LOCALAPPDATA%` |
| Tunnel sockets | `$XDG_RUNTIME_DIR/ssc` | `$XDG_STATE_HOME`, then `~/.local/state` |

## Contribute

See [CONTRIBUTING.md](CONTRIBUTING.md). Report vulnerabilities as described in
[SECURITY.md](SECURITY.md).

## License

[GPL-3.0](LICENSE)
