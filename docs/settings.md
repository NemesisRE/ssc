# Settings

The keys and commands are in [Usage](usage.md).

## Settings file

ssc works without a settings file. Change a setting in ssc with `,` to create it, or
write it yourself:

```yaml
# ~/.config/ssc/config.yaml
language: de              # en, de or "" for the language of your system
theme: frames             # frames, p10k or plain
color_theme: one-dark-pro # see below
nerd_font: false          # icons, arrows and round ends
ansible_inventory: ""     # file or folder for the import
check_reachability: true  # check by itself which hosts answer
team_lists:               # the first one wins
  - name: infra
    git: https://git.example.com/infra/hosts.git
    path: hosts.yaml      # file in the repository, this is the default
  - name: ops
    ssh: bastion          # a host that your ssh knows
    path: /srv/ssc/hosts.yaml
  - name: lab
    file: ~/lab.yaml
```

A change made in ssc shows at once and keeps your comments. The first previews used a
`config.toml`. ssc turns it into `config.yaml` once and keeps it as `config.toml.old`.

- **Theme:** `frames` has boxes around each part. `p10k` looks like the
  [powerlevel10k](https://github.com/romkatv/powerlevel10k) prompt. `plain` has no
  decoration and shows the most rows.
- **Colors:** `one-dark-pro`, `catppuccin-mocha`, `dracula`, `gruvbox-dark`, `nord`,
  `tokyo-night` and `gruvbox-light`.
- **Icons:** ssc cannot find out which font your terminal uses. Turn `nerd_font` on if
  it is one from [Nerd Fonts](https://www.nerdfonts.com), version 3 or newer.

`SSC_LANG=en ssc` uses another language for a single call.

## Files

ssc follows the
[XDG Base Directory Specification](https://specifications.freedesktop.org/basedir-spec/latest/).
Only the SSH config stays where `ssh` expects it, in `~/.ssh`.

| What | Where | Default |
| :--- | :--- | :--- |
| Settings | `$XDG_CONFIG_HOME/ssc/config.yaml` | `~/.config`, on Windows `%APPDATA%` |
| Tags | `$XDG_DATA_HOME/ssc/tags.json` | `~/.local/share`, on Windows `%APPDATA%` |
| Team lists in use | `$XDG_DATA_HOME/ssc/team` | as above |
| Filter and sorting | `$XDG_STATE_HOME/ssc/state.json` | `~/.local/state`, on Windows `%LOCALAPPDATA%` |
| Last connections | `$XDG_STATE_HOME/ssc/connections.jsonl` | as above |
| Last checks of hosts | `$XDG_STATE_HOME/ssc/checks.json` | as above |
| Tunnel sockets | `$XDG_RUNTIME_DIR/ssc` | `$XDG_STATE_HOME`, then `~/.local/state` |
