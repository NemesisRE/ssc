# Connections

## Jump hosts

`ssh` can share one login between connections if your config has a `ControlPath`:

```text
Host *
  ControlMaster auto
  ControlPath ~/.ssh/cm-%C
  ControlPersist 10m
```

A jump host that you connect in ssc stays connected until you disconnect it,
also after you leave ssc. The same is true for tunnels.

If your computer sleeps or changes its network, such a connection can be dead although `ssh` still
keeps it, and everything through it hangs. So ssc first asks the other side of an open connection
before it uses it for a session, a tunnel, a snippet or files. If there is no answer within three
seconds, it offers to connect again and then goes on. That ends what still runs through the old
connection. `p` and [`W`](#why-does-it-not-connect) notice a dead connection as well.

- A connection that works costs only the time of one way there and back. `Esc` ends the waiting.
- On Linux and macOS, ssc asks the server for port 1 on itself, because `ssh` has no better
  question. That can leave a line in the log of the server.
- `ssc ssh` does not ask. With `ServerAliveInterval 60` for the jump host, `ssh` ends a dead
  connection by itself after a few minutes.

The `ssh` of Windows cannot share a connection. There, ssc logs in to the jump host
itself, keeps the login in a background process and passes connections on, also several
sessions on the jump host itself at the same time. Some things are different:

- Only `ssc ssh` and what you start in ssc use this login. A plain `ssh` works as well,
  but logs in again.
- ssc also checks the host key there. If it is not known yet, ssc shows its fingerprint
  and asks, as `ssh` does.
- Keys work from a file or from the SSH agent. Certificates and keys on a security
  token work only through the agent, and Kerberos does not work.
- The jump host has to be reached directly, not through another one.
- Leave `ControlPath` out of your config on Windows: `ssh` then hangs as soon as it
  connects. ssc switches it off for its own sessions.
- The jump host limits how many sessions one login can have, usually to 10
  (`MaxSessions`). Sessions on hosts behind it do not count. If there is no room, `ssh`
  logs in again.
- A session on the jump host with `RemoteForward` or `ForwardX11` needs its own login.
- Tunnels end with ssc, and they cannot ask for a password.

## Shared connections

The socket view, `S`, shows the connections that `ssh` shares through a `ControlPath`,
also those that you have opened without ssc: where they lead to, how long they are open
and which process keeps them. With OpenSSH 10.3 or newer it also shows what uses them.

`Enter` offers two ways to end a connection:

- **After the last session** (`ssh -O stop`): What runs in it goes on, but nothing new can
  use it. The connection leaves the list at once, because `ssh` can no longer be asked
  about it. If nothing uses it, it ends right away.
- **At once** (`ssh -O exit`): Everything that runs through it ends, also in other
  windows. ssc asks first and lists the hosts behind it. `D` leads there directly.

The name of a socket is often only a hash (`%C`). ssc compares it with the hosts of your
config, with earlier connections through ssc, with `known_hosts` and with servers for git
such as GitHub, also for other users. For others it shows the command that started the
connection, if the process still tells. A file that a crash has left behind can be removed.

The details help with a connection that you do not recognize:

- **Service:** GitHub, GitLab and others by their name, `–` if ssc does not know it. `git fetch` shares its connection as
  well if your config says so for all hosts, and `ControlPersist` keeps it open afterwards.
- **DNS:** the names of the address. ssc asks the DNS server of your system for them.
  *Not confirmed* means that the name does not lead back to the address, so it proves nothing.
- **Same host key:** names that have the same key in `known_hosts` as the address.
- **Process:** whose it is, what has started it, if that still runs, and in which folder.
  The folder often tells which repository it was.
- **Stays open:** how long your config keeps the connection after its last use.

Older versions of OpenSSH do not tell the address. ssc then needs `lsof`, which macOS has and
many Linux systems have as well.

On Windows, `ssh` has no such sockets, so ssc has no socket view there. The views of the jump
hosts and tunnels show what ssc keeps open.

## kitty

[kitty](https://sw.kovidgoyal.net/kitty/kittens/ssh/) has its own way to start `ssh`. It brings its
terminfo along, so that programs on the host know the terminal, and its shell integration. Turn
on `kitten ssh` in the settings (`,`), and ssc uses it for sessions, also for those of `ssc ssh`
and side by side.

- **Your SSH config applies** with its jump hosts. ssc makes kitten use the shared connections of
  your config instead of its own, so an open jump host needs no second login.
- **Only for a shell in kitty itself:** not in tmux, for commands, or for hosts with a
  `RemoteCommand`. There, ssc starts plain `ssh` as always.
- **kitten writes to the host,** into `~/.terminfo` and `~/.local/share`, and needs a POSIX shell
  there. For a switch or another host without one, write `hostname name` and `delegate ssh` into
  `~/.config/kitty/ssh.conf`.

## Host keys

A host key tells whether you talk to the right server. `ssh` asks once whether you trust
it and saves it in `known_hosts`. The details of a host show the saved keys, and `H`, then `Space`, asks
the server of the selected host or jump host for its present one, without a login:

- **The saved one:** Everything is fine.
- **Not known yet:** You see the fingerprint before you decide. Compare it with what the
  administrator of the server tells you. Only then does ssc save it, as `ssh` would.
- **Changed:** ssc shows both. The server may have been set up again, or somebody may be
  listening. After a question, ssc replaces or removes the saved keys, with a
  [backup](ssh-config.md#restore-a-backup).
- **Revoked:** ssc warns and offers nothing else.

If a connection fails, ssc looks for a changed key by itself, as long as that needs no
login, and says so in the last line.

`H` twice lists all keys from the `known_hosts` files of your hosts and which host of your config
uses them. `D` removes the selected one, or all that a search has found. That helps to
clean up servers that are gone. Your system may save only a hash of each name. ssc then
shows the name if a host of your config has it, and "hidden name" otherwise: such a key
may belong to a server that you use without your config. Files of the system, certificate authorities, revoked keys and
patterns stay as they are.

ssc never trusts a key by itself, and [shared lists](lists.md) contain no host keys:
everybody decides alone which server to trust. `HostKeyAlias`, other ports and several
`known_hosts` files work as in `ssh`. With a `KnownHostsCommand`, ssc cannot tell.

## Why does it not connect

`W` follows the way to the selected host or jump host step by step and stops where it
ends. Each step shows its result, and the first problem comes with what it means and what
helps:

| Step | What ssc looks at |
| :--- | :--- |
| SSH config | Which user, address, port and jump host `ssh` would use |
| Network | If the host or a jump host needs a certain VPN or LAN, whether it is connected |
| Jump host | Whether it is connected. If not, whether it answers and shows the saved host key |
| Name | Whether the name is known where it has to be: on the jump host, or on this computer |
| Port | Whether an SSH server answers there |
| Host key | Whether it is the saved one. `H` compares and saves it, this check never does |
| Login | Only if you choose it: one login with your keys, by the real `ssh` |

- **Jump host:** If it needs a login, ssc offers it and then goes on by itself. Nothing
  asks for a one-time code without you.
- **Login:** ssc tries it once and without any question. It ends the connection right after
  the login, so nothing runs on the host. If the server also wants a password or a
  one-time code, ssc says so and stops there. A refused login can count for tools such as
  fail2ban.
- **On the jump host:** A shared connection does not tell why the jump host cannot reach a
  host. Only then does ssc run two commands there that change nothing: `getent` looks up
  the name, and `bash` opens the port. If that is not allowed, ssc says that it does not
  know the reason.
- **Without a login,** a check opens up to three connections to the server. A server that
  is off and a firewall that drops everything look the same from outside, and a server
  gives the same answer for a wrong user name and an unknown key. ssc then names both.

## SSH keys

`K` shows which keys `ssh` offers to the selected host or jump host, in the order in which
it offers them. That needs no connection: ssc reads the config, the key files and the
agent. For each key it shows the fingerprint, whether the agent has it and whether `ssh`
will ask for its passphrase. Certificates also show how long they are valid.

- **Offered is not accepted:** Only the host decides that. [`W`](#why-does-it-not-connect)
  tries the login and tells what came of it.
- **Too many keys:** `ssh` offers the keys of the agent before the files that are not in
  it, and most servers hang up after six. `IdentityFile` together with `IdentitiesOnly`
  offers only the key that fits.
- **What does not work:** Files that are missing, that others may read, or of which only
  the public part is here, and certificates that have ended. On Windows, ssc does not
  check who may read a file.
- **Private keys** stay where they are. ssc never shows one, asks for no passphrase here
  and copies nothing to a host.

On Windows, ssc asks the agent of OpenSSH, or the one in `SSH_AUTH_SOCK`.

Git Bash, MSYS2 and Cygwin have an `ssh` of their own, which cannot use the logins that ssc
keeps open. There, ssc takes the `ssh` of Windows, or another one made for Windows that comes
first in `PATH`. Keys in the agent of such a shell are not available then, only those in the
agent of Windows. Without an `ssh` for Windows, ssc uses the one of the shell.

## Reachability

`p` checks the selected host or jump host and `P` all in the list. ssc uses no ping, because many
networks block it. It opens a connection to the SSH port, through the jump host if there
is one (`ssh -W`), and waits for the server to name its version. It does not log in to
the host, but the server may log a connection without a login.

The list shows the result in front of each host:

| Mark | Meaning |
| :--- | :--- |
| `●` green | Reachable |
| `○` red | Not reachable |
| `◆` yellow/orange | Required network, such as a VPN, is not connected |
| `·` | Not checked, or no clear result |
| `…` | Being checked |

`W` tells [why](#why-does-it-not-connect) a host cannot be reached.

A jump host with a shared login has to be connected first, with `b`: ssc never sends a
login in the background that may need a code.

If a host or one of its jump hosts needs a [network](lists.md#networks), such as a VPN or LAN, that is not connected,
ssc skips the reachability check in the background, shows `◆` in yellow/orange, includes
the network in the host's connection path, and asks before connecting in the interface
(`Cancel` is selected by default). The questions for several sessions, a snippet and files
name the hosts and the network that each of them lacks. `ssc ssh` prints a warning to `stderr` and still
starts `ssh`. When local network interfaces change and the network is there, ssc re-checks
the network and the affected hosts automatically. In the details, `Path` also shows the live
state of the network and shared jump hosts and highlights only the next disconnected link
in yellow/orange.

![Hosts whose network is not connected, and the path to one of them](images/hosts-network.png)

ssc also checks by itself, if that needs no login: hosts without a jump host, and those
behind a jump host that is connected. It checks a server at most every 15 minutes, three
at a time, also over several starts, and hosts with the same address only once. The hosts
of the [import](lists.md#import) view are checked while it is open.

**Mind the servers:** Such a check is a connection without a login. Tools such as fail2ban
and newer versions of OpenSSH block an address for a while if it makes too many of them.
Behind a jump host, the checks of all colleagues come from the same address. If your
servers are strict, turn it off with `,` or in the [settings](settings.md#settings-file):

```yaml
check_reachability: false
```
