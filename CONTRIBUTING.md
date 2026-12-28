# Contributing

Issues and pull requests are welcome. Everything in this repository is in English,
except for the translations of the interface.

## Principles

1. **Plain `ssh` always works.** Whatever ssc writes is normal OpenSSH
   configuration. Uninstalling ssc must not break a connection.
2. **`ssh` decides.** ssc asks `ssh -G` for effective values and never
   reimplements OpenSSH's rules for them.
3. **One file.** ssc is a single static binary without cgo.
4. **Keyboard and mouse.** Every action works with both. Keys must be easy to
   type on a German keyboard, so no square brackets.
5. **No real data.** Use `example.com` and `192.0.2.0/24` in tests and examples.

## Set up

You need the Go version from `go.mod`, OpenSSH, and
[golangci-lint](https://golangci-lint.run) for linting.

```bash
go run ./cmd/ssc            # start it
go test ./...               # unit and end-to-end tests
golangci-lint run           # lint
golangci-lint fmt           # format
```

The end-to-end tests in `e2e/` drive ssc in a pseudo terminal, press keys, read the
screen and compare the result with what the plain `ssh` says. Most of them run on Linux,
macOS and Windows, with a small SSH server from `internal/sshtest`. Those that need a
real OpenSSH server do not run on Windows, and are skipped if `sshd` is not installed;
CI always runs them.

## Texts

Texts are written in English in the code and wrapped in `i18n.T`. Translations are
in `internal/i18n/locales`, one JSON file per language with the English text as the
key. To add a language, copy `de.json` to, for example, `fr.json` and translate the
values. A test finds missing and unused texts.

## Files

ssc's own files go to the folders from `internal/xdg`. Only the SSH config and its
backups are in `~/.ssh`.

## Pull requests

- One topic per pull request. Pull requests are squashed.
- The title becomes the commit and a line in the release notes. It follows
  [Conventional Commits](https://www.conventionalcommits.org): `feat:` for
  something new, `fix:` for a fix, `docs:`, `test:`, `ci:`, `refactor:`,
  `build:`, `chore:` for the rest. `!` marks a breaking change: `feat!: …`.
- A bug fix comes with a test that fails without it.

## Releases

Versions follow [Semantic Versioning](https://semver.org). The titles of the merged
pull requests decide the next one: `feat` and `!` raise the second number, everything
else the third. From 1.0 on, `!` raises the first number; change this in
`.github/release-drafter.yml` with that release.

After each merge, once CI is green on `main`:

- [Release Drafter](https://github.com/release-drafter/release-drafter) updates the
  **draft** of the next release and its notes.
- The prerelease `preview` gets new files for all platforms.

To release, open the draft on GitHub, read the notes and publish it. This creates
the tag. CI tests again, builds Linux, macOS and Windows for amd64 and arm64, and
adds the files a few minutes later. To see the files before others do, push the tag
of the draft first (`git tag v0.1.0 && git push origin v0.1.0`), and publish the
draft when the files are there.
