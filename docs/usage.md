# Usage

## Commands and keys

```bash
ssc             # open the interface
ssc check       # look for problems, exit code 1 if there are errors
ssc list        # print all hosts, with --format json or yaml for scripts
ssc check-list hosts.yaml   # check a list, for example in a pipeline
ssc paths       # print where ssc keeps its files, and what is in them
ssc ssh web01   # ssh, but ssc remembers the connection
ssc -F file     # use another config
ssc help list   # explain a command, the same as ssc list --help
```

| Key | Action |
| :--- | :--- |
| `↑` `↓`, or as in Vim `k` `j` | Select, or scroll the [details](#details) |
| `←` `→`, or `h` `l` | To the [column](#columns) beside this one: to the left the shared lists, to the right the details |
| `Shift+←` `Shift+→` | Sideways, if `‹` or `›` beside the column titles shows that there is more. In a form, sideways in a preview with long lines |
| `Shift+↑` `Shift+↓` | [Select](#several-hosts-at-once) the rows that you pass. In a column without anything to select, scroll the text below the left column. In a form, scroll the preview, as `PgUp` `PgDn` and the mouse wheel do |
| `Home` `End`, or `gg` `G` | First or last row, also in a menu |
| `PgUp` `PgDn`, or `Ctrl+B` `Ctrl+F` | One page up or down, `Ctrl+U` `Ctrl+D` for half a page |
| `Ctrl+P` `Ctrl+N` | Up or down, also while you type in a search or form |
| `→` in an empty field of a form | Take over the pale example, to use or change it |
| `Enter` | Connect. In a form, open the list of a field with `▾`, or go to the next field |
| `Ctrl+S` | Save a form. The button `Save` below the fields does the same, `↑` in the first field leads to it. It also saves a single value in the last line, as `Enter` does |
| `s` | [Search](#search). `Enter` leads to the list of what was found, where all keys work again. `Esc` clears the search |
| `Tab` | Between the two [columns](#columns), such as the list and the details |
| `1` to `5`, `0` | Hosts, jump hosts, tunnels, patterns, [snippets](snippets.md), [messages](#messages). The title of the messages is only there if there are any. Jump hosts and patterns have their hosts [beside them](#columns) |
| `6` | [Networks](lists.md#networks): VPNs and LANs that hosts need, hidden by default, `Esc` leads back |
| `7` | [Shared lists](#columns) at the left, on or off. The selected one filters all views, `e` [edits](lists.md#create-and-edit) it, `V` shows what a new version changes, `A` logs in to fetch it |
| `8` | [Tags](#the-view-for-tags) with their hosts, `Esc` leads back |
| `S` | [Sockets](connections.md#shared-connections) that `ssh` shares, `Esc` leads back. Not on Windows |
| `I` | [Import](lists.md#import) hosts into your SSH config, `Esc` leads back |
| `X` | [Export](lists.md#export) hosts to a file or a list, there also to choose another one |
| `Z` | [Clean up](cleanup.md): hosts that may be of no use any more, or are there twice, `Esc` leads back |
| `M` | [Connect beside ssc](#sessions-side-by-side): the selected host, or all selected hosts at once |
| `z`, `Q` | Browse and copy [files](files.md) between this computer and the selected hosts, and choose the host to show there |
| `#` | [`sudo`](files.md#with-sudo) on or off, for the files on hosts |
| `J` | Run a [snippet](snippets.md) on the selected hosts |
| `!` | [Start a program](#programs-on-this-computer) on this computer with the values of the selected host, such as an editor |
| `Y` | Results of the last [snippet](snippets.md#results) or [copy](files.md#copy), on a host its [saved results](snippets.md#results-of-a-host), `Esc` leads back |
| `x`, `R` | [Archive](cleanup.md#archive) the selected host instead of deleting it, and see the archive |
| `n`, `e`, `D` | Create, edit, delete, in every view, in menus and for tags. `e` also edits [files](files.md#edit-a-file), `D` also disconnects sockets |
| `d` | [Details](#details) at the right on or off, ssc remembers it. In a narrow window they open in the middle. For files, the [preview](files.md#look-into-a-file) |
| `E` | Open the entry in [your own editor](ssh-config.md#your-own-editor), also the place of a problem in the messages |
| `v` | [Move entries](ssh-config.md#move-entries-to-the-files-of-ssc) from your files to those of ssc |
| `T` | Create a tunnel through the selected host. Its name is up to you, or ssc suggests one such as `web01-8080` |
| `c` | Correct the selected pattern, or the selected problem in the messages |
| `y` | Choose what goes to the [clipboard](#clipboard): the command for `ssh`, `scp` or `rsync`, the name or the address |
| `f` | Filter, also for jump hosts, tunnels, patterns, snippets, the archive and when you clean up. `Clear filter` at its top ends it, also with a click below the search. It ends with ssc |
| `F` | Mark the selected entry as a [favorite](#favorites), or take the star away |
| `o` | Sort, or click a column title |
| `t` | Tags of the selected host or [pattern](#tags). In the view for tags, the hosts that get the selected one |
| `N` | Assign a [network](lists.md#networks), such as a VPN, to the selected host, selection or jump host |
| `L` | Write the selected host, tunnel, snippet or network to a list |
| `b` | Connect or disconnect the jump host of the selected host |
| `p`, `P` | Check whether the selected host, or every host in the list, can be reached, also for jump hosts, networks, the import and the export |
| `Space`, `a` | Select a host, all or none, to [change several at once](#several-hosts-at-once). In the import and the export, `a` begins with those that can be reached |
| `-` | Select all rows [from the last selected one up to here](#several-hosts-at-once) |
| `i` | In the import and the export: read an Ansible inventory |
| `w`, `u` | In the view for lists: save, undo |
| `W` | [Find out why](connections.md#why-does-it-not-connect) the selected host or jump host does not connect |
| `K` | [SSH keys](connections.md#ssh-keys) that `ssh` offers to the selected host or jump host |
| `O` | Open the service behind a running tunnel (`-L`) in the browser. ssc finds out whether it is `http` or `https`, and says so if it is no web page |
| `H` | [Host keys](connections.md#host-keys): `Space` compares the one of the selected host or jump host, `H` again lists all that `ssh` knows |
| `Ctrl+Z`, `Ctrl+Y` | [Undo](#undo) the last change, make it again |
| `B` | [Restore a backup](ssh-config.md#restore-a-backup), also of a [file](files.md#edit-a-file) on a host |
| `C` | Check whether your SSH config is set up for ssc |
| `r` | Read the config again |
| `m` or a right click | Everything you can do with the selected row |
| `?` | All keys that work in the current view. They work there too. `/` finds one by its key or by what it does, `Enter` runs the marked one. In a form, it explains the current field, all others and the keys |
| `U` | Look for a [new version of ssc](settings.md#new-versions) |
| `,` | Settings: theme, icons, colors, language |
| `.` | [Where ssc keeps its files](settings.md#files), `Enter` copies a path |
| `Esc` | One step back: search, column, view, selected list, or from a form to the menu that opened it, then to the list. A form with changes asks before it discards them. It never quits ssc |
| The same key again | Close what it has opened, for example `f` `f` for the filter, `,` `,` for the settings or `I` `I` for the import. Not while letters are text. Two keys go on first: `H` `H` shows all host keys, a third one leads back. `Y` in the results asks for earlier ones, if there are any |
| `q` | Close an open menu. Without one, `q` twice quits ssc, so that one too many does no harm |

In the jump host and tunnel views, `Enter` connects and disconnects. Before a jump host is
disconnected, ssc asks. Everything also works with the mouse.

A tunnel is only in the tunnel view if the host view has its host already. Otherwise it is in
both, so that you can also log in there. `ssc list` and `ssh` know every entry by its name.

## Columns

ssc shows two columns at a time, and `←` `→`, or `h` `l`, go from one to the next. What is not
there yet slides in, and what has no room slides out:

| View | From left to right |
| :--- | :--- |
| Hosts, tunnels, snippets | Shared lists, entries, details |
| Jump hosts, patterns, networks, tags | Shared lists, the group, its hosts, details of a host |

![The shared lists slid in beside the hosts, the list infra is selected](images/lists.png)

- **Shared lists:** `7`, or `←` in the first column. The cursor in the lists filters at once,
  in all these views: `All`, `Your own`, or one list. The button beside the search names the
  selected one, and `×` or `Esc` shows everything again. ssc does not remember it, because
  hidden hosts would look like missing ones. Jump hosts and networks that the hosts of the list
  need are there as well, even if they come from elsewhere.
- **Jump hosts, patterns, networks and tags:** beside the selected one are the hosts that go through it, that it
  applies to, that need it, or that have it. They have a search and a filter of their own, and all keys for hosts work there:
  select, copy files, run a snippet. `d` slides on to the details of a host.
  For a `Match` block with conditions such as `exec`, only `ssh` knows the hosts.

![A jump host and the hosts behind it](images/jump-hosts.png)

In a narrow window there is one column, and the same keys lead to the same places.

## Details

If the details beside the list are longer than the window, their last line says how much is
missing, for example `↓ 5 more`. `Tab` or `→` leads to them. The columns each have a
frame or a line, and the one that the keys move in has the accent color. In the details, `↑`
`↓`, `PgUp` `PgDn`, `Home` `End` and the keys as in Vim scroll.
`Tab`, `←` or `Esc` leads back to the list. All other keys still act on the selected row, so `Enter`
connects from there too. Another row begins at the top again.

If the details are closed, `Tab` and `→` open them. In a narrow window they open in the middle, and
the keys do the same there, only `q` closes them. With the mouse, turn the wheel over them.

## Favorites

`F` marks a host, jump host, tunnel or snippet with a star, and takes the star away again.
Favorites stand at the top of their view, whatever it is sorted by, and snippets also when you
choose one to run. With selected hosts, `F` marks all of them, or none if they all have a star.

`f` shows only your favorites, and so does `favorite=yes` in the search. They are only yours
and never part of a shared list, but hosts and snippets from a list can have a star as well.

## Undo

`Ctrl+Z` takes the last change back at once, and again the one before it. `Ctrl+Y` makes it
again. This works for everything that you change in your SSH config, also in your own editor,
together with the tags, networks and stars of the hosts, and for tags, favorites, the archive,
your own snippets and your own networks. As after every change of the SSH config, ssc makes a
backup and asks `ssh` whether it can use the result.

- ssc remembers the last 100 changes until you quit. [Backups](ssh-config.md#restore-a-backup)
  of the SSH config stay, so `B` also brings back what you deleted earlier, but not the tags.
- If something else has changed a file since then, such as another window or an editor, ssc
  leaves the file alone and says so.
- In the view for lists, both keys work on the changes that you have not saved yet. ssc does not
  undo what is saved in a shared list, because others may use it already.
- Host keys and settings are left out.

## Search

The search looks at names, aliases and addresses, for tunnels also at the port and the
service, and for snippets at the description and the command. A row fits if it has all words that you type, in any order. Everything else needs
the name of its column, such as `tag=prod`. Otherwise, a search for a jump host would also
show every host behind it. The views for patterns, host keys and the check search all columns.

| Search | Finds |
| :--- | :--- |
| `web prod` | Rows with both words |
| `k8s*worker` | `*` stands for any text within a column, `?` for one character |
| `k8swor` | `k8s-app-worker-1`: the beginnings of words in a name, if nothing has the text itself |
| `/prod-[12]$` | A [regular expression](https://github.com/google/re2/wiki/Syntax) after a slash, for each column |
| `tag=prod host=web*` | Both, each only in its column, which can also be `host=/^web[12]` |

These names can stand before `=`, with everything from the table behind it. `tag=prod` also
finds `ENV::prod` and `production`. In a view without such a column, the text is searched as
it is.

| Name | Where |
| :--- | :--- |
| `host` | The name and the aliases, in every view except the check |
| `state` | Jump hosts, tunnels, networks, sockets and the results of a snippet |
| `address` | Hosts, jump hosts, import, export, shared lists and the archive |
| `jump` | Hosts, tunnels, import, export, shared lists and the archive, `jump=none` for a direct connection |
| `network` | Hosts |
| `favorite` | Hosts, jump hosts, tunnels and snippets, `yes` or `no` |
| `user`, `port` | Hosts, import, export and shared lists, also `user` of jump hosts and the archive, and `port` of tunnels |
| `tag` | Hosts, shared lists and the archive |
| `source` | Hosts, import, export, patterns, snippets, networks, host keys, the archive, the view for cleaning up and the check |
| `target` | Tunnels and sockets |

The view for host keys only finds what you typed and never guesses by the beginnings of
words, because `D` there can remove everything that a search has found.

Numbers in names count as numbers when ssc sorts them: `web2` comes before `web10`.

## Several hosts at once

`Space` selects the host under the cursor, and `a` all that search and filter show. From then
on, every host has a box that you can also click. `Enter` lists what can be done with the
selection.

To select from one host to another, select the first one with `Space`, go to the last one and
press `-`. `Space` still adds or removes single hosts beside that:

| Key | What it selects |
| :--- | :--- |
| `-` | Everything from the host that `Space` has selected last up to here. Further up or down, `-` makes the selection shorter or longer. If `Space` has taken a selection back, so does `-` |
| `Ctrl+Space` | The same, as in k9s, on Linux and macOS. The Windows console cannot tell it from `Ctrl` alone, and macOS may use it to switch the keyboard |
| `Shift+↑` `Shift+↓` | What you pass, also with `PgUp` `PgDn` `Home` `End`, unless your terminal scrolls with them |
| `Alt` and a click | Everything up to there. `Shift` and a click do so, too, but most terminals keep that to select text |

`-`, `Shift+↑` and `Shift+↓` do the same in menus with boxes, such as the filter or the hosts for
a new list.

All of this is the same in the import, the export, the archive, when you clean up, and for
[files](files.md).

These keys work at once with the selection:

| Key | What it does with all selected hosts |
| :--- | :--- |
| `M` | [Connect](#sessions-side-by-side) to all of them, side by side |
| `e` | Change the jump host, user, port, key file, [options](ssh-config.md#options), tags and the network |
| `F` | Mark them as [favorites](#favorites) |
| `t` | Give them a tag or take it away. The number says how many have it, and `Enter` gives it to the rest |
| `N` | Assign a network (VPN or LAN), none, or what the lists say |
| `D` | Delete them, with their tags |
| `x` | [Archive](cleanup.md#archive) them, with their tags |
| `p` | Check the connection |
| `z` | Copy [files](files.md) to all of them, or from them |
| `J` | Run a [snippet](snippets.md) and compare the results |

In the form, only the fields that you fill in are changed. `Backspace` in an empty field
removes the value, so that your patterns provide it again. Options without fixed values,
such as `ConnectTimeout`, are already there if all hosts have the same, so that you can change one of them. A field in which the hosts differ is
locked, so that you do not overwrite by accident what only some of them have. Before anything is saved, ssc shows
all changes. Either all of them are made, with one backup, or none.

Hosts that search or filter hide stay as they are, even if they are selected: ssc says how
many. The question also names the hosts that ssc has to leave out, such as those from a shared
list. Tags work for them, too. `Esc` clears first the
search and then the selection.

## Sessions side by side

`M` connects to all selected hosts at once, each in a pane of its own, and ssc stays open.
Without a selection, it does so for the host under the cursor. ssc has no terminal of its own
for that. By itself, it uses the program that it runs in:

| ssc runs in | The sessions open in | Type on all hosts |
| :--- | :--- | :--- |
| tmux | A new window, with the name of the host above each pane | `setw synchronize-panes` at the prompt of tmux (`Ctrl+B`, then `:`) turns it on or off |
| Zellij | A new tab | `Ctrl+T`, then `S` |
| Windows Terminal | A new tab | "Toggle broadcast input to all panes" in the command palette, `Ctrl+Shift+P` |
| Windows, another terminal | A new window of Windows Terminal | as above |
| kitty | A new window | In one more field at the bottom, if you have chosen it. `Ctrl+Esc` closes the field |
| Any other terminal | tmux, or else Zellij, if it is installed. ssc comes back after the last session. Without both, a new window of kitty | as above |

- **Another program:** The question before the start also offers the other programs that work
  here, for example tmux in kitty. `Side by side` in the settings (`,`) sets the one that ssc
  always takes. Inside tmux or Zellij, ssc does not start the other one.
- **Arrangement:** In the settings (`,`), `Arrangement` puts the sessions into a grid, side by side
  in columns, or in rows below each other. A kitty older than 0.50 always uses columns with
  the field for all hosts, because it cannot keep the field low otherwise.
- **Nothing suitable:** Without any of these programs, ssc does not offer `M`.
- **Typing on all hosts is off at first,** because one wrong command would hit all of them.
  The question before the start can turn it on at once, except in Windows Terminal and in a Zellij
  that ssc starts itself. In tmux, `[SYNC]` beside the names shows that it is on.
- **Jump hosts first:** If a jump host with a shared login is not connected yet, ssc offers
  that before. So you type a one-time code once and not in every pane.
- **[Production systems](#production-systems)** are left out until you include them.
- **A failed connection** stays open with its message until you press `Enter`.
- **Limits:** ssc opens only as many sessions as fit into its window, with at least 20
  columns and 5 lines for each. For one command on many hosts, a [snippet](snippets.md) is the
  better choice: it also compares the results.
- In WSL, ssc uses tmux or Zellij, not the Windows Terminal around it.

![Three sessions side by side in tmux, with the same input on all hosts](images/side-by-side.png)

## Windows and messages

Menus and lists to choose from open at the bottom left, always in the same size. Forms,
questions and information open in the middle. Every question starts with `Cancel`, so
pressing `Enter` once too often changes nothing.

In a form, `?` explains the current field, all others and the keys:

![The help for the form of a host, with each field explained](images/form-help.png)

The number `(1/3)` beside the jump hosts and the tunnels says that one of three is open.
Messages appear behind the keys in the last line. They disappear after some seconds, errors after
twenty.

### ssc in several windows

You can open ssc as often as you like. If you add or change something in one window, the
others show it after about two seconds: hosts, tags, snippets, the archive, shared lists and
settings. This also works for changes with an editor. The cursor and the selection
stay on their hosts.

- A window with an open session reads everything again when the session ends.
- A window with an open menu or form waits until you close it.
- Sorting, search and filter belong to each window.

`r` reads the config again at once.

## Keyboards without Latin letters

The keys are the same in every language. On a keyboard without Latin letters, the place of
a key counts: `й` is `q` on a Russian one. In a search or a form, you get what you type.
Latin letters always count as typed, also on QWERTZ and AZERTY.

ssc knows the standard layouts for Arabic, Armenian, Belarusian, Bulgarian, Devanagari,
Georgian, Greek, Hebrew, Kazakh, Korean, Macedonian, Persian, Russian, Serbian, Thai and
Ukrainian. If a letter has different places, as in Russian and Serbian, the language of
your system decides, or `keyboard: sr` in the [settings](settings.md#settings-file).

- **Any other layout,** such as a phonetic one, works in terminals with the
  [keyboard protocol of kitty](https://sw.kovidgoyal.net/kitty/keyboard-protocol/), which
  tell the place of a key, and on Windows. If the language of your system does not say
  that you have such a keyboard, ssc learns it from the first letter, and that one may
  still count as another key.
- **A few keys** do not work in other terminals: some layouts type a sign such as `/`
  instead of a letter, and in Georgian, Arabic and Thai not every key has a capital.
- **Input methods** for Chinese, Japanese and Korean have to be in the mode for letters.
  Wide letters count as normal ones, and in Korean a letter alone also works.

## Clipboard

`y` asks your terminal to copy, and also uses `pbcopy`, `clip`, `wl-copy`, `xclip` or
`xsel` if ssc runs on your own computer. Over `ssh`, only the terminal can reach your
clipboard. Not every terminal does that, and `tmux` needs `set -g set-clipboard on`.

## Zellij and tmux

`ssc` works in a pane of Zellij with all keys and the mouse. Zellij keeps some keys with
`Ctrl` for itself, such as `Ctrl+P` and `Ctrl+N`. Use `↑` and `↓` instead, or lock Zellij
with `Ctrl+G`. It also keeps `Ctrl+S`: save a form with its button `Save`.

You can also run Zellij or tmux on a server. Detach there, and the next session finds
everything as you left it.

## Completion

`ssc completion` prints what your shell needs to complete commands, options and, after
`ssc ssh`, all hosts of your SSH config with their aliases.
The Linux packages already bring it for Bash, Zsh and Fish.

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

## Hosts for scripts

`ssc list --format json` prints an array with `name`, `aliases`, `address`, `user`, `port`,
`jump`, `tags`, `file` and `line` of each host. A host that `ssh` cannot use also has an
`error`. `--format yaml` prints the same as YAML. This is no
[shared list](lists.md): it has values that ssh worked out for you, such as your user.
The export in the interface writes a list. For example, to pick a host with `fzf`:

```bash
ssc ssh "$(ssc list --format json | jq -r '.[].name' | fzf)"
```

## Messages

`0` shows what needs your attention, like the problems in an editor. The title counts the
errors, warnings and infos, for example `✗1 !2 i1`, and is not there without any. `Enter`
does something about each of them:

| Kind | Example | `Enter` |
| :--- | :--- | :--- |
| Error | A pattern that `ssh` never matches, a jump host that leads back to itself | Corrects it, or opens the file in your editor if ssc cannot do that |
| Warning | Names that stand in two entries, outdated SSH files of shared lists | The same, or updates the files |
| Info | A new version of a shared list or of ssc, a list that could not be fetched, hosts to [clean up](cleanup.md), a host whose [network](lists.md#which-network-a-host-needs) is not clear | Shows them or what changes, logs in, or offers the networks |

## Programs on this computer

`!` starts a program of your own with the values of the selected host, for example an editor that
works on files over `ssh`. `n`, `e` and `D` create, change and delete commands there, and behind
each one you see what will run. They are in your [settings](settings.md#settings-file):

```yaml
commands:
  - name: VS Code
    run: code --remote ssh-remote+{{name}} /
  - name: mosh
    run: mosh {{name}}
    terminal: true          # it has no window, ssc waits for its end
```

| | Becomes |
| :--- | :--- |
| `{{name}}` | The name of the host in your SSH config |
| `{{address}}`, `{{user}}`, `{{port}}` | What `ssh` uses for the host |
| `{{jump}}` | Its jump host, as in `ProxyJump` |

- **Take `{{name}}`** for everything that uses `ssh`. Then the jump host and all other settings of
  the host apply. With `{{address}}`, a program knows nothing of the jump host.
- **No shell** runs the command: quotes keep words together, but there are no variables, pipes or
  `&&`. For more, start a script of your own.
- **Names can come from a shared list.** So a value is always one argument and never an option. On
  Windows, ssc refuses values with characters such as `&` or `%`, which a batch file would run.
- **Shared lists cannot have commands** for your computer, and ssc starts none by itself.
- A program beside ssc has nowhere to write messages. If it does not start, try it in the terminal.

## Tags

A tag is plain (`important`), grouped (`SVC:web`) or scoped (`ENV::prod`). A host can
have several tags of a group, but only one value of a scoped group. Both look the same in the
details of a host. You see the colons where you type or change a tag.

`t` changes the tags of a host, and its form has a field for them. It shows the first tags and the
number of the others, and all of them while you are in it. ssc suggests values for `ENV::` and `SVC:`, and all tags that you already use.
The tags of a group stay together, your own values after the suggested ones, and tags without a group come last. If you
write a group in another way than in your other tags, such as `Env::WAN` next to `ENV::LAN`, ssc points it out. It
never sets a tag by itself.

A pattern can have tags, too: `t` in the view for patterns, or the field in its form. Every host that the pattern applies to
has them, also new ones and those from shared lists, and search, filter and `ssc list --json` find
them. What the host or its list says wins, and then the first pattern in the SSH config: with
`ENV::prod` on `*.example.com` and `ENV::test` on `web01.example.com`, only `web01` is a test host.
The tags belong to the text of the pattern. If you change it in your editor and not in ssc, you have
to set them again.

To have ssc suggest other tags, list them in the
[settings](settings.md#settings-file):

```yaml
suggested_tags: ["ENV::prod", "ENV::dev", "SVC:web", "important"]
```

Their order is also that of the groups and values in menus and in the filter.

### The view for tags

`8` shows all tags that are in use, and beside the selected one its hosts. Below it stands who has
set it: you, a pattern, or a shared list.

![All tags, and beside ENV::prod its hosts](images/tags.png)

- **`e` renames** the tag for all hosts, patterns and archived hosts at once. ssc asks first if the
  new name exists already, or if it excludes another tag. `suggested_tags` follow, and a new name for
  one of the `production_tags` becomes one as well.
- **`D` deletes** the tag everywhere. The hosts stay.
- **`t` gives** it to hosts and patterns: `Space` selects, `s` searches, and `Enter` saves everything
  at once. A tag next to a name is the one that the new one replaces.
- **`n` creates** a tag and asks which hosts get it. A tag without any host or pattern does not exist.

Your tags are the same for every SSH config on this computer, so a change also reaches hosts that
the current one does not have. Tags from a shared list [change only there](lists.md#create-and-edit).
`Ctrl+Z` takes everything back.

### Production systems

One production system among many selected hosts is easily overlooked. So hosts with the tag
`ENV::prod` are left out at first when you run a [snippet](snippets.md), connect with `M` or copy
[files](files.md) to several hosts. The question names them, and a box includes them: `Space` on
`Include 2 production systems`.

It does not matter whether the tag is from you, from a pattern or from a shared list. If you have
chosen only one host, the question just says that it is a production system. Connecting to one host
and copying from hosts work as always.

Other tags go into the [settings](settings.md#settings-file). An empty list, `[]`, turns this off:

```yaml
production_tags: ["ENV::prod", "ENV::staging", "critical"]
```

## Last connected and activity

ssc shows when you last connected to each host, and `o` sorts by it. The details of a host
also have its **activity**: the connections of the last year under all of its names, and
bars that show when they were.

![Details of a host with its activity as bars](images/activity.png)

- **The period grows** with the time since the first connection that ssc knows, up to a
  year. A bar is one day at first and about a week in a full year. The highest one is the
  most connections in that time, so compare hosts by their numbers.
- **Dots** are the time before ssc has counted. A gap is time without any connection.
- **Little room** makes the bars lower. A small window only shows the last connection.
- **A new name** for a host in ssc keeps its connections and the saved results of snippets.

It only knows connections through ssc, and nobody else sees them: they are never part of a
shared list. To count connections that you start yourself as well, let `ssc ssh` take the place of `ssh`:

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
Windows, `ssc ssh` also uses the login to the jump host that ssc keeps open, for hosts
behind it and for the jump host itself.

The names and times are in [a file of their own](settings.md#files). Delete it whenever you like.
