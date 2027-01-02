<div align="center">

<img src="docs/images/logo.svg" alt="ssc – SSH Session Console" width="320">

# SSH Session Console

**Your SSH hosts in one shared list, for your team or all your computers, used with plain `ssh`.**

[![CI](https://img.shields.io/github/actions/workflow/status/NemesisRE/ssc/ci.yml?branch=main&label=CI&logo=githubactions&logoColor=white&style=flat-square)](https://github.com/NemesisRE/ssc/actions/workflows/ci.yml)
[![Coverage](https://img.shields.io/coverallsCoverage/github/NemesisRE/ssc?branch=main&label=Coverage&logo=coveralls&style=flat-square)](https://coveralls.io/github/NemesisRE/ssc?branch=main)
[![CodeQL](https://img.shields.io/github/actions/workflow/status/NemesisRE/ssc/github-code-scanning/codeql?branch=main&label=CodeQL&logo=github&logoColor=white&style=flat-square)](https://github.com/NemesisRE/ssc/actions/workflows/github-code-scanning/codeql)
[![Release](https://img.shields.io/github/v/release/NemesisRE/ssc?label=Release&logo=github&style=flat-square)](https://github.com/NemesisRE/ssc/releases)
[![Go](https://img.shields.io/github/go-mod/go-version/NemesisRE/ssc?label=Go&logo=go&logoColor=white&color=00ADD8&style=flat-square)](go.mod)
[![License](https://img.shields.io/github/license/NemesisRE/ssc?label=License&logo=gnu&logoColor=white&color=A42E2B&style=flat-square)](LICENSE)
![Linux](https://img.shields.io/badge/Linux-supported-FCC624?logo=linux&logoColor=white&style=flat-square)
![macOS](https://img.shields.io/badge/macOS-supported-999999?logo=apple&logoColor=white&style=flat-square)
![Windows](https://img.shields.io/badge/Windows-supported-0078D4?style=flat-square)

<img src="docs/images/demo.gif" alt="Recording of ssc with the pressed keys: take over a new version of a shared list, find the new host, connect through its jump host, look into a file there, start a tunnel, change theme and colors" width="850">

</div>

`ssc` is a terminal interface for your SSH config. Keep hosts and jump
hosts in one shared list, and your team or all your computers have them at hand, next to
their own.

## Shared lists

```yaml
# hosts.yaml
version: 1
networks:                      # a VPN or LAN that hosts need
  - name: corp
    subnets: [192.0.2.0/24]    # all checks given must succeed
    dns: intranet.example.com
    probe: 192.0.2.1:443
jump_hosts:
  - name: bastion
    address: bastion.example.com
    network: corp              # inherited by hosts and tunnels behind it
    domains: [example.com]     # everything below goes through it
hosts:
  - name: web01.example.com
    jump: bastion
    tags: [ENV::prod, SVC:web]
tunnels:
  - name: grafana              # ssh -N grafana
    host: web01.example.com
    local_port: 3000
    target: localhost:3000
snippets:
  - name: disk-free            # run it on many hosts at once
    command: df -h
```

- **Where you want it:** in a Git repository, on a jump host, or in a local file. Use
  several lists at once, your own config always wins.
- **More than hosts:** share [networks](docs/lists.md#networks), [tunnels](docs/lists.md#tunnels) and
  [snippets](docs/snippets.md), too, the commands that you all need now and then. ssc never
  starts a tunnel or snippet by itself.
- **No surprises:** a new version is used only after you have seen what changes, with every
  new command in full.
- **Edit together:** create and change lists in ssc. It never overwrites what somebody
  else has saved in the meantime.
- **Checked in CI:** `ssc check-list hosts.yaml` finds mistakes before others get them.
- **No lock-in:** each list becomes a file of its own in your SSH config, so `ssh`, `scp`
  and `git` know the hosts too, even without ssc. Your own files stay as they are.

<div align="center">
<img src="docs/images/list-update.png" alt="ssc shows which hosts a new version of a list adds, changes and removes" width="750">
</div>

`7` slides your lists in beside the hosts, and the selected one filters every view:

<div align="center">
<img src="docs/images/lists.png" alt="The shared lists at the left, and beside them only the hosts of the selected list" width="750">
</div>

Press `7`, then `n` to add your first list. [More about lists](docs/lists.md)

## One login for the jump host, also on Windows

Log in to a jump host once, even with a one-time code, and reach everything behind it
until you disconnect. On Linux and macOS, `ssh` can share a connection like that
(`ControlMaster`). The `ssh` of Windows cannot, so every new session there logs in again,
with a new code if the jump host wants one.

**ssc closes this gap:** on Windows it keeps the login itself, in the background, and opens
all your sessions through it, several at once. It needs no WSL and nothing on your servers.

This works for everything that you start in ssc, and in any terminal with `ssc ssh web01`.
A plain `ssh` still logs in by itself. [What else is different on Windows](docs/connections.md#jump-hosts)

## And everything around it

- **VPNs and LANs:** declare the [networks](docs/lists.md#networks) that your hosts need, in
  shared lists or locally, with portable subnet, DNS or TCP checks that work across Linux, macOS
  and Windows. Jump hosts pass their network on to hosts and tunnels behind them, disconnected
  networks appear as `◆` in the list and
  connection path, the interface asks before connecting, and `ssc ssh` warns on `stderr`.
- **Tunnels:** create, start and stop port forwards, your own and those of a list.
- **Snippets:** run a saved command on [many hosts at once](docs/snippets.md), share it in a list, and
  see which host answers differently.
- **Files:** browse the folders of a host beside your own, and [copy](docs/files.md) what differs
  to or from many hosts at once. Look into a file in colors, and
  [edit it in your editor](docs/files.md#edit-a-file), also with `sudo`. ssc shows first what would change.
- **Tags:** group hosts your way and [see and change them](docs/usage.md#the-view-for-tags) in one
  place. [Production systems](docs/usage.md#production-systems) among many selected hosts are left
  out until you include them.
- **Side by side:** open sessions on [several hosts at once](docs/usage.md#sessions-side-by-side)
  in tmux, Zellij, Windows Terminal or kitty, and type on all of them if you want to.
- **Reachability:** see which hosts answer, also behind a jump host, without a ping, and
  [find out why](docs/connections.md#why-does-it-not-connect) one does not.
- **Host keys:** compare fingerprints before you trust a server, see what has changed, and
  clean up `known_hosts`.
- **Your config:** create and edit hosts and patterns, in ssc or in your own editor, and
  find mistakes that `ssh` accepts silently.
- **Safe changes:** see a preview first. ssc backs up every file before it changes it, and
  takes the change back if `ssh` reports an error or other hosts change unexpectedly.
- **Clean up:** find hosts that do not answer any more or are there twice, merge them, or put
  them into an [archive](docs/cleanup.md) from which you can bring them back.
- **Import and export:** from `known_hosts`, the hosts file and Ansible inventories, to a
  file or a shared list.
- **Zellij and tmux:** use ssc in a pane of Zellij, also with the mouse, or run either of
  them on your servers. Automatic tests cover both.
- **Keyboard or mouse:** search, tags, [favorites](docs/usage.md#favorites), filters, Vim keys and [themes](docs/themes.md), in English and German.

> [!NOTE]
> **How ssc is made**
>
> All code in this project was written by AI (Claude). What it does was decided by a
> person: I planned ssc for my own daily work with jump hosts, and to share the parts of
> an SSH config that a team or several computers have in common. Everything else stays
> personal. I made the design decisions, and used and corrected ssc until it felt right.
>
> Every change runs through automated tests on Linux, macOS and Windows. I have not
> reviewed the code line by line myself. ssc works with your SSH config, so it shows you
> every change first and keeps a backup. If you find a mistake, please
> [open an issue](https://github.com/NemesisRE/ssc/issues).

## Install

Download the file for your system from the
[latest release](https://github.com/NemesisRE/ssc/releases/latest), or build it. The
[preview](https://github.com/NemesisRE/ssc/releases/tag/preview) is always the newest commit.

```bash
git clone https://github.com/NemesisRE/ssc
cd ssc
go build -o ssc ./cmd/ssc
```

[Check that a download is genuine](SECURITY.md#check-a-download) before you run it.

From 1.1.0 on, every release also has Linux packages. They install OpenSSH if it is missing, and
the [completion](docs/usage.md#completion) for Bash, Zsh and Fish. For a new version, install
the new package.

| System | After the download |
| :--- | :--- |
| Debian, Ubuntu | `sudo apt install ./ssc_*.deb` |
| Fedora | `sudo dnf install ./ssc_*.rpm` |
| openSUSE | `sudo zypper install --allow-unsigned-rpm ./ssc_*.rpm` |
| Alpine | `sudo apk add --allow-untrusted ./ssc_*.apk` |
| Arch | `sudo pacman -U ./ssc_*.pkg.tar.zst` |

ssc is a single file and needs only OpenSSH. Windows 10 and 11 include it as an optional
feature.

## Use

```bash
ssc                         # open the interface
ssc ssh web01               # ssh, remembers the connection and warns on a missing network
ssc list --format json      # all hosts, for scripts, also as yaml
ssc check                   # look for problems in your SSH config
ssc check-list hosts.yaml   # check a list
```

> [!TIP]
> Press `?` in ssc for all keys, and `/` there to find one by what it does.

## Documentation

| | |
| :--- | :--- |
| [Lists](docs/lists.md) | Create, edit, check, networks, import and export |
| [Usage](docs/usage.md) | Commands, keys, completion, tags |
| [Connections](docs/connections.md) | Jump hosts, shared connections, networks, host keys, problems, reachability |
| [Snippets](docs/snippets.md) | Run commands on several hosts, compare the results, share them |
| [Files](docs/files.md) | Browse folders on hosts, copy, look into files and edit them, also with `sudo` |
| [Your SSH config](docs/ssh-config.md) | What ssc changes, backups, short names, aliases |
| [Themes and colors](docs/themes.md) | Pictures of all themes and color schemes |
| [Settings](docs/settings.md) | Settings file, where ssc keeps its files |

## Inspiration

No code of these projects is in ssc, but some of their ideas are:

- [purple](https://github.com/erickochen/purple), also for SSH, was the model for how ssc is built
  up. Its issues led to several features, too.
- [sofka](https://github.com/nklmilojevic/sofka), for Kubernetes, was the other model for how you
  move through the interface.
- [ClusterSSH](https://github.com/duncs/clusterssh) was the model for sessions on several hosts
  side by side.
- [delta](https://github.com/dandavison/delta) was the model for how ssc shows changes, and
  [powerlevel10k](https://github.com/romkatv/powerlevel10k) for one of the
  [themes](docs/themes.md#p10k).

The public issues of [lazyssh](https://github.com/Adembc/lazyssh),
[susshi](https://github.com/yatoub/susshi) and [XPipe](https://github.com/xpipe-io/xpipe) helped
to find mistakes in ssc. Thank you to everybody who works on these projects.

[Contribute](CONTRIBUTING.md) · [Report a vulnerability](SECURITY.md) · [GPL-3.0](LICENSE)
