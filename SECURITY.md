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
gh attestation verify ssc_preview_linux_amd64.tar.gz --repo NemesisRE/ssc
```

This does not prove that the code is free of mistakes. `checksums.txt` only finds damaged
downloads: whoever can replace a file can replace the checksums too.

## What ssc does and does not do

- ssc starts the `ssh` that is installed on your system. Host keys, keys and
  passwords are handled by `ssh`, not by ssc.
- ssc stores no passwords, passphrases or one-time codes.
- `ssc check` and the host list run `ssh -G`. That opens no connection, but like
  every `ssh` call it runs the commands in `Match exec` lines of your config.
- Text from config files is shown without control characters, so it cannot
  change your terminal.
