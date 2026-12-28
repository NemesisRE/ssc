# Security

Please do not open an issue for a vulnerability. Use
[**Security → Report a vulnerability**](https://github.com/NemesisRE/ssc/security/advisories/new)
instead, so that only the maintainer can read it.

Only the latest release gets fixes.

## What ssc does and does not do

- ssc starts the `ssh` that is installed on your system. Host keys, keys and
  passwords are handled by `ssh`, not by ssc.
- ssc stores no passwords, passphrases or one-time codes.
- `ssc check` and the host list run `ssh -G`. That opens no connection, but like
  every `ssh` call it runs the commands in `Match exec` lines of your config.
- Text from config files is shown without control characters, so it cannot
  change your terminal.
