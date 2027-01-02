# Your SSH config

## Changes to your files

New entries go to files of their own in `~/.ssh/config.d`, and existing ones are
edited where they are. Comments, order and permissions of a file stay as they are.

| File | Content |
| :--- | :--- |
| `00-ssc-bastions.conf`, `00-ssc-hosts.conf`, `00-ssc-tunnels.conf` | New entries, read first |
| `zz-ssc-patterns.conf` | New patterns, read last, so that yours win |
| `zz-ssc-shared-…conf` | One file per [shared list](lists.md), after all your own files |
| `00-ssc-shared-…conf` | The [tunnels](lists.md#tunnels) of a shared list, read first, because each needs a connection of its own |
| `zz-ssc.conf` | The second pass for [short names](#short-names) |

While you edit an entry, the form compares it with what is in the file now: what goes away
is on red, what is new on green.

<img src="images/edit-host.png" alt="The form for a host: the entry with the old user on red, the new user and port on green" width="750">

Before each change, ssc copies the file to `~/.ssh/config.backup`, which keeps the
last 20 versions. Afterwards it asks `ssh` for the settings of all hosts. If `ssh`
reports an error or a host changes that you did not edit, ssc puts the old content
back. For patterns, the message names how many hosts have changed.

ssc needs `Include ~/.ssh/config.d/*` at the top of `~/.ssh/config`. It offers to
add the line, or to create the file if you have none. It leaves files outside of `~/.ssh` alone.

From OpenSSH 9.9 on, an `Include` can have variables, such as `${WORK}/ssh/*` or `%d/.ssh/work`. ssc
reads these files as well, unless the path depends on the host, as with `%h` or `%n`. Then the
[messages](usage.md#messages) say so, because ssc does not know the hosts in there.

## Options

All options of `ssh` without a field of their own share the field "Options", which says how many are set.
`Enter` opens it. Options that belong together are below one title, such as "Forwarding" or "Login".

<img src="images/host-options.png" alt="The open field for options: groups with one option and its value in each line, and below them what the option does" width="750">

Options with a few fixed values, such as `ForwardAgent`, `AddKeysToAgent` or `LogLevel`, are always there.
`Space` goes through the values, from "not set" to the last one, and the text below explains them. What is
not set comes from your patterns or from `ssh`, and its value is in brackets. Options that your `ssh` does
not know are left out. Some can also have another value, such as `AddKeysToAgent 1h` or a socket for
`ForwardAgent`: `e` edits it.

`UseKeychain` only exists in the `ssh` of macOS, so ssc offers it only there. If other computers use the same
config, also set `IgnoreUnknown UseKeychain` in `Host *`, in the same block or an earlier one. Their `ssh`
otherwise refuses the whole config. Within a block, ssc writes it in front of the other options, as `ssh`
needs it.

Any other option, such as `ServerAliveInterval 60`, has a line in its group as soon as it is set. Change its
value right there. To add one, type it while the field is closed, or go to the last line with `G`. `Enter` goes
on with the next option, and in an empty line it closes the field. `Ctrl+U` empties a line, and empty lines
go away. You can paste several lines from another config at once, comments are left out. Options with
a semicolon in them are not in the field, ssc leaves them as they are.

## Commands in Match blocks

`ssh` runs the command of a `Match exec` whenever it reads the config, and ssc asks `ssh` for the
settings of each host. A command that takes a second therefore delays ssc by many seconds. ssc warns
if that happens. `ssh` reads the conditions in their order, so with the names in front, it runs
the command only for them:

```text
Match originalhost *.example.com exec "nc -z vpn.example.com 22"
```

## Several key files

The field for the key file shows the first `IdentityFile` of an entry. `ssh` tries several, so the
others are in the field "Options" and stay until you take them out there.

## Restore a backup

For the last changes since you have started ssc, [`Ctrl+Z`](usage.md#undo) is faster.

`B` lists the files as they were before each change, the newest first. Versions that are
the same as now are left out. `Enter` or `V` shows what changes: what comes back is on
green, what goes away on red, and what differs within a line stands out. On the left are
the numbers of the line, now and after restoring. If a change went to several files, you can
restore them together or one of them.

<img src="images/restore.png" alt="A comparison before restoring: line numbers, removed lines on red, new ones on green" width="750">

Everything that has changed in the file since then goes away too. The present version
gets a backup of its own, so you can take this step back as well. As after every change,
ssc asks `ssh` whether it can use the result.

## Move entries to the files of ssc

`v` moves entries from your own files to the ones in the table above: the selected one,
all that the view shows, so a search or filter narrows them down, or all from the same
file. The text moves as it is, together with the comment lines right above it.

`ssh` takes the first value it finds, and an entry in another file is read earlier or
later than before. ssc therefore asks `ssh` for all options of all names with the
changes in a temporary copy, and shows every difference before it writes. You can then
move only the entries that stay the same.

`Match` blocks and entries from shared lists stay where they are.

## Your own editor

`E` opens the file of the selected entry in `$VISUAL` or `$EDITOR`, at the right line if
ssc knows how to tell the editor. Without both, it takes `editor`, `nano`, `vim` or `vi`,
on Windows `edit` or `notepad`. ssc waits until the editor ends and adds `--wait` for
those that would return at once, such as VS Code.

There is a backup of the previous version, as for every change. Afterwards ssc reads the
config again. If `ssh` cannot use it, you can open the editor again, take the old version
back or leave it.

Files of shared lists do not open, because the next update would overwrite them.

## Short names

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

## Aliases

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
- A name can only belong to one host. The messages report a name that stands in two
  entries with different addresses, because `ssh` always takes the first one.
