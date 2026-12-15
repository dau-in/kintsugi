# Contributing

Kintsugi takes contributions from people and from coding agents alike, under the same rules.
Those rules are in [AGENTS.md](AGENTS.md); read it first. This file covers how a change gets
in.

## How a change gets in

Fork, branch, open a pull request against `main`. Every pull request needs CI green and a
review before it merges, and history is kept linear, so rebase onto `main` rather than merging
it in.

Keep a pull request to one subject. A catalog refresh, a parser fix and a documentation pass
are three pull requests, because each is reviewed against different evidence.

## What review looks for

CI decides whether a change is well formed: formatting, vet, tests, `modernize`, `staticcheck`,
and the commit messages. It cannot decide whether a change is right, and passing it is where
review starts, not where it ends. A pull request is closed without line-by-line review when:

- its **Evidence** section is empty, or describes what should happen instead of showing what
  did
- it touches more than its stated subject, or rewrites code it did not need to touch
- it adds code nothing calls, abstractions with one user, or comments that restate the line
  below them
- its author cannot answer a question about why a line is there

None of this is about how the change was written. Tools are fine; an unread change is not.

## Before you push

```
gofmt -l .
go vet ./...
go test ./...
go run golang.org/x/tools/go/analysis/passes/modernize/cmd/modernize@latest -fix ./...
go run honnef.co/go/tools/cmd/staticcheck@latest ./...
```

CI runs the same checks on Windows. `modernize` and `staticcheck` run as tools, never as
dependencies: `go.mod` stays empty.

## Commits

The history is the project's lab notebook, and it is written to be read later. AGENTS.md has
the style; in short: one logical change per commit, an imperative subject under about 72
characters, and a body that says why and what was observed.

## Evidence

**What a change claims, it shows.** This is the one rule that matters more than the others.

- A claim about how DISM, Setup or an update behaves comes with the output that showed it: the
  log excerpt, the exit code, the command. A claim from Microsoft's documentation links the
  page and says it was read, not observed.
- A disc reported as working says what it was installed on, physical or virtual, and what was
  checked afterwards (build number, the first-boot logs, whatever applies).
- A timing says the hardware it was measured on. Servicing cost depends on the media's age and
  the disk far more than on anything in the code.

DESIGN.md keeps observed and assumed apart, and marks corrections rather than deleting the claim
that turned out wrong. Contributions to it follow the same convention.

## What is especially welcome

- **Booting a disc nobody has booted.** The LTSC 2024 IoT disc has never been installed, and it
  is the edition the project recommends. Neither has an IoT LTSC 2021 disc been built.
- **Inspecting an image the catalog has not described.** An image without `contents` cannot be
  serviced (rule 12); recording what is inside one unblocks it.
- **The catalog refresh.** The generator cannot currently select a release when the newest row
  is out-of-band; AGENTS.md, *Where this stands*, has the detail. That needs a design decision
  first, so open an issue before a pull request.

## What will not be merged

- Removing components from an image, or anything that weakens what a user can verify: hashes,
  signatures, the catalog's host allowlist.
- Bundling `oscdimg.exe` or any other Microsoft binary.
- Activation of any kind, and anything that circumvents licensing or entitlement checks.
- Spanish or any other language in the repository before the i18n work (AGENTS.md, *Language*).

## Building and testing a disc

[docs/SETUP.md](docs/SETUP.md) has the machine and the order the tools run in. Servicing needs
Windows, an elevated session and the Windows ADK; working on the code needs only Go.
