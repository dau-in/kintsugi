## What changes, and why

<!-- One subject per pull request. Say what problem this solves; the diff already says what lines changed. -->

## Evidence

<!--
Required. What shows this works, as output rather than description:
- commands run and their output, or the relevant log excerpt
- for anything about DISM, Setup, updates or a disc: what it ran on (physical or VM,
  hardware, edition and build) and what was checked afterwards
- a claim taken from Microsoft's documentation: link the page, and say it was read, not observed
A pull request with this section empty is closed without review.
-->

## Checklist

- [ ] `gofmt`, `go vet`, `go test`, `modernize` and `staticcheck` pass locally (CONTRIBUTING.md)
- [ ] The change follows AGENTS.md, in particular the rules that are not broken
- [ ] Nothing is described as measured that was not measured
- [ ] Commit messages follow AGENTS.md: imperative subject, a body that says why, no trailers
- [ ] I can explain every line of this change
