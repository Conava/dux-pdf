# Contributing

Thanks for helping with Dux PDF. It is an early version, so expect things to change.

## Before you start

- Please open an issue before a big feature, a rewrite or a new screen, so we can agree on the approach first. Small fixes can go straight to a pull request.
- AI tools are welcome for writing code, but you own the result: test it by hand and understand what the change does.
- Issues, pull requests and comments are written by you, not by an AI.

## Development

```sh
git clone --recurse-submodules https://github.com/Conava/dux-pdf.git
cd dux-pdf
make run
```

`make run` opens the app straight from `quickshell/`, so changes to the interface show up live. It asks open windows of Dux PDF to close first. The tools you need are listed in the [README](README.md#development).

- `make check` runs the linters, the tests, the race detector and the build.
- `make headless SCENARIO=scripts/headless/NAME.sh` tests the real app in an invisible session and saves screenshots.
- `make fmt` formats the Go and QML code.

## Making a change

- Small, focused pull requests are preferred, but bigger improvements are welcome too.
- Run `make check` before you open a pull request, and try the change by hand. Describe how to test it, and add a screenshot if it is visible.
- Use the shared widgets from [dux-qml-common](https://github.com/duxlabs-dev/dux-qml-common), and take colors, sizes and spacing from the theme. A fix to a shared widget goes to that repository.
- Text in the interface is short, in sentence case, and doesn't address the user as "you". It goes through `I18n.tr()`.
- Go code builds without cgo, and new dependencies must not be GPL-3 or AGPL.
- If features, commands or shortcuts change, update the README and the [feature list](docs/FEATURES.md) in the same pull request.

## Commit messages

Commits follow [Conventional Commits](https://www.conventionalcommits.org): `kind(area): summary`. Keep the summary to one short phrase of about 50 characters. For example:

```
fix(forms): keep the cursor in the form after undo
```

- It should be clear what the commit did, even to someone who has never seen the code.
- Add a description only for something important, in a few plain sentences.
- A breaking change gets a `!` before the colon, and a `BREAKING CHANGE:` footer that explains it.

## Reporting bugs

Open an [issue](https://github.com/Conava/dux-pdf/issues) with what you did, what you expected and what happened. Add the output of `dpdf version`, your distribution and your compositor. If only one PDF is affected, a file that shows the problem helps a lot, but please don't attach anything private.
