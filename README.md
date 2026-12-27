# ssc – SSH Session Console

All hosts, patterns and jump hosts of your SSH config in one terminal window.
ssc builds on the config you already have: whatever works in ssc also works with
plain `ssh`.

> **Early version.** ssc reads and checks your config and connects to hosts. It
> does not change any file yet.

## What it does today

- Shows all hosts from `~/.ssh/config` and its includes in one table, with
  address, jump host and user as `ssh` really uses them
- Shows patterns such as `*.example.com` separately
- Connects with Enter or a double click, then returns to the list
- Finds mistakes that `ssh` accepts silently:
  - patterns that never match, such as `web0[1-2]`
  - an `Include` that only applies inside a `Host` block
  - short names that miss the jump host their FQDN gets
  - jump hosts that lead back to themselves
  - backup files that an `Include` loads as well
- Runs on Linux, macOS and Windows as a single file, in English and German

Planned for 1.0: add and edit hosts, patterns and jump hosts, import from
`known_hosts`, Ansible and `/etc/hosts`, tags and filters, port forwarding, and a
shared login for all connections through a jump host.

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
| `Tab` or `1` `2` `3` | Hosts, patterns, check |
| `r` | Read the config again |
| `q` | Quit |

Everything also works with the mouse. `SSC_LANG=en` or `SSC_LANG=de` sets the
language.

## Contribute

See [CONTRIBUTING.md](CONTRIBUTING.md). Report vulnerabilities as described in
[SECURITY.md](SECURITY.md).

## License

[GPL-3.0](LICENSE)
