# Shared lists

A list has jump hosts, hosts, tunnels, [snippets](snippets.md) and [networks](#networks) in one YAML file, for a team or just for all your own
computers. You see what changes before it is used, and the hosts also work with plain
`ssh`.

## Add a list

`7` shows your shared lists, and `n` sets one up in five steps: use an existing list or
create a new one, where it is, its address, which lists or hosts, and an overview. ssc
checks at once whether it can read the place, and for a new list also whether it can write
there. Nothing changes before you agree to the overview, and `Esc` goes back one step
without losing what you have entered. `Space` selects lists and hosts, and `Enter` goes on
with them. If you use lists already, ssc offers their repositories, computers and folders,
so that you do not enter an address twice.

`7` slides the lists in at the left, and the selected one filters the hosts and [all other
views](usage.md#columns), also those that your own config or another list has as well. `All`,
the `×` beside the search or `Esc` shows everything again.

The list is a YAML file in a Git repository such as one on GitLab or GitHub, on a jump
host, or on this computer:

```yaml
# hosts.yaml
version: 1
networks:                      # a VPN or LAN that hosts need
  - name: corp
    subnets: [192.0.2.0/24, 198.51.100.0/24]
    dns: intranet.example.com
    dns_address: 192.0.2.0/24  # optional, where the name has to lead
    probe: 192.0.2.1:443
jump_hosts:
  - name: bastion
    address: bastion.example.com
    network: corp
    domains: [example.com, root@example.net:2222]  # with user and port if needed
hosts:
  - name: web01.example.com
    jump: bastion              # also possible: address, port, user, network
    aliases: [shop, 192.0.2.7]
    tags: [ENV::prod, SVC:web]
tunnels:
  - name: grafana
    host: mon01.example.com
    local_port: 3000
    target: localhost:3000     # seen from mon01
snippets:
  - name: kernel               # a command to run on several hosts
    description: Which kernel runs, and since when
    command: uname -r; uptime
```

- **Several lists:** Your own config always wins. After that, the order in the
  [settings](settings.md#settings-file) counts. ssc shows where the lists disagree.
- **Changes:** ssc looks for a new version when it starts and then every hour, but uses it
  only after you have seen what changes: `Enter` in the [messages](usage.md#messages), or
  `7`, then `V` on the list. Jump hosts come first, because your logins go through them.
- **Mistakes:** An unknown name or a wrong value refuses the whole new version, and the
  last one stays in use. The same happens without a network.
- **On a jump host:** ssc reads a file such as `/srv/ssc/hosts.yaml` with your `ssh`, as
  soon as the jump host is connected. `A` in the list connects it if a code is needed. On
  Windows, a jump host that ssc can keep open needs `A`, and its own login, each time.
- **Login:** ssc runs your `git` with its own login, and stores no token. `A` fetches a
  list in the terminal, where Git can ask for one.
- **Write a single host:** `L` in the host list puts one of your own hosts into a list,
  `e` and `D` change hosts that come from one. ssc shows the change and commits it with your `git`, either for everybody
  at once or on a branch of its own for a review. Comments in the file stay. If a host
  has another user than your local one, you choose whether the list gets it. Aliases
  can be changed before you save; the export does not add them. The
  [export](#export) adds many hosts at once.
- **Without ssc:** Each list has a file of its own next to your others, such as
  `config.d/zz-ssc-shared-01-git-infra.conf`. Plain `ssh` uses it as well. Hosts of a list
  never get into your own files, and `D` removes the file together with the list. The name
  starts with `zz` because `ssh` takes the first value it finds: this way, your own
  entries win, and then the list that comes first in the settings. Raw SSH options such as `ProxyCommand` are not possible in a list.

### Domains

Everything below a domain goes through the jump host that has it, also hosts that no list
has. A domain can have a user and a port for all its hosts, written as for `ssh`:
`example.com`, `root@example.com`, `example.com:2222` or `root@example.com:2222`.

- The most exact domain counts, and only that one. If one jump host has `example.com` and
  another one `lab.example.com`, then `db01.lab.example.com` gets nothing from
  `example.com`. The order does not matter, not even across lists.
- A host in the list can have another `user`, `port` or `jump`, and keeps the rest of its
  domain. With `jump: none` it is reached directly.
- Jump hosts themselves get nothing from a domain.
- Your own config wins over all of this.

Other patterns are not possible, because something like `*` in a list would also change
hosts that have nothing to do with it. Options such as `ForwardAgent`, which let others
use your keys, belong in your own config.

### Tunnels

A tunnel opens a service that a host can reach on your own computer. The tunnels of a list
appear in the tunnels view (`3`) next to your own ones, and `Enter` starts and stops them.
They also work without ssc: `ssh -N grafana`.

- ssc never starts a tunnel by itself, and no other computer can use its port, whatever
  your config says about `GatewayPorts`.
- `target` is a name or address with a port, seen from the host. Lists cannot have
  tunnels in the other direction.
- `target: socks` is a SOCKS proxy. A browser that uses it reaches all web interfaces that
  the host can reach, so one tunnel is enough for a whole network. Let the proxy also
  resolve the names, in Firefox with "Proxy DNS when using SOCKS v5".
- `host` is a host or jump host of the list, or any host in one of its domains. If nobody
  knows how to get there, the tunnel is left out and ssc says so.
- If the local port is in use on your computer, `e` in the tunnels view sets another one
  only for you. It goes to your [settings](settings.md#settings-file), not to the list.
- `L` in the tunnels view puts one of your own tunnels into a list, together with its host
  if the list does not have it.

### Snippets

A list can have commands that everybody runs on [several hosts at once](snippets.md). They run
with the login of whoever starts them. So the preview of a new version shows every new or changed
command in full, and ssc asks before each start. Whoever may change the list can suggest
commands to everybody who uses it, so choose well who that is, or let changes go through a
review.

`L` in the snippets view (`5`) puts one of your own snippets into a list. A list can also have
nothing but snippets.

### Networks

Some hosts can only be reached in a certain network: through a VPN, or in the LAN of an
office. A list can declare these networks with portable checks, so that the same file works on
Linux, macOS and Windows. It does not matter how you get there, for example with WireGuard,
OpenVPN, Cisco, FortiClient, GlobalProtect or a cable:

- `subnets`: CIDR ranges. This computer needs an address in one of them, which ssc checks
  first and without network traffic.
- `dns`: an internal host name that resolves only in this network.
- `dns_address`: the address or CIDR range that this name has to lead to. It helps where a
  DNS server has an answer for every name.
- `probe`: an internal `host:port` that only answers in this network, over TCP.

At least one check is required, and **all that a network has must succeed**. So if two
customers or your network at home use the same range, `subnets` together with `dns` or `probe`
tells them apart. If a network can be reached through a VPN and in the office, `subnets` needs
the ranges of both. The text below the networks shows which check failed. Interface names and shell
commands are not supported, so a shared list never depends on one operating system or runs
arbitrary commands.

![The view for networks: the selected one is disconnected, with the check that failed and the hosts that need it](images/networks.png)

Attach `network: <name>` to a `jump_hosts` or `hosts` entry. Hosts and tunnels behind a jump
host automatically inherit its network along the full `ProxyJump` chain. You can also keep
your own networks and those of your hosts in `~/.local/share/ssc/networks.yaml` (using the same
`version: 1`, `networks:`, and `hosts:` format with `name` and `network` only); `~/.ssh/config`
remains standard OpenSSH. `L` in the networks view (`6`) writes one of your own to a shared list.

#### Which network a host needs

The first of these that has an answer counts:

1. Your own choice, with `N` or in the form. It can also be `none`, for a host that needs no
   certain network whatever the lists say. `automatic` takes the choice back.
2. The name of the host in the lists. A host that is there without a network needs none itself.
3. The network of its jump hosts. Hosts with a network of their own need both.
4. Its IP address, if a list has the same one with a network.

Several customers can use the same private addresses. If the lists have an address in
different networks, ssc does not guess: the path shows `network customer-a or customer-b`, and a
[message](usage.md#messages) asks you to choose. Until then ssc neither warns nor skips a
check for this host. In `networks.yaml`, a host without `network` needs none.

### Several lists in one repository

One Git repository can have a file for each topic or customer, such as `infra.yaml`,
`mgmt.yaml` and `customer1.yaml`. After you have entered its address, ssc shows all lists
in it, and everybody chooses the ones they need. One fetch and one login update all of
them. Whoever may read the repository can read all its lists, so a list that not everybody
may see needs a repository of its own.

If hosts of a list go through a jump host that only another file of the repository has,
ssc takes over that jump host as well, but no other hosts from there. The same goes for a
tunnel through such a jump host:

- The preview names the file, and also shows later changes of that jump host. If it has
  `domains`, these also count for hosts that no list has.
- If two other files mean different machines by that name, ssc uses neither and says so.
- If you use the other list too, the jump host is there only once.
- From another repository, ssc takes nothing. It says which jump host is missing.

A list from Ansible has the groups as tags such as `Ansible:web`. ssc only takes over
names, addresses, ports and groups, no other variables:

```bash
ansible-inventory --list | ssc export-ansible > ansible.yaml
```

## Create and edit

`7` shows your lists, and `e` opens the selected one with all its hosts. In that view,
`7` and `e` change to another list. `n`, `e` and `D` create, edit and delete hosts, jump
hosts, tunnels, snippets and networks. If a host or jump host gets a new name, what goes through it follows, and
one that is still in use cannot be deleted. ssc collects the changes, `Ctrl+Z` takes back the last one, `u` that one or all, and `w` shows them all
and saves them together. ssc keeps them only until you quit, and asks before that.

`7` and `n` [create a list](#add-a-list), also in an empty repository. You can choose its
first hosts from your own ones, or leave it empty at first.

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

## Check in a pipeline

`ssc check-list hosts.yaml` finds typos, invalid values and names that are listed twice.
It warns if the jump host of a host or the host of a tunnel is missing, if two hosts have
the same address, if two tunnels have the same local port, or if tags exclude each other. A snippet
without a command or with invisible characters is an error. Each line names the file and the line in it. The exit code is 1 for
errors, with `--strict` also for warnings, and 2 if a file cannot be read.
`--format json` or `yaml` prints the same for scripts. Neither an SSH config nor a login is needed.

When you create a list in a Git repository, ssc can add such a pipeline for GitLab or
GitHub: `.gitlab-ci.yml` or `.github/workflows/ssc-lists.yml`. It checks all lists in one
call, so that a jump host of one list counts for the others, and also finds lists that are
added later. If there is a `.gitlab-ci.yml` already, ssc leaves it alone and shows what to
add:

```yaml
check-ssc-lists:
  image: alpine:3
  before_script:
    - wget -qO /tmp/ssc.tar.gz https://github.com/NemesisRE/ssc/releases/download/v1.0.0/ssc_1.0.0_linux_amd64.tar.gz
    - tar -xzf /tmp/ssc.tar.gz -C /tmp ssc
  script:
    - /tmp/ssc check-list ./*.yaml
```

The pipeline uses the version of ssc that has created it, so change the address for a newer
one. Its runner needs access to GitHub, and an image with ssc works as well. GitHub only
accepts the file if your login may change workflows.

## Import

`I` lists hosts that you already use but that are missing in your SSH config:

- from `~/.ssh/known_hosts`, except for hashed names, which nobody can read
- from the hosts file of your system
- from an Ansible inventory, which `i` asks for: INI, YAML, a folder with both, or the
  output of `ansible-inventory --list`

The list shows the jump host and user that your patterns give each host. `P` checks
whether the hosts answer, `p` only the current one, and `b` connects its jump host if the
check needs it. ssc also [checks by itself](connections.md#reachability) those that need
no login. The dot in front of a host shows the result, as in the host list.

Hosts that answer are selected, unless only their IP address is known. A selected row has
a background color and a filled box. `Space` selects or deselects any host, and later checks
leave that as it is. `a` goes through all that answer, all, and none.

`Enter` creates the selected hosts after a preview, which says how many of them did not
answer or were not checked. ssc runs no inventory scripts and ignores `ansible_user`,
the user of Ansible itself.

## Export

`X` writes hosts and [tunnels](#tunnels) to a file or into a [list](#add-a-list), and asks which one if you have
lists. Press it again to choose another one. It offers the hosts of your own config and
also everything that the [import](#import) finds, so that those hosts can go straight into
a list. Selecting works as in the import, but ssc selects nothing by itself.

For a list, the view shows what the list lacks, including hosts of your own config.
`Enter` writes all selected hosts in one commit, together with the jump hosts that they
need. The preview also offers to write the users that differ from your local one. Hosts
behind several jump hosts are not offered, because a list cannot describe them, and neither
are tunnels with several ports.

Your own snippets are not in the export. `L` writes [one at a time](#snippets) to a list, so that
no command gets to others only because it was selected with everything else.

For a file, the view shows all hosts, also those from lists. The file is a list in YAML
that you can put on a jump host, for example with `scp`. Only you can read it at first, so
give others access there with `chmod`. They [add it](#add-a-list) with its path there. A later export replaces the file, but ssc never replaces one that it
did not export.
