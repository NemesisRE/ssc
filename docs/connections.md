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

## Shared connections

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

## Reachability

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
at a time, also over several starts, and hosts with the same address only once. The hosts
of the [import](team-lists.md#import-and-export) view are checked while it is open.

**Mind the servers:** Such a check is a connection without a login. Tools such as fail2ban
and newer versions of OpenSSH block an address for a while if it makes too many of them.
Behind a jump host, the checks of all colleagues come from the same address. If your
servers are strict, turn it off with `,` or in the [settings](settings.md#settings-file):

```yaml
check_reachability: false
```
