# Clean up and archive

`Z` shows hosts that may be of no use any more, and those that are there twice. ssc only
suggests: it never archives, merges or deletes anything by itself.

![The view for cleaning up with the reasons for each host](images/cleanup.png)

## What ssc suggests

| Why | When |
| :--- | :--- |
| no answer | The host has not answered any check for 90 days. Checks without a network do not count, and neither do those that say nothing about the host, such as a jump host that forbids them |
| no connection | You have not connected for 90 days. **ssc only knows the connections that it started itself**, also with [`ssc ssh`](usage.md#last-connected). It says so if it knows of none |
| same address | Another entry leads to the same address and port through the same jump host. That can be intended, for example to log in as another user |
| same host key | Another host has the same saved [host key](connections.md#host-keys). That is only a hint, because cloned machines often share one |

Hosts without an answer and without a connection come first. `o` sorts, `f` filters by the reason,
and `s` searches as in the list of hosts. The number of days is a setting (`,`). Hosts that
do not answer or are there twice are also in the [messages](usage.md#messages).

Jump hosts are not suggested for lack of a connection, because ssc does not count the
connections that go through them.

## What you can do

`Enter` asks what should happen to the host, or to all that you have selected with `Space`:

- **Archive** (`x`): see below.
- **Merge:** for two entries of the same host. One stays and gets the names of both, so whatever
  uses them goes on working. ssc shows both side by side and asks which value counts where they
  differ. The tags of both stay, except where they exclude each other.
- **Keep:** ssc does not suggest it again. The filter shows it under "stays", and there you
  can take this back.
- **Delete** (`D`).

![Merging two entries of the same host](images/merge.png)

Hosts from a [shared list](lists.md) are only reported. You can delete one in its list, which
does so for everybody.

## Archive

`x` takes a host out of your SSH config and puts it into the archive, also from the list of
hosts and for [several at once](usage.md#several-hosts-at-once). The archive keeps the entry as it
was, with its comments, its place, its other names and its tags. `ssh` does not read it.

`R` shows the archive, with the same search, filters and sorting as the list of hosts:

- `Enter` brings a host back to where it was. If its file is gone or ssc must not change it,
  the entry goes to the file of ssc. If another host has its name now, ssc asks for a new one. ssc
  also says if `ssh` would use another address, user, port or jump host than before, because
  your patterns have changed.
- `D` deletes a host from the archive for good. Only [`Ctrl+Z`](usage.md#undo) brings it back, until you quit.

![A host in the archive with its entry](images/archive.png)

Good to know:

- The host leaves your config only together with the step into the archive. Your config gets a
  [backup](ssh-config.md#restore-a-backup) as with every change.
- A jump host stays as long as other hosts or a pattern need it.
- Files that chezmoi manages stay as they are.
- If a pattern such as `Host *.example.com` still fits an archived name, `ssh` can connect without
  the entry. ssc tells you.
- Tunnels to the same machine have an entry of their own and stay.
- The archive does not touch `known_hosts`. `H` shows which saved keys no host needs any more.
- The [import](lists.md#import) still shows archived hosts, but at the end, and never selects them by itself.

The archive is [a readable file](settings.md#files), `archive.yaml`.
