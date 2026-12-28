# Your SSH config

## Changes to your files

New entries go to files of their own in `~/.ssh/config.d`, and existing ones are
edited where they are. Comments, order and permissions of a file stay as they are.

| File | Content |
| :--- | :--- |
| `00-ssc-bastions.conf`, `00-ssc-hosts.conf`, `00-ssc-tunnels.conf` | New entries, read first |
| `zz-ssc-patterns.conf` | New patterns, read last, so that yours win |
| `zz-ssc-shared-…conf` | One file per [shared list](lists.md), after all your own files |
| `zz-ssc.conf` | The second pass for [short names](#short-names) |

Before each change, ssc copies the file to `~/.ssh/config.backup`, which keeps the
last 20 versions. Afterwards it asks `ssh` for the settings of all hosts. If `ssh`
reports an error or a host changes that you did not edit, ssc puts the old content
back. For patterns, the message names how many hosts have changed.

ssc needs `Include ~/.ssh/config.d/*` at the top of `~/.ssh/config`. It offers to
add the line, or to create the file if you have none. It leaves files alone that
[chezmoi](https://www.chezmoi.io) manages, and files outside of `~/.ssh`.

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
- A name can only belong to one host. The check view reports a name that stands in two
  entries with different addresses, because `ssh` always takes the first one.
