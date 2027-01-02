# Settings

The keys and commands are in [Usage](usage.md).

## Settings file

ssc works without a settings file. Change a setting in ssc with `,` to create it, or
write it yourself:

```yaml
# ~/.config/ssc/config.yaml
language: de              # en, de or "" for the language of your system
theme: frames             # see Themes and colors
color_theme: one-dark-pro # see Themes and colors
nerd_font: false          # icons, arrows and round ends
keyboard: ""              # layout without Latin letters, see below
date_format: ""           # empty follows the language, see below
time_format: ""
ansible_inventory: ""     # file or folder for the import
kitten_ssh: false         # open sessions in kitty with "kitten ssh"
check_reachability: true  # check by itself which hosts answer
check_updates: true       # ask GitHub once a day for a new version
unused_after_days: 90     # when to suggest a host to clean up
snippet_timeout: 60       # seconds that a snippet may take on a host
keep_results: 7           # days to save the results of snippets, 0 for not at all
sessions_in: ""           # tmux, zellij, windows-terminal or kitty, empty decides by itself
sessions_layout: grid     # grid, columns or rows, how these sessions share the window
suggested_tags: ["ENV::prod", "ENV::dev", "SVC:web"]  # instead of those that ssc suggests
production_tags: ["ENV::prod"]  # hosts that need an extra yes, [] for none
commands:                 # programs for the key !
  - name: VS Code
    run: code --remote ssh-remote+{{name}} /
lists:                    # the first one wins
  - name: infra
    git: https://git.example.com/infra/hosts.git
    path: hosts.yaml      # file in the repository, this is the default
  - name: ops
    ssh: bastion          # a host that your ssh knows
    path: /srv/ssc/hosts.yaml
  - name: lab
    file: ~/lab.yaml
    tunnel_ports: {grafana: 13000}  # your own local port for a tunnel of the list
```

A change made in ssc shows at once and keeps your comments.

- **Theme, colors and icons:** [Themes and colors](themes.md) shows all of them.
- **Keyboard:** see [Keyboards without Latin letters](usage.md#keyboards-without-latin-letters).
- **Commands:** `commands` are [programs on this computer](usage.md#programs-on-this-computer).
- **Tags:** `suggested_tags` are [offered while you type](usage.md#tags), `production_tags` mark
  [production systems](usage.md#production-systems).
- **Cleaning up:** `unused_after_days` counts days [without an answer or a connection](cleanup.md).
- **Side by side:** `sessions_in` is the program for [several sessions at
  once](usage.md#sessions-side-by-side). If a computer does not have it, ssc decides by itself there.
- **kitty:** `kitten_ssh` opens sessions with [`kitten ssh`](connections.md#kitty).
- **Date and time:** ssc writes `2026-12-29 16:20` in English and `29.12.2026 16:20` in
  German. Your own formats use the letters of `strftime`: `%d`, `%e` (day without a zero),
  `%m`, `%y` and `%Y` in `date_format`, `%H`, `%I` (12 hours), `%M`, `%S` and `%p` (AM or PM)
  in `time_format`. The quotes are necessary: `date_format: "%m/%d/%Y"`.

`SSC_LANG=en ssc` uses another language for a single call.

## New versions

Once a day, ssc asks GitHub in the background whether there is a newer version. A
release only looks for newer releases, a preview for newer releases and previews. If
there is one, the [messages](usage.md#messages) say so, and `U` shows the versions and
their pages. ssc does not download or replace anything.

The request is the same for everybody: it does not contain your version, your hosts or
anything else about you, but GitHub sees your IP address as with any request. Without a
network nothing happens. `check_updates: false` turns it off, `U` then still asks. An ssc
that you have built yourself does not ask.

## Files

ssc follows the
[XDG Base Directory Specification](https://specifications.freedesktop.org/basedir-spec/latest/).
Only the SSH config stays where `ssh` expects it, in `~/.ssh`.

`ssc paths` prints all of them as they are on your system, with what is in them and whether
they exist yet. In ssc, `.` shows the same, and `Enter` copies a path.

| What | Where | Default |
| :--- | :--- | :--- |
| Settings | `$XDG_CONFIG_HOME/ssc/config.yaml` | `~/.config`, on Windows `%APPDATA%` |
| Tags | `$XDG_DATA_HOME/ssc/tags.json` | `~/.local/share`, on Windows `%APPDATA%` |
| [Archived hosts](cleanup.md#archive), and what stays | `$XDG_DATA_HOME/ssc/archive.yaml` | as above |
| Your own [snippets](snippets.md) | `$XDG_DATA_HOME/ssc/snippets.yaml` | as above |
| Your own [networks](lists.md#networks) and the hosts that need them | `$XDG_DATA_HOME/ssc/networks.yaml` | as above |
| [Favorites](usage.md#favorites) | `$XDG_DATA_HOME/ssc/favorites.json` | as above |
| Lists in use | `$XDG_DATA_HOME/ssc/lists` | as above |
| Sorting, details on or off | `$XDG_STATE_HOME/ssc/state.json` | `~/.local/state`, on Windows `%LOCALAPPDATA%` |
| [Results](snippets.md#results-of-a-host) of snippets | `$XDG_STATE_HOME/ssc/results` | as above |
| Connections | `$XDG_STATE_HOME/ssc/connections.jsonl` | as above |
| Last checks of hosts | `$XDG_STATE_HOME/ssc/checks.json` | as above |
| When hosts answered and when not | `$XDG_STATE_HOME/ssc/reachability.jsonl` | as above |
| Old versions of [files that you have edited on hosts](files.md#edit-a-file) | `$XDG_STATE_HOME/ssc/files` | as above |
| Known versions of ssc | `$XDG_STATE_HOME/ssc/releases.json` | as above |
| Open tunnels, on Windows also logins | `$XDG_RUNTIME_DIR/ssc` | `$XDG_STATE_HOME`, then `~/.local/state` |
