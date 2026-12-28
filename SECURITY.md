# Security

Please do not open an issue for a vulnerability. Use
[**Security → Report a vulnerability**](https://github.com/NemesisRE/ssc/security/advisories/new)
instead, so that only the maintainer can read it.

Only the latest release gets fixes.

## What ssc does and does not do

- ssc starts the `ssh` that is installed on your system. Keys and
  passwords are handled by `ssh`, not by ssc.
- On Windows, `ssh` cannot share a login. There, ssc logs in to jump hosts itself and
  checks their host keys like `ssh`.
- ssc shows host keys and saves or replaces them only after a question. Shared lists
  contain none.
- ssc stores no passwords, passphrases or one-time codes.
- `ssc check` and the host list run `ssh -G`. That opens no connection, but like
  every `ssh` call it runs the commands in `Match exec` lines of your config.
- Text from config files is shown without control characters, so it cannot
  change your terminal.
