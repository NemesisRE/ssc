# Files

`z` in the list of hosts shows the files of this computer and of the selected hosts side by
side, and copies them with `rsync`, over SFTP or with `scp`. Without a selection, it does so for
the host under the cursor. As everything in ssc, this uses your SSH config with its jump hosts.

It can also show a file of a host beside the list, and open it in your editor.

![This computer at the left, a host at the right, and below it which hosts have the folder](images/files.png)

## Find the way

| Key | |
| :--- | :--- |
| `Enter` | Open a folder, or [look into a file](#look-into-a-file) on a host. A file on this computer does nothing |
| `Backspace` | The folder above, as `Enter` on `..` |
| `Tab` | The other side |
| `←` `→` | The next column: this computer, the host, [the file](#look-into-a-file) |
| `s` | Search in the folder. A path that begins with `/` or `~` leads to this folder |
| `Space`, `a` | Select a file or folder, or all of them or none |
| `Q` | Show the files of another one of the hosts |
| `d` | Slide to the preview of a file, and back to this computer. ssc remembers it |
| `E`, `B` | [Edit](#edit-a-file) a file on a host, or go back to an older version |
| `#` | [`sudo`](#with-sudo) on or off |
| `r` | Read both folders again |
| `Esc` | Clear the search, then the selection, then back to the hosts |

The left side begins in the folder in which you have started ssc, the right one where a login
starts. With several hosts, the right side shows one of them. The dots below it say which of
the others have the same folder.

## Look into a file

`d`, or `Enter` on a file, puts the host at the left and the file under the cursor at the right:

![The folder of a host at the left, and the file under the cursor in colors at the right](images/files-preview.png)

- This computer, the host and the file are three columns beside each other, and the window slides
  over them: `→` on the host leads to the file, `←` on the host to this computer. `d` slides from
  everywhere. Folders, cursors and what is selected stay as they are.
- `Tab` or `→` goes into the file to scroll it, also sideways. `Esc` leads back to the list.
- `Q` shows the same file on another one of the hosts.
- The colors follow the name of the file and its first line. Settings without a known format get
  simple ones.
- ssc reads the first 256 KB of a file, and shows only text.
- In a window with less than 80 columns, `Tab` changes between the list and the file.

## Edit a file

`E` opens the file in your editor, from `VISUAL` or `EDITOR`, as for your SSH config. When you
close it, ssc shows what has changed, and saves only if you say so:

![The question before saving, with the changed lines](images/files-edit.png)

- **Somebody else was faster:** if the file has changed on the host in the meantime, ssc does not
  overwrite that. It shows the difference to the new version and asks again.
- **Not saved:** if you cancel, or the connection is lost, `E` goes on with your changes until ssc
  ends.
- **Backups:** before it saves, ssc keeps the old version on **this computer**, the last 10 of each
  file, in `~/.local/state/ssc/files`. On the host, some programs would also read a second file, for
  example in `/etc/cron.d`. `B` lists them, and `Enter` shows what would change back. Only you can
  read them, but they contain whatever was in the files, also passwords.
- The file keeps its owner, its rights and its links, because ssc writes into it. Programs that read it
  in this moment can therefore see half of it. If the disk is full, ssc writes the old text again.
- ssc does not check whether the new settings are valid, as `visudo` or `nginx -t` do.
- Files with more than 1 MB, or without text, cannot be edited here.

## With sudo

`#` makes you root on all selected hosts, to look into files, to edit them and to copy. The titles
then say `(sudo)`, and so does every question. `#` ends it again.

- If `sudo` wants a password, ssc asks for it once for all hosts. It goes only to `sudo`, over the SSH
  connection, and is never saved. ssc forgets it when you leave the files or press `#`.
- Nothing takes a detour over `/tmp`: ssc starts the SFTP server of the host with `sudo`.
- New files belong to root. A file that is there already keeps its owner.
- ssc then copies itself, without rsync and `scp`.
- It does not work if `sudo` asks for more than a password, such as a code, if it wants a
  terminal (`requiretty`), or if you may only start certain programs.

## Copy

`z` copies what is selected, or what is under the cursor, to the folder at the other side: from
the left to **all** hosts, from the right to this computer. The titles say `From` and `To`, and
the last line `upload` or `download`.

Nothing is copied without a question. Before it, ssc looks at all hosts and then shows which
files would be overwritten, which hosts are left out and why, and the command:

![The question before a copy, with the files that it overwrites](images/files-copy.png)

- **Missing folder:** hosts without the folder are left out, unless you let ssc create it.
- **Only what differs** in size or time is copied, unless you turn that off. Then `scp` copies
  everything again, until ssc ends.
- **Trial run:** shows for each host what is new and what would be replaced, before you decide. It
  changes nothing.
- **Download from several hosts:** each host gets a folder with its name, because all files
  would have the same names.

`Y` shows how far each host is, and `D` stops. One file on a host may then not be complete.

## How ssc copies

ssc decides for each host, and the question says so:

| With | When |
| :--- | :--- |
| `rsync` | It is on your computer and on the host. Of a large file, it only sends the parts that have changed |
| ssc itself, over SFTP | There is no rsync on one of the sides, for example on Windows, or the host has an older one than rsync 3. Also if there are links at the target: rsync would replace them by files, ssc writes to what they lead to |
| `scp` | The host has no SFTP, or you want to copy everything |

- On a Mac, ssc takes the rsync from Homebrew if it is installed, also if it is not in `PATH`, and
  otherwise the one that macOS brings along.
- rsync from 3.1 on and ssc itself say how far they are. `scp` and the rsync of macOS do not.
- Files keep their time, and their rights unless one of the sides is Windows.

## Good to know

- ssc never deletes files. Where you may not write, it says so before.
- `Ctrl+Z` cannot take a copy or a saved file back. For a saved file, there is `B`.
- **Jump hosts:** a jump host that needs a password or a code has to be connected first. The view
  offers that.
- **Hosts without SFTP,** such as some appliances: ssc cannot show their files. You can still
  upload, if you search for the path of the folder. `scp` then uses its old protocol, and nobody
  knows before what is overwritten.
- ssc counts at most 2000 files for the question. It copies all of them.
- Links are followed: what they lead to is copied.
