# Files

`z` in the list of hosts shows the files of this computer and of the selected hosts side by
side, and copies them with `rsync`, over SFTP or with `scp`. Without a selection, it does so for
the host under the cursor. As everything in ssc, this uses your SSH config with its jump hosts.

![This computer at the left, a host at the right, and below it which hosts have the folder](images/files.png)

## Find the way

| Key | |
| :--- | :--- |
| `Enter` | Open a folder. On a file, it does nothing |
| `Backspace` | The folder above, as `Enter` on `..` |
| `Tab`, `←` `→` | The other side |
| `s` | Search in the folder. A path that begins with `/` or `~` leads to this folder |
| `Space`, `a` | Select a file or folder, or all of them or none |
| `Q` | Show the files of another one of the hosts |
| `r` | Read both folders again |
| `Esc` | Clear the search, then the selection, then back to the hosts |

The left side begins in the folder in which you have started ssc, the right one where a login
starts. With several hosts, the right side shows one of them. The dots below it say which of
the others have the same folder.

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

- ssc never deletes files, and does not know who you are on the host besides your login: there
  is no `sudo`. Where you may not write, it says so before.
- `Ctrl+Z` cannot take a copy back.
- **Jump hosts:** a jump host that needs a password or a code has to be connected first. The view
  offers that.
- **Hosts without SFTP,** such as some appliances: ssc cannot show their files. You can still
  upload, if you search for the path of the folder. `scp` then uses its old protocol, and nobody
  knows before what is overwritten.
- ssc counts at most 2000 files for the question. It copies all of them.
- Links are followed: what they lead to is copied.
