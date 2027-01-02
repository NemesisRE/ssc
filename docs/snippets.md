# Snippets

A snippet is a saved command that you run on one or many hosts, and you see at once which of
them answers differently. It is made for a quick look: which kernel runs, is a disk full, does a
service run. For changes, Ansible stays the better tool, because it knows what state a host
should have and can be run again.

![The view for snippets with a command in colors](images/snippets.png)

## Run a snippet

Select hosts with `Space` in the list of hosts, or just move to one, and press `J`. Then
choose the snippet, its command is beside it in colors. ssc shows the whole command, where it comes from and all hosts, and
starts only after `Run`:

![The question before a start, with the command, its origin and the hosts](images/snippet-run.png)

- **ssc never starts a snippet by itself**, and only one runs at a time.
- **Jump hosts:** a jump host that needs a password or a code has to be connected first. The
  question offers that, and names all hosts that are left out.
- **[Production systems](usage.md#production-systems)** among several hosts are left out until you
  include them in the question.
- **No questions while it runs:** what asks for a password fails instead of waiting, for example
  `sudo` without `-n`. So does a host whose key `ssh` does not know yet. `H`
  [compares it](connections.md#host-keys).

## Results

The view for results opens by itself, and `Y` shows it again, also while the snippet runs. Hosts with the same output and the same exit
code are one row, and those that failed come first. So one host that is different stands out
among fifty.

![Results with one group of equal hosts and one that differs](images/results.png)

- `Enter` shows the whole output of a row, and `D` stops a snippet that still runs.
- ssc keeps the first and the last 64 KiB of an output. It still compares all of it.
- Outputs have colors: JSON, XML and diffs as in an editor, all others by what stands in them,
  such as `failed`, numbers, paths and names of values. That only helps to read, and can be wrong.
- The details say when it started, and for a single host also how long it took.

### Results of a host

ssc keeps the results for seven days. So the details of a host end with what the last snippets
have answered there, and when. `Y` on a host lists all its results, also those from before the last
start of ssc:

![The saved results of a host](images/host-results.png)

![An output in colors](images/host-output.png)

- `Enter` shows the whole output, and `Y` leads on to the last run on all hosts. There, another
  `Y` lists the earlier runs.
- `D` deletes one result, all of a host or a run, or everything. That cannot be undone.

**An output can contain secrets.** ssc saves it as it was, in files that only you can read, in
[a folder of their own](settings.md#files). In the settings (`,`) or with
[`keep_results`](settings.md#settings-file) you choose another number of days, or that ssc saves
nothing. What is older is deleted at once, or when you start ssc the next time. ssc does not save
results of copied files.

## Create and share

`5` shows all snippets, your own and those of your lists. `n`, `e` and `D` create, edit and
delete them. In the form, `Ctrl+J` begins a new line of the command, in many terminals also
`Alt+Enter` or `Shift+Enter`. The colors only help to read. The shell of the host decides what a
command means.

![The form with the command and its preview in colors](images/snippet-form.png)

Your own snippets are in [a file of their own](settings.md#files). `L` writes one to a
[shared list](lists.md), where it looks the same:

```yaml
version: 1
snippets:
  - name: disk-full
    description: File systems with more than 90 %
    command: |
      df -P -x tmpfs | awk 'NR > 1 && $5 + 0 > 90 { print $6, $5 }'
```

A shared snippet is code of somebody else that runs with your login. Therefore:

- A new or changed one can be used only after you have seen the new version of the list. `V`
  there shows the **whole command**, and for a change also the old one.
- Characters that nobody can see, or that turn text around, are not allowed in a command. ssc
  and `ssc check-list` refuse the list and name the character.
- The question before each start names the list.

![The new version of a list with a changed and a new command](images/snippet-preview.png)

### Programs that are not found

A program can work after a login, and a snippet still ends with exit code 127. Many systems leave
`.bashrc` early if nobody sits at the shell, and only there the `PATH` gets entries such as those of
nvm. Then choose the interactive shell in the form, or write it into the list:

```yaml
  - name: node-processes
    command: pm2 status
    interactive: true
```

ssc runs the command with `"$SHELL" -ic` then, which also knows your aliases. What the file prints
before the command, such as a greeting, does not show up in the results. It must not start another
program, for example tmux. An older ssc refuses a list with `interactive`.

Do not write passwords into a snippet. Everybody who can read the list sees them, and on the
host other users may see them in the list of processes.

## Limits

| What | Limit |
| :--- | :--- |
| At the same time | 10 hosts, and 5 behind the same jump host, because `sshd` allows ten sessions in one connection by default |
| Time for each host | One minute, or what you choose in the settings (`,`) or as [`snippet_timeout`](settings.md#settings-file) |
| Length of a command | 8 KiB |
| Saved results | 8 MiB, then the oldest ones go. Of the outputs of one run, ssc saves 2 MiB, and leaves out the middle of long ones |

- **After the time limit or a stop,** ssc ends the connection. The command may go on running on
  the host. ssc cannot know that, and says so.
- **Exit code 255** can come from the command or from `ssh`. If ssc finds no sign of a lost
  connection, it shows the code and a hint.
- **Without a shared connection,** the greeting of a jump host can be part of the output.
- **Your login shell** on the host runs the command. A script for `bash` needs `bash -c '…'` if
  that is another shell.
- **The interactive shell** works with bash, zsh and fish, not with tcsh or on Windows hosts.
