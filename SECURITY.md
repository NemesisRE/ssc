# Security

Please do not open an issue for a vulnerability. Use
[**Security → Report a vulnerability**](https://github.com/NemesisRE/ssc/security/advisories/new)
instead, so that only the maintainer can read it.

Only the latest release gets fixes.

## Check a download

GitHub signs where every file of a release and of the preview comes from. With the
[GitHub CLI](https://cli.github.com), you can check that this repository has built your
file and that nobody has changed it since:

```bash
gh attestation verify ssc_1.0.0_linux_amd64.tar.gz --repo NemesisRE/ssc
```

This does not prove that the code is free of mistakes. `checksums.txt` only finds damaged
downloads: whoever can replace a file can replace the checksums too.

## What ssc does and does not do

- ssc starts the `ssh` that is installed on your system. Keys and
  passwords are handled by `ssh`, not by ssc.
- On Windows, `ssh` cannot share a login. There, ssc logs in to jump hosts itself and
  checks their host keys like `ssh`.
- ssc shows host keys and saves or replaces them only after a question. Shared lists
  contain none.
- ssc stores no passwords, passphrases or one-time codes.
- ssc runs a [snippet](docs/snippets.md) only after a question that shows the whole command, its
  origin and the hosts. New commands of a shared list count only after you have seen them.
- ssc saves what snippets have [answered](docs/snippets.md#results-of-a-host) for seven days, in
  files that only you can read. An output can contain secrets. You can turn that off.
- `ssc check` and the host list run `ssh -G`. That opens no connection, but like
  every `ssh` call it runs the commands in `Match exec` lines of your config.
- Text from config files is shown without control characters, so it cannot
  change your terminal.
