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

## Interface

The interface has to feel the same everywhere. `internal/tui/standards_test.go` checks
most of these rules, also after every step of a test with random keys and clicks.

1. **Fixed places.** Menus and lists to choose from open at the bottom left, in one size
   that only a small window reduces. Forms, questions and information open in the middle.
   Only the menu of a right click opens at the mouse. At most two columns are beside each
   other, always in the same order: shared lists, the group, its entries, details. `←` `→`, or
   `h` `l`, go to the next one, `Tab` between the two, and the one that the keys move in has
   the accent color. `Shift` with `←` `→` scrolls
   sideways, with `↑` `↓` it selects rows that have boxes. Steps that belong
   together, such as those for a new list, all have one place and size in the middle.
2. **`Esc` goes exactly one step back** and never quits. `q` closes an open menu, a dropdown
   without text and the settings. If nothing is open, a second `q` right after the first
   one quits, or the answer to a question.
   The key that has opened a window or a view also closes it (`closeWindow`, `visit`), unless
   it is text there or has a use of its own, as `H` in its menu.
3. **One key, one meaning.** `n` creates, `e` edits, `D` deletes or disconnects, `d` shows
   details. `D` asks first, except for a tag and for changes of a list that are not saved
   yet. A new action gets a key without a meaning so far, and a line in `meanings` in the test. No function keys, `Del` or square brackets: small keyboards and Macs lack them.
   `Space` selects, and `Enter` goes on with everything that is selected. `-` and `Shift` with
   `↑` `↓` select several rows, in lists as well as in menus with boxes.
   In a menu without anything to select, `Space` may stand for one entry, as in `H`.
   Where several can be selected, each has a box (`toggle`), in the list of hosts from the
   first selection on, because most of the time only one host matters. Where only one is
   possible, each has `◉` or `○` (`choice`): in menus, forms and settings, also for `yes`
   and `no` and for tags of one group with `::`. What is selected has a filled mark and the
   accent color. Only the row with the cursor has a background. `●` and `○` in lists and
   details show a status.
4. **Questions look the same.** They start with `Cancel`, which is selected, then comes
   what the question is about.
5. **A form saves with `Ctrl+S` and with its button `Save`**, because Zellij keeps `Ctrl+S`.
   A field whose values ssc knows offers them in a dropdown (`▾`). If others are possible
   too, it is still a text field (`suggest`). Few short values stand next to each other.
   The many options of `ssh` share one field (`optionSet`), in groups: `Space` changes one with
   fixed values, any other has a line of its own, and the closed field says how many are set.
6. **`Enter` says what it does.** Keys are named only in the last line, which fits what is
   open. Menus repeat them only if they do not fit there.
7. **An example does not look like a value.** In an empty field it is pale and in italics,
   and `→` takes it over (`newExample`). A hint that only explains the field cannot be
   taken over (`newInput`).
   `?` explains every field of a form, with its `help`, its `note` or the text in `fieldHelp`.
   It stays text where somebody can mean it (`free`, `wild`).
8. **ssc remembers the view.** Sorting and details are as they were at the last start. A
   filter, a search or the selected shared list is not, because hidden hosts would look like
   missing ones. What is hidden is always visible beside the search.
9. **What waits for the user is a message** (`internal/tui/messages.go`), not a notice in a
   corner. Each one is an error, a warning or an info, and `Enter` does something about it.
10. **Details do not jump.** A line stays when its value is empty and shows `–`, a section
   without entries says `None`. Otherwise everything moves while the cursor goes through a
   list. What only a few rows have, such as a hint, comes last.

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
key. Tests find missing and unused texts, errors that are not translated, and English
words that are left on the screen.

To add a language, create its file with all texts and translate the empty values:

```bash
go run ./internal/i18n/translate fr   # writes internal/i18n/locales/fr.json
SSC_LANG=fr go run ./cmd/ssc          # try it, what is still empty shows up in English
go test ./internal/i18n/...           # says what is missing or does not fit
```

Name a language without its region or script, so that it is there for everybody who speaks
it: `de` is also used in Austria. Add one only where the texts have to differ, such as `pt-BR`
and `pt-PT`, or `zh-Hant` for traditional Chinese beside `zh`. ssc takes the file that fits
best, for example `zh-Hant` in Taiwan and Hong Kong.

The same command adds new texts to a file that exists already. It keeps every translation
and names those whose English text is not in the code any more.

- **Two texts are no normal ones:** `English` becomes the name of the language in that
  language, such as `Deutsch`, and `2006-01-02` the order of a date, such as `02.01.2006`.
- **Placeholders** such as `%s` stay. If the language needs another order, they get
  numbers: `%d of %s` becomes `%[2]s … %[1]d`.

For texts in the code:

- **Errors** that are created once use `i18n.Error`, all others `i18n.Tf`.
- **Numbers** that change the words around them use `i18n.Count`. A language with more
  than two forms has an object instead of the text, with the
  [categories of Unicode](https://cldr.unicode.org/index/cldr-spec/plural-rules):
  `{"one": "…", "few": "…", "many": "…", "other": "…"}`.
- **Keys** are the same letters in every language, only names such as `Space` are texts.
- **Dates and times** follow the language and the settings. Write them with `i18n.Date`,
  `i18n.Clock`, `i18n.DateTime` or `i18n.Exact`, never with a format of your own.
- **Not translated:** what `ssh`, `git` and the system say, comments that ssc writes into
  files, and the messages of its commits in shared lists.
- **Right to left:** ssc writes such texts in the order of reading and leaves the rest to
  the terminal. Nobody has checked how that looks in the columns.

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

## Labels

The title of a pull request also sets its label. Only pull requests from forks get it by
hand. Labels do not change the release notes.

| Label | Meaning |
| :--- | :--- |
| `enhancement`, `bug`, `documentation` | `feat:` and `perf:`, `fix:`, `docs:`, or the kind of an issue |
| `internal` | Nothing changes for users: `ci:`, `test:`, `build:`, `chore:`, `refactor:` |
| `dependencies` | Updates, `(deps)` in the title |
| `breaking change` | `!` in the title |
| `area: …` | The part of ssc that an issue is about |
| `os: …` | Happens only on this system |
| `needs info` | Waits for an answer of the person who has opened it |
| `upstream` | The cause is in OpenSSH, a terminal or a library |

## Releases

Versions follow [Semantic Versioning](https://semver.org). The titles of the merged
pull requests decide the next one: `!` raises the first number, `feat` the second, and
everything else the third.

A breaking change is one that stops something from working that people already have:
their settings, their shared lists, a command in a script, or the files that ssc has
written for `ssh`. A list with something new is refused by an older ssc, so a new field in
the format is a `feat`, and the notes say from which version on it works.

After each merge, once CI is green on `main`:

- [Release Drafter](https://github.com/release-drafter/release-drafter) updates the
  **draft** of the next release and its notes.
- The prerelease `preview` gets new files for all platforms.

To release, open the draft on GitHub, read the notes and publish it. This creates
the tag. CI tests again, builds Linux, macOS and Windows for amd64 and arm64, with
packages for Linux, and adds the files a few minutes later. To see the files before others do, push the tag
of the draft first (`git tag v1.1.0 && git push origin v1.1.0`), and publish the
draft when the files are there.
