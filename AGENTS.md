# Kintsugi

A Go TUI that downloads genuine Windows ISOs (LTSC/LTSB) and slipstreams the latest updates
before installation, eliminating hours of post-install Windows Update.

**Status: seven serviced ISOs built; four installed and working, three of them on physical
hardware.** The pipeline is proven end to end on both patch strategies. What remains before a
release is mostly code rather than servicing runs — see *Where this stands* below.

The full design and the reasoning behind every decision live in [docs/DESIGN.md](docs/DESIGN.md)
— read the relevant section before implementing an area. Machine setup is in
[docs/SETUP.md](docs/SETUP.md), and how changes are made and reviewed in
[CONTRIBUTING.md](CONTRIBUTING.md). This file holds only the operational rules, for people and
coding agents alike; `CLAUDE.md` imports it so Claude Code reads the same text.

## Where this stands

**Proven.** Both patch strategies: `combined` on LTSC 2021 and LTSC 2024, `separate` on LTSB
2016 — the latter from July 2016 RTM media to August 2026, a ten-year jump, with zero
occurrences of any documented error code. Three discs installed and reported working: LTSC 2021
on a physical laptop, LTSC 2024 Non-IoT in VMware, and LTSB 2016 with registry tuning and
`$OEM$` runtimes on a physical machine. LTSB 2015 x86 (Spanish) on a 2 GB Celeron netbook with
a spinning disk, using the `lowmem-hdd` profile: its cumulative update cannot be applied offline
(the 10240 servicing stack aims `SSShim.dll` at the host's System32), so it is staged as
`first_boot` and installed by `SetupComplete` — 55 minutes there, ~666 MB idle afterwards. An
x64 Spanish build for 4 GB machines is the natural next disc of that line (DESIGN.md, "LTSB 2015
cannot take its cumulative update offline").

**Not proven.** The LTSC 2024 **IoT** disc has never been booted. It matters more than the
others: it is the SKU this project recommends, the one rule 12 exists for, and the only built
medium carrying no `ei.cfg` — so whether Setup asks for a product key is still unknown.

**Stale, and the generator cannot refresh it yet.** The catalog carries August 2026's
cumulative updates. Checked 2026-12-14: release health lists only the newest row per version,
and for 19044 and 17763 that row is now `2026-12 OOB`, published two days after December's
Patch Tuesday. The generator selects only `B` releases (DESIGN.md: "Only `B` may be selected"),
so with the `B` row gone from the table it resolves nothing, and its message wrongly calls the
OOB a preview. Whether an out-of-band cumulative update may be shipped, or the `B` has to be
found elsewhere, is a design decision still to make. LTSB 2016 is frozen at end of support
but still points at August 2026; its final update (October 2026) has to be resolved by hand,
since 14393 has left the table. When `-write` works again, note that round-tripping reorders
the file, so the lines that matter are easy to lose in a large cosmetic diff.

**Blocked on inspection.** Six of nine discs have no measured `contents`, so `IndexFor` refuses
to service them — correctly. That is what stands between LTSC 2019 and being buildable.

**Next, in the order that unblocks most.** The TUI is the largest remaining piece and needs
nothing but Go. The preflight now has three concrete things to say: the ~25 GB disk peak, a
warning when a run starts near Patch Tuesday, and a time estimate drawn from the edition rather
than a constant — servicing cost tracks the age of the media, not the size of the download.

## Stack

Go + Bubble Tea + Lip Gloss. Goal: a single executable with no runtime dependencies.

## Scope

MVP targets **only** Windows 10 LTSB 2016 (14393), LTSC 2019 (17763), LTSC 2021 (19044) and
Windows 11 LTSC 2024 (26100). Consumer editions, legacy Windows, and USB creation are
explicitly out — see DESIGN.md §3 and §13.

## Rules that are not broken

These follow from decisions already made and verified. If something seems to require breaking
one, the approach is wrong, not the rule.

1. **Patch order: SSU → LCU → .NET.** Reversing it corrupts the WIM index.
2. **`PatchStrategy` decides, not strings.** Build 19041+ uses a combined SSU+LCU package;
   earlier builds require separate files. Never compare edition names.
3. **Three WIMs get patched, not one:** `install.wim`, `boot.wim` and `winre.wim`. The last is
   **nested inside `install.wim`** → mount within a mount.
4. **Unmount in reverse mount order** (`winre.wim` before `install.wim`). The Signal Guard
   must honor this when aborting too.
5. **Nothing writes to stdout/stderr while the TUI runs.** Bubble Tea owns the terminal; one
   stray `fmt.Println` corrupts the render. All logging goes to files.
6. **Always invoke `dism.exe` with `/English`.** Without it the output is localized and the
   decimal separator changes (`75,0%`), breaking the progress parser.
7. **The exit code is the truth, not stdout.** Never infer success from having read "100%".
   Two documented exceptions, and only these two: `0x8007007e` when adding a combined CU to
   WinRE/WinPE (known issue, ignore) and `0x800F0806` during main-OS cleanup (warn, continue).
   Neither has ever actually been observed — both are implemented from documentation.
8. **Always verify hashes** — ISO and update packages alike. Additionally, verify each
   `.msu`'s Authenticode signature (`WinVerifyTrust`) before injecting it.
9. **Users never scrape.** Update Catalog scraping runs in maintainer-side CI and produces
   `catalog.json`; the TUI only consumes that index.
10. **No UPX or packers** when building. They trigger antivirus heuristics.
11. **`0x800F0823` is retried, not tolerated** — a different thing. A combined SSU+LCU installs
    its servicing-stack half, then needs it to install the rest; DISM says "Try the command
    again" and the second attempt works. Retry exactly once — a third attempt means something
    else is wrong. **It is a property of the combined strategy, not of media age.** Measured:
    four times out of four on LTSC 2021 (combined), zero across two runs on LTSC 2024
    (combined, newer media) — and zero on LTSB 2016, whose July 2016 RTM media was patched to
    August 2026, twice the gap that made LTSC 2021 fire every time. That run used the separate
    strategy, where the servicing stack is its own package applied first, so the chicken-and-egg
    never arises. Media age was a confound. Its absence is still not evidence the handling is
    unnecessary on combined editions.
12. **The install.wim index comes from the catalog, never from a default.** An ISO holds
    several editions as real WIM indices. On the LTSC 2024 IoT disc **index 1 is Non-IoT** —
    servicing it hands someone Enterprise LTSC when they asked for IoT, which looks correct
    and loses five years of support. `Image.IndexFor(sku)` resolves it and **errors on an
    uninspected image** rather than guessing. Compare `EditionID` (`IoTEnterpriseS`), never
    the display name.

## Known traps

- **DISM progress: measured, not assumed.** Under a pipe each update is a leading CR, then the
  bar, then CRLF. A default `bufio.Scanner` does NOT block, contrary to an earlier claim in
  this file; we still split on both CR and LF as cheap insurance. Percentages carry one
  decimal: `(\d{1,3}(?:[.,]\d)?)%`. Errors appear as `Error: 2` (decimal) as well as hex, so
  accept both. Fixtures in `pkg/dism/testdata` are the specification — re-derive nothing. (§20)
- **`/ResetBase` is per-image, not global:** `/StartComponentCleanup` alone on `install.wim`;
  `/StartComponentCleanup /ResetBase /Defer` on `winre.wim` and `boot.wim`. Size reduction on
  the main OS comes from `Export-WindowsImage`, which is a required step. (§8)
- **Setup DU is not a DISM package** — it is expanded onto the media with `expand.exe -F:*`
  into `\sources`. Only SafeOS DU uses `Add-WindowsPackage`, into `winre.wim`. (§8)
- **`setup.exe` / `setuphost.exe` must be copied from the serviced `boot.wim` into `\sources`**
  before rebuilding the ISO, or Windows Setup fails at install time. Same for the boot manager
  files. (§8)
- **The 28-step sequence is Microsoft's, not ours.** Follow
  `learn.microsoft.com/windows/deployment/update/media-dynamic-update`; do not re-derive it.
- **`oscdimg.exe`** ships only with the Windows ADK and is not redistributable (EULA gray
  area). Detect it on the system and guide installation; never bundle it. (§8)
- **Disk peak measured at ~25 GB** for one edition; validate in the preflight. (§9)
- **Committing is a stage, not a formality:** unmounting a serviced install.wim with `/Commit`
  took 34m49s against 2m17s to discard. A full run is ~2h34m for one edition. (§8)
- **The ISO grows ~20%** after slipstreaming years of updates, even after cleanup, export and
  dropping unused editions. Say so up front rather than letting users discover it. (§8)
- **Elevating from inside a packaged app does not reach the registry.** A process started by an
  MSIX-packaged host (the Claude desktop app is one) stays in its registry silo even through a
  UAC prompt: `reg load` fails with error 206, and DISM fails with 87 the first time it needs an
  image's registry, minutes into a run. Run builds from an ordinary elevated terminal or the
  scheduled task in docs/SETUP.md.

## Planned structure

```
cmd/kintsugi/          # TUI (main entry point)
cmd/kintsugi-cli/      # Headless mode (post-MVP)
cmd/kintsugi-catalog/  # catalog.json generator — maintainer-only, runs in CI
pkg/dism/              # DISM driver: mounts, injection, progress parser
pkg/downloader/        # HTTP, streams, SHA256, Authenticode verification
pkg/iso/               # Extraction and packaging (oscdimg + ADK detection)
ui/theme/              # Lip Gloss palette (lavender/purple)
ui/views/              # Bubble Tea screens
internal/              # State machine
```

The core stays decoupled from the TUI from day one — this is what enables headless mode
without a rewrite.

## Go style

The codebase tracks the modern idioms. Before committing Go changes, run:

```
go run golang.org/x/tools/go/analysis/passes/modernize/cmd/modernize@latest -fix ./...
```

It encodes the Go team's own direction on superseded patterns — `slices.Contains` over
manual searches, `for i := range n` over C-style loops, `slices.Backward` over reverse
indexing. It runs as a tool, never as a dependency, so `go.mod` stays empty. The analyzer is
conservative: also prefer `slices.ContainsFunc`, `slices.DeleteFunc` and `slices.SortFunc`
where they fit, which it will not flag. Re-run whenever the Go version in `go.mod` moves.

`staticcheck` runs in CI beside it, the same way, and a finding fails the build:

```
go run honnef.co/go/tools/cmd/staticcheck@latest ./...
```

## Schema changes

Adding a field to `catalog.json` means rebuilding every binary under `bin/`. The loader uses
`DisallowUnknownFields`, so an older binary refuses a newer catalog outright — correct
behaviour, and confusing when the failure surfaces as an unrelated tool reporting
`unknown field`. That refusal is the protection working, not a bug to loosen.

## Testing

Three levels (§21). The important part: the DISM parser is tested against **golden files**
captured from real output, with no VM, in CI. No release ships without the full 4-edition
matrix validated in snapshot VMs.

## Commits

One logical change per commit. The subject is an imperative sentence, capitalised, no trailing
period, under about 72 characters: *Install the LTSB 2015 cumulative update at first boot*. The
body, wrapped at 72, says why and what was observed, not a list of touched files — the history
is read as the project's lab notebook. A change that came from a measurement says what was
measured and on what.

**Nothing is written as measured unless it was.** DESIGN.md separates what was observed on real
media from what was read in documentation, and that separation is the project's main asset. A
claim of behaviour comes with the log, the command output or the install that showed it; a
claim from Microsoft's documentation says so. When unsure, write "untested".

Commit messages end with the body: no trailers.

## Language

**Everything ships in English** — code, comments, documentation, UI strings. Spanish
localization is a post-MVP feature (§13, item 9) and is implemented last, through the same
i18n mechanism as any other language. Do not write Spanish into the repo.
