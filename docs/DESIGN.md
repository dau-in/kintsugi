# Kintsugi — Design Document


**A stale binary refuses a newer catalog, and that is correct.** `DisallowUnknownFields` means
a tool built before a field existed rejects the catalog outright rather than ignoring what it
does not understand. This surfaced as `fetchimage` failing with `unknown field "recommended"`
immediately after that field was added — confusing for a moment, since the error names the
catalog while the fault is the binary.

Loosening the parser to skip unknown fields would trade a loud failure for a silent one: a tool
that ignores `recommended` would quietly stop honouring a preference the catalog expresses, and
nobody would find out. Rebuilding is the correct response, and it belongs in the release
checklist rather than in the parser.
> TUI tool to download genuine Windows ISOs (LTSC/LTSB first) and slipstream the latest
> updates before installing, eliminating hours of post-install Windows Update.

**Status: the servicing pipeline works end to end.** A real LTSC 2021 ISO has been
downloaded, verified, serviced and rebuilt into a bootable image (§8). What remains untested
is whether that image boots, which needs a VM.

This document records *decisions and their rationale* — the "why" behind the implementation,
kept so that reversing a decision later is a deliberate act rather than an accident.

---


#### Reporting was not enough, and what it can safely write is narrower than it looks

The generator found September's updates the day they shipped and named every changed field —
and then a human still had to resolve four KBs by hand, decode four pairs of digests and edit
the file. That is the task the tool exists to remove, so `-write` now emits a proposed catalog.

**It writes the servicing block and the cumulative update, and deliberately nothing else.** The
release-health table names the cumulative update and no other package. The servicing stack, the
two Dynamic Updates and the .NET update each have their own release cadence that this tool
cannot see, so refreshing them would mean guessing at KB numbers. Leaving them stale for a human
who can tell they are stale is the better failure. The output says so on every run rather than
letting the omission pass for completeness.

**One row is not one file, which the first live `-write` discovered by refusing.** Asked for
September's 26100 update it reported "KB5124008 resolved to 2 files, expected 1" and declined to
write. The two files were the cumulative update and the checkpoint KB5043080 — byte for byte the
one published in 2024, still travelling beside every 24H2 cumulative update. That explains why
staging both in one folder is what DISM wants, and it means **files[0] is the checkpoint**.
Selecting by position would have written a checkpoint into the `lcu` slot, which fails at
servicing time with `0x80070228`. Selection is now by the KB in the file's own name, in
`catgen.FileForKB`, with the real two-file response pinned as a test.

**Round-tripping reorders the file.** Go sorts map keys when marshalling, so `skus` comes back
as `iot, non-iot` rather than the hand-authored order, and struct field order replaces the
authored one. The values are identical — verified key by key — but the first `-write` produces a
large cosmetic diff, and a review that skims it will miss the four lines that matter.

**It refuses to emit a catalog the loader would reject**, running `Validate` before writing
rather than after. A generator that can produce an invalid catalog will, on the month nobody is
watching.
## 1. Identity

- **Name:** Kintsugi
- **Rationale:** the Japanese art of repairing broken pottery with gold. Maps onto taking a
  "broken"/outdated ISO and restoring it better than it was. Fits the project's broken-glass
  aesthetic.
- **Rejected names:**
  - AetherWIM / UmbraISO → tie the name to a specific technical format (WIM/ISO), which
    constrains it if scope grows.
  - Sable, Virel, Ashen, Liminal → fine but generic within the "ethereal English word" genre.
  - Umbral → strong runner-up, more direct and practical; dropped in favor of Kintsugi's
    narrative weight.

---

## 2. Primary goal

A modern, clean, aesthetic TUI that can:
- Download genuine Windows ISOs easily.
- Slipstream the latest available updates.
- Produce an updated, install-ready ISO.
- All from the terminal — no manual NTLite, no fragile scripts.

**Core motivation:** real time savings. Installing from an outdated ISO means hours of
Windows Update with multiple reboots, especially on older hardware (HDD/eMMC) — a
meaningful cost for anyone who reimages machines frequently.

---

## 3. Version scope — DECISION

**MVP: Windows 10 LTSC/LTSB (2016, 2019, 2021) and Windows 11 LTSC (2024 and later) only.**

Reasons:
- LTSC is widely used by the community (not just embedded scenarios) for gaming and general
  use — free of bloatware, Copilot, Widgets and aggressive telemetry, and compatible with
  massgrave.dev activation.
- A single fixed build for the whole lifecycle → it only receives security CUs that bump the
  revision; there is never a major build jump. This removes the complex feature-update↔CU
  matching logic that consumer channels require (21H2/22H2/23H2/24H2, each with its own CUs).
- Ships far fewer editions per image than consumer channels. **Measured, not assumed:** the
  LTSC 2021 install.wim carries two indices, Enterprise LTSC and Enterprise N LTSC — not one,
  as an earlier draft of this section claimed. That is still a great deal simpler than
  Home+Pro+Edu, but the multi-edition problem is not avoided outright. See §8.

**"Legacy" section (future phase, with disclaimer):**
- Windows 8.1, 8, 7, XP, older Server releases.
- **Correction to an earlier claim in this document:** it stated these "do not receive modern
  CUs (the monthly CU model started with Windows 10)". That is wrong. The Monthly Rollup
  model covers Windows 7 and 8.1 from October 2016, and both have a final rollup sitting in
  the catalog today — verified 2026-08:

  | Product | Final rollup | Frozen since |
  |---|---|---|
  | Windows 7 SP1 x64 | KB5022338 | January 2023 (end of ESU) |
  | Windows 8.1 x64 | KB5022352 | January 2023 (end of support) |

  So the LTSB 2015 argument applies here too: Windows Update can no longer serve these, which
  makes offline slipstreaming the only route to a patched install.
- **The real blockers are different, and they are why this stays post-MVP:**
  1. **SHA-2 prerequisite chain (Windows 7).** RTM/SP1 media only understands SHA-1 code
     signing; KB4474419 (SHA-2 support) and SSU KB4490628 must land before any 2019+ update.
     Structurally this is another checkpoint chain, which the `apply_order` model already
     expresses — this part is not the problem.
  2. **ESU gating (Windows 7), and it splits at January 2020.** Everything up to KB4534310
     (2020-01) is ordinary servicing with no gate — roughly four years of patches over the
     original SP1 media, obtainable with no special handling. The 2020-01 → 2023-01 rollups
     are Extended Security Updates, and Windows 7's gate is **in the package itself**, not
     only in the Windows Update service: without the ESU preparation packages and a valid MAK
     key, installation fails as "not applicable". Circumventing that is out of scope per §4.
     **Therefore, if Windows 7 support is ever built, target January 2020 as the ceiling.**
     It is clean, needs no bypass, and still delivers most of the value.
  3. **DISM host support matrix.** Servicing a 6.1/6.3 image from a Windows 11 host is
     outside Microsoft's supported combinations. This is the genuine engineering blocker and
     needs its own validation before committing to it.

**Every legacy release has a clean ceiling and a gated region above it.** Verified against the
live catalog, 2026-08:

| Product | Clean ceiling | Above it |
|---|---|---|
| Windows 7 SP1 | KB4534310, January 2020 | ESU rollups to January 2023, gated inside the package |
| Windows 8.1 | KB5022352, January 2023 | No 8.1 ESU exists at all; later fixes ship as Server 2012 R2 packages (KB5074978 in December 2025, KB5075970 in February 2026) and reach 8.1 only by cross-applying them with registry changes |

The 8.1 case is worth stating precisely because a search for "Windows 8.1" genuinely returns
nothing after January 2023, which makes the ceiling look absolute. It is not: 8.1 and Server
2012 R2 share the NT 6.3 codebase, so the server's ESU line keeps producing binaries that work
on 8.1. Reaching them requires convincing the machine it is entitled to updates it was not
sold, which is circumvention and out of scope per §4 — the same call already made for Windows
7's 2020-2023 rollups.


**Intent for legacy is "fully current", not "the clean ceiling" — but the question may be
technical rather than ethical.** The ESU bypass documented publicly targets a *running system*:
registry changes so Windows Update delivers updates the machine is not entitled to. That is
circumvention and stays out per §4.

Kintsugi does something different: it injects into an offline image with DISM. Whether
`Add-Package` performs the same entitlement check is **untested and cheap to find out** — the
packages download publicly, so mounting a Windows 7 image and applying KB5022338 either works
or reports "not applicable". If it works, the installed system is simply born patched and
there is nothing to circumvent; if it does not, the clean ceiling stands as the answer.

That test sits behind a larger one. Servicing a 6.1 image from a Windows 11 host is outside
Microsoft's supported combinations, and if that fails the ESU question never arises. Establish
the host matrix first.

**Revised, and it is a bigger obstacle than "untested".** Independent research makes the
expected behaviour concrete, and it is coherent with how CBS works: applicability is evaluated
when the package is added, and ESU entitlement is expressed as a prerequisite, so injecting an
ESU rollup into a clean offline image is expected to fail with `0x800f081e`
(`CBS_E_NOT_APPLICABLE`) rather than quietly succeed. Still cheap to confirm, but the prior
should be "it fails", not "unknown".

**The part that changes the calculation** is the practical remedy: servicing an NT 6.1 or 6.3
image reliably means running DISM from a matching-kernel environment — a Windows 7 or 8.1 VM,
or a WinPE built from that vintage. Not a newer host with older packages.

That turns legacy support from "add catalog entries" into "orchestrate a second operating
system to perform the servicing", which collides directly with the single-executable,
no-dependencies goal. It is not a feature on this roadmap; it is a different product.

**So legacy slipstreaming is out, not merely deferred** — unless someone later accepts that
cost deliberately. Download and hash verification for those releases remain viable and still
carry half the value, since they are the part users can otherwise get wrong.
**So the rule for legacy is uniform: target the clean ceiling.** Windows 7 to January 2020,
Windows 8.1 to January 2023. Both deliver most of the value — roughly four and six years of
patches respectively over the original media — with no bypass, no licensing question, and no
dependence on a technique that could stop working.
- Given (2) and (3), Legacy stays **download + hash verification only** in the near term —
  but as a scoping decision, not because slipstreaming is impossible.
- Complementary idea for Windows 7: link to **VxKex** (github.com/i486/VxKex — verify this is
  the correct repo, there was an impersonation incident) as an optional post-install
  recommendation, not integrated into the core. It is a runtime API compatibility layer, not
  a slipstreaming tool.

**Standard Windows 10/11 consumer (Home/Pro/Enterprise):** evaluate as a later phase once
the LTSC engine is mature and proven.

---

## 4. ISO sources

- massgrave.dev/genuine-installation-media (high priority — genuine + hashes)
- files.rg-adguard.net
- Microsoft Evaluation Center (official)
- UUP Dump (builds from scratch)
- Any other source verifiable by SHA256

**Non-negotiable rule:** always verify the hash before continuing the pipeline.

### Where base images come from — DECISION

Microsoft is not a usable source for these images, verified 2026-08:

- The **Windows 10 Enterprise evaluation download has been retired**. The page now redirects
  to a "move to Windows 11" blog post, so LTSC 2021, 2019, LTSB 2016 and 2015 have no
  Microsoft-hosted route at all.
- The **Windows 11 Enterprise LTSC 2024 evaluation still exists**, but behind a registration
  form that cannot be automated.

Telling users to go find the ISO themselves was considered and rejected: it destroys the
premise. Most people who would benefit from this tool do not know where to look, and sending
them out to search is exactly the friction the project exists to remove.

**Decision: the image is fetched from a mirror, and the hash is what makes that safe.**

This is the same trust model already proven for update packages. A mirror serving anything
other than the exact image Microsoft published fails verification and never reaches the
pipeline. The host stops being something to trust and becomes something to check, which is a
far easier property to obtain.

**Two asymmetries with update packages, both deliberate:**

1. **No host allowlist for images.** Packages must come from Microsoft hosts because that is
   both possible and meaningful. Images cannot, so pinning a host would only remove the
   ability to fall back. Verification moves entirely onto the hash.
2. **Sources is a list, not a single URL.** An archived item can be taken down. The catalog
   records the image's *identity* — Microsoft's own filename, exact size, hashes — and several
   places to get it. When one dies the user never notices.


**Accepting a user-supplied image — planned.** Downloading by default, with the option to point
at an ISO already on disk. This is not the same as the "bring your own ISO" idea rejected
earlier: that one *replaced* downloading and destroyed the premise, while this one is an
escape hatch for people who already have the file or whose connection makes a 5 GB download
impractical.

It also turns a convenience into a verification. A supplied image can be checked against the
catalog's hashes and identified exactly — "this is Windows 10 Enterprise LTSC 2021, en-us,
x64" — or reported as matching nothing known, which is itself worth telling the user before
they spend two hours servicing it.
**Hash corroboration is tracked explicitly.** A hash computed by whoever serves the bytes
proves only that you received what they store; it says nothing about whether that matches
Microsoft's release. Only an independent publisher of the same hash bridges that gap, so
`hash_corroborated` records which entries have it. Verified for LTSC 2021: archive.org's
computed SHA1 matches the SHA1 published by files.rg-adguard.net, `2fb2897373c4f71b06f449
0943b3d564b0f0fd6d`. The other four editions currently rest on a single publisher and should
be corroborated before release.

### A machine-readable source of Microsoft's own hashes

massgrave's verification page lists several places to find checksums, and one of them turns out
to be exactly what the `hash_corroborated` field needed: **`awuctl.github.io/mvs/`** publishes a
dump of Microsoft Visual Studio subscription download metadata as a gzipped SQLite database
(`mvs.sqlite.gz`, about 6 MB compressed). Its `files` table carries `name`, `sha1` and `sha2`
for Microsoft's own published images.

That is a second, independent publisher that can be queried rather than scraped, which is what
raising corroboration from one image to four took:

| Edition | Before | After |
|---|---|---|
| LTSC 2021 en-us | corroborated (rg-adguard) | corroborated by MVS as well — three sources |
| LTSC 2019 | single source | **corroborated**, SHA1 matches |
| LTSB 2016 | single source | **corroborated**, SHA1 matches |
| LTSB 2015 | single source | **corroborated**, SHA1 matches |

**It also resolved a name that looked suspicious.** The LTSB 2016 image is served as
`en_windows_10_enterprise_2016_ltsb_x64.iso`, without the `_dvd_9059483` suffix Microsoft's
naming carries — the sort of thing that reads as a repack. Its SHA1 matches Microsoft's entry
for `en_windows_10_enterprise_2016_ltsb_x64_dvd_9059483.iso` exactly, so the file is genuine
and only the name was changed by whoever archived it. Recorded as `microsoft_filename` so the
discrepancy is documented rather than rediscovered as alarming. The hash is the anchor, not
the name — this is that principle paying out.

**Six images gained a Microsoft-published SHA256 they did not have**, since archive.org computes
only SHA1 and MD5. These are stored as `sha256_unverified` rather than as `sha256`, deliberately:
massgrave documents that Microsoft has published *incorrect* SHA256 values — with a concrete
example — and promoting one to a verification input before checking it against real bytes would
mean rejecting a genuine image. The first download that satisfies the existing hashes is what
should promote it.

That caveat is worth keeping in view generally: **a hash being published by Microsoft does not
make it right.** It is the agreement between independent publishers that carries the weight,
which is what this field was for.

**The first promotion happened, and the mechanism worked.** LTSC 2024 non-IoT was downloaded in
full and hashed: SHA1 `ab341c71…`, which archive.org published, and SHA256
`157d8365…`, which came from Microsoft's MVS data — both match the bytes exactly. Two publishers
that never saw each other's number describing the same file correctly is what corroboration was
defined as, so the entry moved `sha256_unverified` into `sha256` and set `hash_corroborated`.

Worth noting what made this cheap: the image was already on disk because it had been serviced.
The promotion cost one minute of hashing, not a 5 GB download. Any image the project services is
an image it can promote for free, which suggests the release checklist should hash whatever media
a run touches rather than treating corroboration as separate work.

**A stronger check exists and should be used.** Kintsugi opens the image anyway, so after
extraction it can verify the Authenticode signature of `setup.exe` and `boot.wim`, and confirm
with DISM that `install.wim` reports the build and revision the catalog claims. Forging an
image that also passes those is a far higher bar than replacing a file on a mirror.

### Editions, SKUs, architectures and languages

An **edition** is a build and a servicing level. An **image** is one concrete disc of that
edition. They are separate in the catalog because they multiply differently: one cumulative
update serves every SKU, architecture and language of a build, so folding discs into editions
would duplicate the servicing data dozens of times over.

**Verified on a live machine, 2026-08:** Windows 10 IoT Enterprise LTSC 2021 (SKU
`IoTEnterpriseS`) reports build 19044.7663 having installed KB5120249 — the same update this
catalog lists for Enterprise LTSC 2021. **IoT and Enterprise share servicing entirely.** They
differ in support lifetime and activation, not in updates. That measurement also fixed a null:
KB5120249 produces revision 19044.7663.

**IoT Enterprise LTSC is not a niche variant to defer.** It carries a **ten-year** support
window against Enterprise LTSC's five — 2034 versus 2029 for the 2024 release — and it is the
SKU that supports digital-license activation, which is why a large share of the audience runs
it. It exists for LTSC 2021 and 2024 only; 2019, 2016 and 2015 are Enterprise-only.


#### An ISO is not one edition, and index 1 is a trap

The catalog said which disc to download and the orchestrator serviced index 1 of it. Both
halves were reasonable and the combination was wrong. Mounting all three discs on hand and
reading `install.wim` with DISM settles it — these are **real WIM indices, not virtual editions
selectable by key**:

| Disc | `ei.cfg` | Index 1 | Index 2 | Index 3 |
|---|---|---|---|---|
| LTSC 2021 Non-IoT en-us | `[Channel] volume`, `[VL] 1` | `EnterpriseS` | `EnterpriseSN` | — |
| LTSC 2024 Non-IoT en-us | `[Channel] volume`, `[VL] 1` | `EnterpriseS` | `EnterpriseSN` | — |
| LTSC 2024 **IoT** en-us | **absent** | `EnterpriseS` | `IoTEnterpriseS` | `IoTEnterpriseSK` |

**On the IoT disc, index 1 is Non-IoT.** A user who asks for IoT and gets index 1 receives
Windows 11 Enterprise LTSC: a system that installs, activates, updates and looks correct in
every respect, and whose support ends in 2029 instead of 2034. Nothing surfaces the mistake
until the disc is long gone. This is the worst shape a bug can take, and it was live.

So `Image.Contents` now records the measured layout and `IndexFor(sku)` resolves it.
**It returns an error rather than defaulting**, because an image nobody has opened has an
unknown layout and index 1 is exactly the guess that fails. Five of the eight images in the
catalog are still uninspected; they download fine and refuse to service, which is the correct
order of events.

**Compare `EditionID`, never `Name`.** DISM reports both; the names are prose Microsoft varies
between releases, while `EnterpriseS` / `IoTEnterpriseS` are what Windows itself uses. This is
rule 2 again — the strategy decides, not strings.

**Neither disc is a superset of the other**, which corrects an earlier assumption that the IoT
image covered everything for en-us. It carries Enterprise LTSC and both IoT variants but **not
Enterprise N LTSC**, which exists only on the Non-IoT disc. Both discs stay in the catalog.

**`IoTEnterpriseSK` is recorded and not offered.** IoT Enterprise Subscription LTSC sits at
index 3 and activates by subscription rather than by key, so handing it to someone who wanted
plain IoT would strand them. It carries no SKU in the catalog: listing it keeps the index
numbering honest against the disc, and leaving its SKU empty keeps it unselectable. Omitting it
entirely would have been worse — the numbering would silently disagree with the media.

**One open question for the boot test.** The Non-IoT discs carry an `ei.cfg` with `[Channel]
volume` and `[VL] 1`; the IoT disc has no `ei.cfg` at all, and none of the three pins an
`[EditionID]`. Whether Setup prompts for a product key on serviced IoT media is therefore
untested. It is Microsoft's own disc, so presumably not — but "presumably" is what the boot
test exists to replace, and if it does prompt, the fix is to write an `ei.cfg` when building
the output ISO.
**Architectures:** x64 and x86 for the Windows 10 editions; x64 only for Windows 11 LTSC 2024.

**Languages:** roughly 25-30 per edition. The catalog carries one entry per
(SKU, architecture, language) triple, which is why it must be generated rather than
hand-maintained — the full matrix runs to hundreds of images.

**Selection never guesses.** Handing someone an English disc when they asked for Spanish, or
x64 when they asked for x86, produces an install that is wrong in a way only discovered
afterwards. A missing combination is a question to ask, not something to substitute.


**A fourth disc, and the one that breaks the pattern.** LTSB 2016 was measured before servicing
it, and it looks nothing like the three above:

| Disc | `ei.cfg` | `pid.txt` | Indices |
|---|---|---|---|
| LTSC 2021 Non-IoT | `[Channel] volume`, `[VL] 1` | — | 2 |
| LTSC 2024 Non-IoT | `[Channel] volume`, `[VL] 1` | — | 2 |
| LTSC 2024 IoT | absent | — | 3 |
| **LTSB 2016** | **`[EditionID] EnterpriseS`** + `[Channel] Volume`, `[VL] 1` | **present** | **1** |

Three things follow.

**It is the first disc that pins an edition.** `[EditionID] EnterpriseS` means Setup shows no
picker at all, which is consistent with there being only one index to pick from.

**It carries a `pid.txt`**, holding the GVLK `DCPHK-NFMTC-H88MJ-PFHPY-QJ4BJ`. That contradicts
what this project had written — that `PID.txt` is a Windows 11 24H2 mechanism. The file has
shipped on Windows 10 media for a decade. What is new in 24H2 is using it to *select* an edition
out of a multi-edition image; on this disc `ei.cfg` names the edition and `pid.txt` only supplies
the key, so Setup installs one edition without asking and without prompting for a product key.
Corrected in EDITION-GUIDANCE.md.

**Its `ServicePack Build` is 0.** This is RTM media from July 2016, and the cumulative update
takes it to `.9418` — a ten-year gap, by far the widest this pipeline has attempted. Under rule
11 that predicts `0x800F0823`, except that rule describes a *combined* package installing its own
stack half. Here the stack is a separate package applied first, so the chicken-and-egg should
never arise. Whether the widest gap or the strategy dominates is the thing this run measures.

Microsoft's own SSU pages for 1607 state "There are no prerequisites for installing this update",
so the August 2026 stack applies directly to RTM with no chain of intermediates — which is what
made attempting a ten-year jump reasonable rather than reckless.
### Scope boundary: activation is a separate product, not a forbidden one

Kintsugi downloads genuine Microsoft binaries and applies them using Microsoft's documented
procedure. It does not handle activation or licensing. **This is a scope decision, not a
legal one**, and the distinction matters because an earlier draft of this section got it
wrong in both directions.

**What is not a licensing question at all:** obtaining update packages. Update Catalog
downloads are public and unauthenticated. The clearest proof is that **KB5120249 serves both
19044 (LTSC 2021, supported to 2027) and 19045 (22H2) — it is the same file we already
download.** Supporting consumer 22H2 is therefore a purely technical decision, gated on
multi-edition WIM handling and build↔CU matching (§13, item 1), with no licensing dimension
whatsoever.

**Why activation still stays out:** not risk — MAS is open source, has been on GitHub for
years, and is widely used. The reason is identity and maintenance. Activation is MAS's entire
purpose; it is the thing its users seek it out for and the thing it is best at. Reimplementing
it inside an ISO updater inherits an ongoing arms race that is not this project's, and the
user ends up on the better-tested tool anyway. A pointer costs nothing and preserves exactly
the same freedom of choice.

Third-party tools in that space are referenced the same way VxKex is: a pointer the user may
follow, never an integration.

**Note on relying on other projects as precedent:** MAS survives because Microsoft has not
pursued it, which is evidence about enforcement behaviour, not a grant of permission.
Tolerated is not the same as sanctioned. Kintsugi's posture is deliberately *less* exposed
than that, and it does not need to match it to serve the same users.

### What actually keeps this project distributable

Three properties, all already true of the design, and none of which should be traded away:

1. **No redistribution of Microsoft binaries.** Packages are fetched by the user directly from
   Microsoft's own CDN; Kintsugi ships URLs and hashes, never content. This is the strongest
   protection the project has.
2. **No circumvention bundled.** §4.
3. **No hosted ISOs.** Sources are linked, not mirrored.

Under those three, Kintsugi is an automation of a procedure Microsoft itself publishes (§8) —
the same category as any number of deployment tools that exist unremarkably.

---

## 5. Update sources

- Microsoft Update Catalog (primary)
- References for package ordering / logic:
  - Win_ISO_Patching_Scripts (adavak) — best current reference; study package order and error
    handling
  - WSUS Offline Update (classic)
  - UUP Dump (builds from scratch)

See §23 for how update discovery is actually resolved.

---

## 6. Visual style

- Background: black / very dark purple
- Accents: lavender / soft purple / violet
- Primary text: white / very light gray
- Secondary text: light lavender / pink-purple
- Highlights/selection: bright purple or lavender
- Progress bars: purple-to-lavender gradient
- Overall: dark, ethereal, cyber / broken glass, elegant

References: torlink (fluidity, clean panels, keybindings), READER/unixporn (large logo,
sidebar, clean tables, status bar). A color/aesthetic reference image was provided.

---

## 7. Tech stack — DECISION

**Go + Bubble Tea + Lip Gloss**

Evaluated comparison (Rust / Go / Python):

| Criterion | Go | Rust | Python |
|---|---|---|---|
| Single dependency-free executable | Native, no extra config | Possible, but on Windows/MSVC may link the VC++ runtime unless forcing a GNU/musl target | Poor fit: PyInstaller/Nuitka bundle the interpreter — heavy, slow startup, antivirus false positives |
| I/O-bound nature of the project (downloads + DISM subprocesses) | Goroutines + channels map directly onto the need | Capable, but pays ownership/lifetime complexity for no real benefit here | N/A |
| Gradients / progress bar aesthetics | Lip Gloss supports gradients nearly out of the box | Ratatui needs more manual work | N/A |
| Cross-compilation | Trivial (`GOOS`/`GOARCH`, no C toolchain) | Needs more setup when targeting Windows from another OS | N/A |
| Learning curve (author has no Go experience, but knows Rust/Python) | Notably gentler than Rust: no borrow checker, no lifetimes, GC | Already known → zero syntax friction | Already known |

**Technical honesty note:** two of the initial arguments for Rust (stream hashing without
re-reading the file, portable binary) are not Rust-exclusive — Go does both as well or
better. Go's real advantage here is the I/O-bound nature of the work + the explicit
"single executable" goal + Lip Gloss aesthetics.

---

## 8. Technical architecture

```
┌─────────────────────────────────────────────────────────────┐
│                    TUI Layer (Bubble Tea)                   │
│        Event Loop • Visual State • Theme Engine (HEX)       │
└──────────────────────────────┬──────────────────────────────┘
                               │ channels (Event/Progress)
┌──────────────────────────────▼──────────────────────────────┐
│                     Engine / Orchestrator                   │
│   State Machine: [Fetch] → [Verify] → [Mount] → [Patch] → [Repack]
└───────┬──────────────────────┬──────────────────────┬───────┘
        │                      │                      │
 ┌──────▼──────┐        ┌──────▼──────┐        ┌──────▼──────┐
 │ HTTP        │        │ DISM Driver │        │  ISO Engine │
 │ (downloads) │        │ (Subprocess)│        │  oscdimg    │
 └─────────────┘        └─────────────┘        └─────────────┘
```

Principles:
- **Core decoupled from the TUI** → enables a headless mode later.
- **Signal Guard:** Ctrl+C / panic interceptor. If aborted mid-injection, clean up
  automatically with `dism /Unmount-Wim /Discard` + `dism /Cleanup-Wim` so no orphaned mounts
  are left in `%TEMP%`.
- **Async DISM stdout parser:** extracts percentages and forwards them to the state manager
  to drive the gradient bars. DISM's real output shape is *not* what the first draft assumed
  — see §20.
- **Strict patch order (mandatory, not optional):** SSU → LCU → .NET Framework. Reversing it
  corrupts the WIM index.

**Critical detail — combined vs separate SSU/LCU (verified):** since February 2021
(KB4601382), Microsoft ships the SSU inside the LCU package itself for Windows 10 version
2004 and later. This directly affects our LTSC scope:
- **LTSC 2021 / LTSC 2024** (2004+ based): receive a combined SSU+LCU in a single `.msu`.
- **LTSC 2019 / LTSB 2016** (pre-2004): still require SSU and LCU as separate files, in that
  order.

The update parser **must detect automatically** which case applies based on the target build.
This is not optional — without it the pipeline would fail silently on 2016/2019.

**Checkpoint cumulative updates (verified against the live catalog):** starting with 24H2,
Microsoft ships LCUs as a *chain*, not a single package. The Update Catalog entry for a 24H2
CU offers **two `.msu` files**: the checkpoint baseline (KB5043080) and the actual monthly
LCU. The 24H2/25H2 servicing stack refuses any later CU unless that checkpoint is already
applied, so offline servicing must apply them in order:

```
KB5043080 (checkpoint)  →  KBxxxxxxx (monthly LCU)
```

This directly affects **LTSC 2024 (build 26100)** — the MVP's primary edition. Assuming one
`.msu` per CU would have failed there. If the checkpoint is already present in the image,
re-applying it is unnecessary (and skipped).

Consequence for the data model: package ordering must be **data-driven**, never inferred from
`PatchStrategy`. Every package carries an explicit `apply_order`; the orchestrator sorts and
applies. New chain shapes (further checkpoints, future baselines) then require no code change
— see §23.

**Real servicing scope — not just `install.wim` (gap corrected, verified):**
- `boot.wim` (Setup/installation environment) and `winre.wim` (recovery environment) must be
  patched too. Skipping them leaves them outdated and lets WinRE drift out of sync with the
  patched OS.
- `winre.wim` lives **nested inside `install.wim`** (Recovery folder) — patching it requires
  an additional mount-within-a-mount step; it is not just another loose file.
- The correct mechanism is **Dynamic Update** (not "safeguard holds", which are Windows
  Update-side blocks, not downloadable files): two downloadable families exist on Microsoft
  Update Catalog — **Setup DU** (installer binaries) and **SafeOS DU** (WinRE) — designed
  specifically for injection into offline media.

### Authoritative servicing sequence

Microsoft publishes the full, supported procedure — a 28-step ordered table plus reference
PowerShell — at [Update Windows installation media with Dynamic
Update](https://learn.microsoft.com/en-us/windows/deployment/update/media-dynamic-update).
**This is the specification the pipeline implements.** Do not reconstruct the order from
first principles; several steps are non-obvious and omitting them produces media that fails
at install time rather than at build time.

Points where the official sequence contradicts what this document originally assumed:

- **Cleanup differs per image, and `/ResetBase` is NOT used on `install.wim`.** Microsoft
  uses `/Cleanup-Image /StartComponentCleanup` alone on the main OS, and
  `/Cleanup-Image /StartComponentCleanup /ResetBase /Defer` on `winre.wim` and `boot.wim`.
  This resolves the open `/ResetBase`-on-26100 concern: the supported path never applies it
  to the main OS image in the first place. Size reduction on `install.wim` comes from
  `Export-WindowsImage` afterwards, not from ResetBase.
- **`Export-WindowsImage` is a required step, not an optimization.** Cleanup marks components;
  the export is what actually rewrites the WIM smaller.
- **Setup DU is not a DISM package.** It is expanded onto the media with
  `expand.exe <Setup_DU.cab> -F:* <media>\sources`. Only SafeOS DU goes through
  `Add-WindowsPackage`, and only into `winre.wim`.
- **The LCU is applied twice** to the main OS and to WinPE — once early (its servicing-stack
  half, steps 9/17) and once last (steps 13/23) — because it must land after any language or
  feature additions.
- **`setup.exe` and `setuphost.exe` must be copied out of the serviced `boot.wim` into
  `\sources` on the media.** Microsoft states plainly that if these binaries do not match,
  **Windows Setup will fail during installation**. `setuphost.exe` exists only on 26100+.
- **Boot manager files** (`bootmgfw.efi`, `bootmgr.efi`, `boot.stl`) must likewise be copied
  from the serviced `boot.wim` onto the media before rebuilding the ISO.
- **Two error codes must be tolerated, not treated as failure:**
  - `0x8007007e` when adding a combined CU to WinRE/WinPE — documented known issue, ignore.
  - `0x800F0806` (`CBS_E_PENDING`) during main-OS cleanup — warn and continue.
  This is a deliberate exception to the "exit code is the truth" rule (§20): the exception
  list is explicit and closed, not a general license to ignore failures.
- **Dynamic Update packages need not match the LCU's month.** Microsoft's guidance: if a
  SafeOS or Setup DU was not published for the same month, use the most recent published
  version of each. Verified in practice — as of 2026-08 there is a 2026-08 SafeOS DU
  (KB5121002) but the newest Setup DU is 2026-07 (KB5106084).
- **Checkpoint chains can be delegated to DISM.** Pointing `Add-WindowsPackage -PackagePath`
  at a *folder* containing the target CU and its checkpoints lets DISM resolve and install
  the chain. Only those packages may be in that folder.

### External dependency: oscdimg.exe (ADK)

Rebuilding a bootable BIOS+UEFI ISO requires `oscdimg.exe`, a Microsoft-owned tool
distributed only as part of the **Windows ADK** ("Deployment Tools" component). There is
genuine uncertainty about the legality of redistributing the loose binary inside Kintsugi —
several community projects (tiny11builder, WinUtil) avoid bundling it directly because of
this ADK EULA gray area.

**Recommended strategy:**
1. Look for `oscdimg.exe` in the ADK's default install paths on the user's system.
2. If absent, guide the user through the TUI to install the official ADK "Deployment Tools"
   component (never download the loose `.exe` from third parties).
3. Document the open-source `xorriso`/`mkisofs` alternative for hybrid BIOS+UEFI ISOs as a
   plan B — not a first-class MVP option, since it is not Microsoft's supported path and
   requires our own validation.

---



### The strongest case for this tool, right now

Windows 10 consumer support ended in October 2025. The support windows now look like this:

| Path | Updates until |
|---|---|
| Windows 10 Home / Pro (GAC) | ended October 2025 |
| Consumer ESU | October 2027 |
| Commercial ESU | October 2028 |
| Windows 10 Enterprise LTSC 2021 | January 2027 |
| **Windows 10 IoT Enterprise LTSC 2021** | **January 2032** |

Someone who wants to stay on Windows 10 legitimately, with security updates, for another five
years has exactly one answer: IoT Enterprise LTSC 2021. That audience is large and it is being
created right now by hardware that cannot run Windows 11.

**And that route needs precisely what this tool builds.** The IoT ISO exists only in English, so
the documented path is to take the Enterprise LTSC ISO in the user's language and switch edition.
The ISO is from 2021, so it carries five years of updates to install afterwards — unless it was
serviced first.

**The in-place upgrade path adds a hard constraint.** Upgrading Home or Pro to IoT LTSC 2021
while keeping files and apps requires an ISO of the **same language and architecture** as the
installed system. A mismatch does not warn, it simply refuses.

That argues for the selector defaulting to what the machine is already running rather than to
en-us x64. Both are readable without guessing:

```
dism /english /online /get-intl        → Default system UI language
Get-CimInstance Win32_OperatingSystem  → OSArchitecture
```

Pre-selecting the matching image turns a constraint the user does not know about into one they
never encounter.

### Two more files that live in `\sources\`

Edition selection at install time is governed by two files on the medium, both of which this
tool is already positioned to write:

| File | Effect |
|---|---|
| `PID.txt` | Names an edition; Setup installs it directly |
| `ei.cfg` with `[Channel]` / `NoKeyChannel` | Makes Setup show the edition list |

**`PID.txt` takes precedence over `ei.cfg`.** And `ei.cfg` does not work with the new installer
in Windows 11 24H2 or later, where the user would have to choose "Previous version of the
setup" — so for 26100 the `PID.txt` route is the only one that works unattended.

`ei.cfg` matters for a case worth knowing about: when the motherboard carries an OEM licence,
Setup hides the edition list and picks by that licence instead.

### `.dvp` patches do not constrain us

massgrave distributes non-English LTSC 2019, LTSB 2016 and LTSB 2015 as delta patches requiring
a third-party patcher, which would be a dependency this project will not take. It does not bind
us: that is a hosting optimisation on their side, and archive.org carries those per-language
ISOs directly — French for 2019 and Korean for 2016 both appear in its index.
### Two cases where an updated ISO is the only option

The pitch for this tool has been "saves hours of Windows Update". That undersells it. Two
situations, both documented by massgrave, are not about time at all:

**In-place repair of Windows 11 LTSC 2024 is impossible without one.** The official LTSC 2024
ISOs are build 26100.1742 and Microsoft publishes no newer ones — not even to paying MVS
subscribers. An installation already updated past that build cannot be repaired in place using
the 26100.1742 media: the upgrade fails. There is no official ISO that works, at any price. A
serviced ISO is the only route.

**The public Windows 10 22H2 ISO carries a known defect.** Build 19045.2965 has a WinRE issue
that makes Windows Update fail when installing KB5028997 on MBR/BIOS installations. An ISO
including later updates avoids it.

Both belong in the README and in the selector's detail panel, because they answer "why would I
wait two hours for this?" better than any time calculation. The third case is the ordinary one:
technicians reimaging machines daily, where the saving compounds.

### Host requirements, which the preflight does not yet check

Building an updated image has a floor on the *host* operating system, separate from the DISM
version already validated:

| Target image | Minimum host |
|---|---|
| Windows 10 | Windows 8.1 or newer |
| Windows 11 | Windows 10 version 2004 or newer |

Free space guidance from the same source is **40-50 GB**, against the ~25 GB estimated here.
The larger figure is the safer one to show, since it is what someone doing this by hand
reports needing.

### Base image revisions

The catalog records the revision an edition is brought *to*, but not where its image starts.
Both are needed to tell a user what the run will actually do:

| Edition | Base ISO build |
|---|---|
| Windows 11 LTSC 2024 | 26100.1742 |
| Windows 10 LTSC 2021 | 19044.1288 |
| Windows 10 LTSC 2019 | 17763.316 |
| Windows 10 LTSB 2016 | 14393 |
| Windows 10 LTSB 2015 | 10240 |

### Corrections to earlier notes

- **`.dvp` patches cover three editions, not two.** LTSC 2019 uses them as well as LTSB 2016
  and 2015. An earlier note here said 2016 and 2015 only.
- **.NET updates must be fetched separately for Windows 10.** Update bundles include them only
  from Windows 11 22H2 onward, so a complete Windows 10 image needs the .NET cumulative update
  obtained on its own — which matches the .NET packages already identified in §13.
## 9. Disk space handling

Space peaks to account for (stages do not automatically reuse each other's space):
1. Downloaded original ISO (~5-7 GB)
2. Extracted content + mounted WIM for servicing (largest consumer; multiplies if the WIM has
   multiple unfiltered editions — mitigated in the MVP by targeting LTSC, which usually ships
   a single edition)
3. Update packages. **Measured, not estimated** — for LTSC 2024 (26100.9168, KB5121003):
   checkpoint KB5043080 is 509 MB and the LCU itself is 4.75 GB, i.e. **~5.6 GB before any
   Dynamic Update**. An earlier estimate of 500 MB - 1.5 GB was off by roughly 4x; late-cycle
   24H2 LCUs are very large. Budget ~7 GB for this stage on 26100.
4. Regenerated final ISO (~6 GB)

**Realistic estimate for one Windows 11 edition: 20-30 GB of temporary peak usage.**

MVP implementation:
- Compute the estimate up front, based on the selected edition
- Check free space with a safety margin (~20% extra)
- User-configurable working directory, and it should be **splittable**. Measured on a real
  machine: the bulk stages (ISO, extracted media, packages, output ISO — roughly 30 GB) are
  sequential and run acceptably on a spinning disk, but DISM servicing is small random I/O
  against WinSxS and is several times slower there. Put the mount point and DISM
  `/ScratchDir` on the fastest volume — about 25 GB for a 26100 image — and leave the bulk
  wherever there is room. Treating the working directory as one path forces the user to
  choose between speed and capacity when they could have both.
- Automatic cleanup of scratch/mounted WIM on completion *and* on failure

---

## 10. Final ISO naming convention (approved — see §18)

```
{Name}_{Edition}{Year}_{Arch}_{Build}.{Revision}_{CUDate}.iso
```

**Rule:** the edition year is always included in the tag — "LTSC" alone does not distinguish
2019/2021/2024. Consistent examples:
- `Win11_LTSC2024_x64_26100.2033_2025-01.iso`
- `Win10_LTSC2021_x64_19044.5011_2024-12.iso`
- `Win10_LTSC2019_x64_17763.6414_2024-12.iso`
- `Win10_LTSB2016_x64_14393.7742_2024-11.iso`

The specific CU KB is recorded in a separate log/manifest, not in the filename.

---

## 11. Platform support

- **Windows:** full functionality. The only platform where DISM/CBS works natively and
  reliably.
- **Linux:** supported for download + hash verification + WIM extraction/inspection only (via
  wimlib/FUSE). Real CU slipstreaming is **not** reliably viable — DISM depends on the
  Windows servicing stack (CBS/WinSxS), which Wine does not emulate dependably for this
  specific operation.

---

## 12. MVP — features

- Version / edition / architecture / language selector (LTSC/LTSB only in the MVP)
- Genuine ISO download + hash verification
- Download of the latest CU (+ separate SSU when the build requires it)
- Download of Dynamic Update: Setup DU + SafeOS DU
- Slipstream via DISM, order SSU → LCU → .NET, across **all three** WIMs: `install.wim`,
  `boot.wim` and `winre.wim` (the last one nested, requiring a mount within a mount)
- Post-CU cleanup: `/StartComponentCleanup /ResetBase` before unmounting
- Bootable ISO regeneration
- TUI with visible progress (lavender-purple gradient)
- Logging and error handling (see §19)
- Signal Guard with automatic cleanup — must handle **nested mounts**: unmount `winre.wim`
  before `install.wim`, in reverse mount order

---


### What "MVP" means concretely, and when it ships

**Built and verified end to end** as of 2026-08: the catalog with five editions across SKUs,
architectures and languages; downloading with hash, Authenticode and resume; toolchain
detection with version gating; the DISM driver with its parser, mount tracking and Signal
Guard; and the full servicing sequence producing a bootable ISO.

**Remaining for the MVP**, in rough order of size:

1. **The TUI.** Nothing exists yet. The largest remaining piece.
2. **`cmd/kintsugi-catalog`.** The catalog is currently hand-assembled. The scraping mechanism
   is proven — every URL, hash and update ID in the committed catalog came out of it — but the
   generator itself is not written.
3. **Logging and the manifest (§19).** Designed, not implemented.
4. **Boot validation.** Not code: the release gate from §21.

**What it does for a user at MVP.** One executable. Pick an edition, SKU, architecture and
language. The preflight reports whether it can be built — disk, ADK, DISM version, privileges —
and names what to install when something is missing. Confirm, and about two and a half hours
later there is an ISO and a manifest saying exactly what went into it.

**Publishing stays gated on §21:** no release without the edition matrix validated by booting.
A tool that produces ISOs nobody has booted is not publishable however well it reads. The
README must lead with the honest framing: it takes hours, the time depends on storage and
connection, and the payoff arrives after installation rather than during it.

### Legacy is out entirely, including download-only — DECISION

Download-and-verify for Windows 7, 8, 8.1 and XP was considered as a consolation for the
servicing that cannot be done, and rejected.

If the tool lists Windows 7 and selecting it merely fetches a file, that is not this tool doing
its job — it is a different, smaller tool wearing the same interface. Every edition on screen
is a promise about what the program does, and a list where half the entries behave differently
is worse than a short coherent one.

The problem it would solve is also already solved: rg-adguard and massgrave publish verified
listings for exactly these releases. Adding them buys nothing users cannot already get, while
committing us to sources to monitor, hashes to corroborate and entries that keep ageing.

Recorded with the reasoning so it does not get re-proposed a year from now by someone who only
sees the gap.

### Consumer 22H2 — post-MVP, and worth more than it looked

Windows 10 22H2 stays roadmap item 1 rather than entering the MVP, but two facts changed its
weight:

- **Consumer ESU was extended from October 2026 to October 2027**, so it is a live target with
  roughly a year of updates ahead rather than an edition about to freeze. Worth confirming
  against Microsoft's lifecycle page before depending on the exact date.
- **Its update package is already in the catalog.** KB5120249 serves 19044 and 19045 alike, so
  the packages cost nothing extra; the work is entirely in the image.

What it costs is the real multi-edition problem. 22H2's install.wim carries Home, Pro,
Education and more in one file — a different scale from the two indices found in LTSC media,
and precisely what roadmap item 1 describes.

**One distinction to keep out of the marketing:** slipstreaming 22H2 produces an installation
already patched to whatever was injected. It does not grant ESU entitlement. Future updates
still require the machine to be enrolled. Kintsugi moves work forward in time; it does not
confer licences.
## 13. Post-MVP roadmap (evaluate in order, not all at once)

1. Expand to standard Windows 10/11 consumer (Home/Pro/Enterprise) — requires solving
   build↔CU matching and multi-edition WIM handling. UX note: this will end up being the most
   polished customization target (item 3), being the most current and widely used versions,
   with more documented CUs to test against.
2. Legacy section: Windows 8.1/8/7/XP — download + verification only, with disclaimer.
   Optional VxKex link for Windows 7 (always verify it points to github.com/i486/VxKex; the
   original repo was impersonated once).
3. "Our own NTLite": unattended + debloat at the ISO level.
   - Technically distinct from slipstreaming: slipstreaming *adds* content to the WIM;
     debloating *removes* components, risking broken dependencies if done wrong.
   - Start with safe, documented removals (`DISM /Remove-ProvisionedAppxPackage`,
     `/Disable-Feature`); avoid touching WinSxS in a first phase.
   - Offer "conservative" vs "aggressive" modes so the user picks their risk level.
4. Zero-telemetry toggle: offline registry key injection into the mounted SOFTWARE hive,
   before first boot.
5. Windows 11 requirement bypass (TPM 2.0, Secure Boot, RAM) via appraiserres.dll or
   LabConfig keys in boot.wim — optional.
6. Driver support.
7. Office integration (Office Tool Plus or similar).
8. Headless / pure CLI mode (enabled by the Core/TUI separation from day one).
9. Multi-language support for the tool itself. **The tool ships in English; Spanish
   translation comes last.**




### .NET, Defender and MSRT — what the three leftover updates actually are

A booted serviced image reported exactly three pending updates, which is a precise measurement
of what slipstreaming does not yet cover. They are three different situations, not one gap.

**.NET Framework (KB5120710) — integrated.** A normal DISM package. It targets `install.wim`
only: WinPE and WinRE carry no .NET Framework, so pointing it at them asks DISM to patch a
component that is not in the image. It applies after the cumulative update, which is the last
third of rule 1 and the reason the two main-OS passes had to be named rather than distinguished
by a bool.

**MSRT (KB890830) — not integrable, and not a gap.** The Malicious Software Removal Tool is a
standalone executable that runs once, reports, and exits. It installs nothing persistent, and
Windows Update offers it every month on every installation regardless of what the media
contained. Slipstreaming it is not merely unsupported, it is meaningless. **This one needs
saying in the UI**, because a user who sees it after installing an "up to date" ISO will
reasonably conclude something failed.

**Defender platform (KB5007651) — deferred, and not for technical reasons.** Microsoft does
publish a package for this, the *Defender Update for Windows Installation Images*, distributed
as a CAB through the Update Catalog and applied with `Add-WindowsPackage`. It is deferred
because the signatures it carries go stale within hours: every catalog refresh would need a new
package, and the ISO would still be out of date by the time anyone installed it. The platform
half updates monthly and is the part with any shelf life. Revisit if Defender ever becomes the
last thing standing between a fresh install and a clean Windows Update.

**A trap adjacent to .NET, recorded before it costs a run.** Enabling **NetFX3** — the .NET 3.5
optional feature, which is a different thing from the monthly .NET update — invalidates the
cumulative update already applied to `install.wim`. The osbuilder documentation is blunt about
the consequence: "if you do not reapply the CU to the Install.wim after enabling NetFX3, your
computer will show that the Cumulative Update is needed... this defeats the whole point of
updating the Install.wim". If enabling .NET 3.5 is ever offered, the cumulative update must be
reapplied afterwards.

### Three editions have now been installed, two of them on real hardware

LTSC 2021 was installed on a physical laptop on 23 September 2026 and reported working. That is
the first install on real hardware rather than in a virtual machine, and it closes the question
the pipeline existed to answer: **Windows Update had "the odd update" pending, not years of
them.** The disc was built on 20 August at `19044.7663`; September's release is `.7725`, so one
month of catching up is exactly the correct residue. A stock LTSC 2021 disc would have handed
over five years of cumulative updates instead.

**Worth recording precisely what it does and does not validate.** That disc was built on 20
August, six days before the index bug was found, with the fixed `-index 1`. It is correct — on
the Non-IoT 19044 media index 1 genuinely is `EnterpriseS` — but correct by the layout of that
particular disc, not by resolution. The failing case is the LTSC 2024 IoT media, where index 1
is Non-IoT, and that disc is still unbooted. So this install validates servicing, Setup and the
resulting system; it does not validate `IndexFor`.

Read against the inventory, the boot coverage is:

| Disc | Edition on it | Installed |
|---|---|---|
| LTSC 2021 Non-IoT | `EnterpriseS` | **physical laptop** |
| LTSC 2024 Non-IoT | `EnterpriseS` | VMware, by a second party |
| LTSC 2024 **IoT** | `IoTEnterpriseS` | not yet — and it carries the open `ei.cfg` question |
| LTSB 2016 (tuned + runtimes) | `EnterpriseS` | **physical machine** |

The IoT disc remains the one that matters most: it is the SKU this project recommends, it is the
one `IndexFor` was written for, and it is the only built medium with no `ei.cfg` at all.

**And the third install validates the most at once.** The tuned LTSB 2016 disc — the one
carrying registry configuration and the `$OEM$` runtimes — was installed and reported working.
That single result covers three things this project had only ever verified by reading them back
off a disc:

- the **`separate`** patch strategy produces a system that boots and installs, not merely a WIM
  that DISM reports as serviced
- **offline registry configuration survives installation**: values written into
  `Users\Default\NTUSER.DAT` and the `SYSTEM` hive reach the running system
- **`$OEM$` and `SetupComplete.cmd` execute**, so the seven runtime installers ran as SYSTEM
  before first sign-in without stalling Setup

The last one had a real failure mode attached. That script runs before anyone can see a screen,
on someone else's machine, and it was written so that no installer failure could propagate. It
was never exercised until now.

Coverage after this: every strategy installed, every mechanism the project adds beyond plain
servicing installed — and the one disc still unbooted is the IoT one, which is the disc the
project recommends.
### Slipstreaming removes two activation methods, and that must be said up front

Bringing an image to current is the whole point of the tool, and it has a consequence nobody
would predict. Two activation methods work on the stock media and stop working once the image
is serviced, because both were tied to behaviour Microsoft removed in a specific build:

| Method | Stops at | Stock 26100 | After servicing (26100.9168) |
|---|---|---|---|
| KMS38 | build 26100.7019 | works | gone — removed from MAS entirely |
| TSforge **ZeroCID** (offline) | build 26100.4188 | works | falls back to StaticCID, which needs internet |

TSforge is the one that matters. KMS38 is rarely chosen, but ZeroCID is the *offline* path, and
someone who builds a fully updated ISO is disproportionately likely to be installing on a
machine with no network — which is precisely when losing the offline method hurts.

**The honest framing, and the one to use in the UI: nothing is taken away that would have
survived. ** A stock image loses both on its first cumulative update. Servicing only makes it
happen before the install rather than after. But this is exactly the sort of thing a user
discovers later and reasonably reads as "the tool broke my activation", so it belongs in the
preflight rather than in a changelog nobody opens.

HWID is unaffected and remains the common path. It needs internet either way.

### `ei.cfg` governs the edition picker — corroborated

Measured earlier: none of the three discs on hand pins an `[EditionID]`, the two Non-IoT discs
carry `[Channel] volume` and `[VL] 1`, and the IoT disc has no `ei.cfg` at all. massgrave
documents the mechanism from the other direction, describing Windows 7 media whose ISOs contain
every edition while the selector stays hidden: "to choose a specific edition, you must delete or
edit the `sources\ei.cfg` file".

That confirms the reading. `ei.cfg` restricts what Setup offers; absent or without an
`[EditionID]`, the picker appears. The IoT disc has nothing to restrict, which is why it ships
without the file. Whether a serviced single-index IoT image still needs one written is a
question for the boot test, and it is now the only part of this still open.
### The setup reboot, and what an answer file can and cannot remove

Raised while looking at a booted ISO: why does Windows Setup reboot and then ask again for a
keyboard layout that was already chosen? The answer shapes what is worth building.

Setup runs across **two different operating systems**. The first phase runs `boot.wim` index 2
— a Windows PE that lives in RAM, where language and keyboard are chosen, disks are
partitioned and `install.wim` is applied. WinPE cannot become the installed system, so the
reboot is architectural rather than a formality. What follows runs inside the installed OS: the
`specialize` pass (hardware detection, drivers, machine SID) and then OOBE (region, keyboard,
network, account, privacy).

The keyboard is asked twice because it is configured twice, on two systems. The WinPE choice
exists so a product key or a BitLocker passphrase can be typed during setup; WinPE is discarded
at the reboot and nothing in it survives. The OOBE choice configures the installed system for
the account being created.

**So the reboot cannot be removed, but the questions can.** An `unattend.xml` answer file
pre-answers locale, keyboard, time zone, computer name, account and privacy toggles, and OOBE
runs through to the desktop unattended. Combined with a fully serviced image this is the
difference between an install that needs supervision and one that does not, which makes it the
highest-value addition after updates themselves — it belongs with item 3 rather than inside it.

**Constraint agreed before any of it is built: every OOBE answer is the user's choice, and the
local account is not the default.** Most LTSC users want a local account, and that is a good
reason to offer it prominently and a bad reason to decide it for them. An answer file that
quietly picks someone's account model is the same class of mistake as servicing the wrong
index: it produces a system that works and was never what they asked for.

### Configuring an image is a different risk from stripping one

The "lite" request arrives constantly and treats two very different operations as one. Separating
them is what makes any of it safe, and the line is not how much is changed but whether anything
is **removed**.

**Configuration writes settings into the image's own registry, before first boot.** With the
image mounted, `reg load` attaches a hive from it, values are written, `reg unload` detaches it.
Two hives matter: `Users\Default\NTUSER.DAT`, whose contents are copied into every profile
created afterwards, and `Windows\System32\config\SYSTEM` for machine-wide settings such as
service start types. Nothing is deleted, every value is reversible from inside the running
system, and a wrong one is a wrong preference rather than a missing component.

**Removal takes components out**, and on LTSC there is very little to take. No Store, no Cortana,
no provisioned consumer apps — that absence is what LTSC *is*. The debloat scripts that circulate
target the GA channel, where those things exist; pointed at LTSC they mostly find nothing and
risk a dependency for the rest.

So the order is settled: configuration first and probably only, removal never by default.

**What a modest machine actually gains**, in the order the gains matter on a spinning disk:

| Setting | Where | Why |
|---|---|---|
| Windows Search indexing off | `SYSTEM` → `Services\WSearch\Start` | The largest source of background disk I/O on an HDD |
| Visual effects to performance | default `NTUSER.DAT` | Animations cost more on an HD 4000 than on anything current |
| Dark app mode | default `NTUSER.DAT` → `…\Themes\Personalize\AppsUseLightTheme` | Asked for by name, and free |
| Telemetry reduction | `SOFTWARE` | Already §13 item 4 |

**One caveat that has to be said before someone is disappointed by it.** Dark mode on build 14393
covers the Settings app and UWP apps only. The taskbar and Start menu are already dark by default
on Windows 10 — the light system mode arrived in 1903 — but **File Explorer stays white**, because
its dark theme landed in build 17666. There is no setting that changes that on LTSB 2016. It is
the surface someone looks at most, so it belongs in the guidance rather than in a surprise.

**Runtime libraries are installers, not packages.** Visual C++ redistributables and the legacy
DirectX runtime that older games link against cannot be injected with DISM; they run at first
boot through `$OEM$\setupcomplete.cmd`. That route works here — the restriction recorded earlier
excludes Windows 10 **IoT** Enterprise LTSC from the Enterprise exception list, and this disc is
plain `EnterpriseS`, which is inside it.

**And the trap that would undo the entire run:** enabling **NetFX3**, which many older games
require, invalidates the cumulative update already applied to `install.wim`. The cumulative
update has to be reapplied afterwards, which on this edition is another hour and a half. If .NET
3.5 is wanted, it belongs in the plan from the start, not bolted on at the end.

**Executed once, and the cost is not what the servicing run suggests.** The configuration path
above was run against the finished LTSB 2016 media on 9 September 2026: mount, three hives
loaded and written, unmount with `/Commit`, rebuild the ISO. Every value was then read back
**from inside the built ISO** rather than from the working folder — `WSearch\Start` at 4,
`AllowTelemetry` at 0, `AppsUseLightTheme` at 0, `VisualFXSetting` at 2.

The measurement worth keeping: **committing scales with what changed, not with the image.** The
same `/Commit` on the same WIM took 44 minutes at the end of servicing, when the whole component
store had been rewritten, and minutes here, when four registry values had. That makes
configuration a cheap operation to offer, and it is the number that decides whether the feature
can be interactive or has to be another long job.

Two costs it does carry. The ISO grew by 29 MB, because re-committing loses part of what
`Export-WindowsImage` had compacted and nothing re-exported afterwards — recoverable with
another export if it ever matters. And the baseline ISO has to be built first and kept, since
tuning modifies the media in place; keeping both is what makes the tuned one safe to throw away.

**`sources\sxs` survives on the built media**, confirmed on the disc. That is the escape hatch
for NetFX3: rather than enabling .NET 3.5 during servicing and paying to reapply the cumulative
update, it can be enabled after installation from the disc itself, offline, in about a minute.
Which is why it was left out.

**`$OEM$` was exercised too, and it survives the ISO build.** Runtime libraries are installers
rather than DISM packages, so they reach the system through `sources\$OEM$`, whose contents
Setup copies before first sign-in: `$OEM$\$1\X` lands at `C:\X`, and
`$OEM$\$$\Setup\Scripts\SetupComplete.cmd` at `%WINDIR%\Setup\Scripts\`, which is where Windows
looks for it. Verified on the finished disc — the dollar signs survive `oscdimg` intact and each
installer arrives at its exact byte count.

Two things shaped how the script is written. It runs **as SYSTEM before anyone signs in**, so a
hang there is an installation that never completes, on a machine whose owner is somewhere else:
every install is silent, every exit code is logged, and no failure stops the script. A runtime
that fails to install is a game that asks for it later; a script that blocks is a support call.
And the payload is verified like everything else — all seven installers passed Authenticode as
Microsoft Corporation before being copied onto the media.

**The restriction recorded earlier does not apply here.** `setupcomplete.cmd` is disabled when
the edition's default key comes from the OEM channel, excepting Enterprise editions — and
Windows 10 IoT Enterprise LTSC was left out of that exception. This disc is plain `EnterpriseS`,
which is inside it. On a Windows 10 IoT LTSC image the same media would silently do nothing.
### LTSB 2015 cannot take its cumulative update offline

Built 2026-10-21 for a 2 GB Bay Trail netbook: Spanish x86 media, the first disc on build 10240
and the first on x86. Three things about 10240 surfaced that no later build had shown.

**The cumulative update fails offline, and the failure points at the host.** Every 10240 CU since
2016 replaces `SSShim.dll`, and the 10240 servicing stack resolves that file against the host's
`System32` instead of the mounted image's. The CBS log shows the hardlink aimed at
`\??\C:\Windows\System32\SSShim.dll`; it failed with `STATUS_CANNOT_DELETE` only because the host
had the file open, and the transaction rolled back to `0x800f0922`. The host's copy was checked
afterwards and is untouched. Microsoft's product group called this a known issue that will not be
fixed, with installing on a running system as the only workaround. The latest SSU (October 2025)
does not change it.

So the CU is routed to a new target, `first_boot`: the service tool stages it under
`$OEM$\$1\Kintsugi\Updates` with a script that `SetupComplete.cmd` calls, and it installs online
before first sign-in. It uses DISM on the cab rather than `wusa`, which needs the Windows Update
service a tuned image disables. The tool also refuses an offline 10240 CU in code, whatever the
catalog says, because the failure mode is writing to the host. The community fix (a replacement
WinSxS component and a hand-filled registry, as MSMG does) was rejected: it redistributes
Microsoft files from unofficial sources, which NTLite declines for the same reason, and there is
no hash to verify them against.

**The CU does not belong in WinRE anyway.** Microsoft's sequence adds the cumulative update to the
main OS and WinPE only (steps 13 and 23); WinRE takes the servicing stack and the Safe OS DU.
Under the combined strategy the CU reaches WinRE only as the vehicle for its SSU half. LTSB 2016
still targets WinRE with its CU and built and installed fine, but it disagrees with the table and
should be aligned the next time it is rebuilt.

**`/ResetBase /Defer` is 14393 and later.** The 10240 stack rejects `/Defer` with error 87, so the
tool passes it only from 14393.

Measured on an i5-10310U with NVMe, run through the scheduled task: 18m14s for every image phase,
40s for the ISO. Without the cumulative update in the image the run is mostly mounting and
cleanup, so this says little about a full servicing run on this hardware.

**Installed on the netbook it was built for** — Celeron N2805, 2 GB, spinning disk, installed
offline — and it worked:

| What | Measured |
|---|---|
| Cumulative update online, from `SetupComplete` | 55 min, `exit 3010` (installed, restart pending) |
| All of `SetupComplete` | 59 min, every step 0; the screen shows "Just a moment..." throughout |
| Idle after first sign-in | 44 processes, ~666 MB; 1.21 GB of 1.97 GB free |

So the price of first boot on this class of hardware is an hour on a screen that gives no sign of
progress, and that belongs in the guidance before anyone powers off a machine they think has hung.
The cumulative update finishes on the first restart, which has to happen before delivery.

**An installer that runs from `SetupComplete` runs as SYSTEM**, and one that defaults to a
per-user install lands in SYSTEM's own profile, where no account ever sees it. Brave's
`StandaloneSilentSetup` did exactly that, exiting 0 (a known Brave issue, #18711 and #33084). The
profile now passes each installer the arguments in a `.args` file beside it, and Brave uses
`BraveBrowserStandaloneSetup32.exe /silent /install`, which installs machine-wide with its
updater.

**What this disc is for, now that it exists.** A last resort for hardware nothing current runs
on, for basic work only: it is out of support, and its value is that it is still better than
Windows 7 or 8 on the same machine. The finished ISO is kept outside the repository by the
maintainer. Worth building in **x64 as well**, for machines of the same class with 4 GB. The
catalog already carries the English x64 image and the x64 SSU and CU (the CU routed to
`first_boot`); a Spanish x64 entry would need adding — MVS lists
`es_windows_10_enterprise_2015_ltsb_x64_dvd_6850876.iso` at SHA1
`5c4b04098dc68390105994376ed640370841a889`, and its contents must be inspected like any other
disc before it can be serviced.
### Explicitly out of scope: bootable USB creation

Evaluated and rejected as native functionality. Reasons:
- Different risk category from everything else: all other operations (download, verification,
  WIM mounting, patching) work on **files** — worst case is a corrupt file, which is
  recoverable. Creating a bootable USB means **destructive whole-disk operations** (MBR/GPT
  partitioning, formatting, boot sector/BCD writes) — worst case is wiping the wrong disk,
  which is not.
- Rufus offers no real CLI/silent mode to automate without interaction, so wrapping its
  binary is not viable — we would have to reimplement partitioning/boot logic natively (via
  `diskpart` + `bcdboot`, or replicate Rufus's UEFI:NTFS trick for >4GB WIMs on FAT32, with
  the GPLv3 licensing implications that carries).
- It does not serve the core goal (saving Windows Update time); it is an extra layer of risk
  unrelated to the download + update core.

**Decision:** Kintsugi stays an ISO downloader + updater only. For USB creation, recommend
established external tools (Rufus, Ventoy, balenaEtcher) — no native integration.

---

## 14. Reference tools and prior art (do not reinvent the wheel)

- Win_ISO_Patching_Scripts (adavak) — best reference for automated update integration
- UUP Dump + converters
- Native DISM
- NTLite — reference for what is possible, not a dependency
- oscdimg / cdimage — ISO regeneration
- 7-Zip / wimlib — WIM extraction and handling on Linux

---

## 15. Go folder structure (proposed)

```
kintsugi/
├── cmd/
│   ├── kintsugi/         # Main entry point (TUI)
│   ├── kintsugi-cli/     # Future headless / pure CLI mode
│   └── kintsugi-catalog/ # catalog.json generator — maintainer-only, runs in CI (§23)
├── pkg/
│   ├── dism/             # DISM driver: mounts, injection, combined-vs-separate SSU/LCU
│   │                     # detection, progress parsing, logs
│   ├── downloader/       # HTTP client, streams, SHA256, Authenticode verification
│   └── iso/              # Extraction and packaging (oscdimg wrapper + ADK detection)
├── ui/
│   ├── theme/            # Lip Gloss color palette (lavender/purple)
│   └── views/            # Bubble Tea screens (selector, progress)
└── internal/             # State machine internals
```

Note: `ui/` could live inside `internal/` if we do not plan to expose those packages outside
the module — a style decision, not a blocker.

---

## 16. Data model — conceptual decisions

> Note: implementation code is defined when building. This section records design decisions
> and verified data only.

**Model concepts (language-independent):**
- `PatchStrategy`: distinguishes `CombinedSSULCU` (build 19041+) from `SeparateSSULCU`
  (earlier) — drives the orchestrator's injection logic automatically instead of relying on
  string comparisons.
- `WindowsEdition`: name, build, and an **explicit `MajorVersion` (10 or 11) — do not infer
  the branch from the release year**, which is a fragile shortcut that breaks on future
  editions. Also carries `MinDISMBuild`, the minimum `dism.exe` version required to service
  that build without failing (validation described below).
- `WindowsISO`: architecture, language, download URL, `SHA256` as the single source of truth
  for post-download validation, size in bytes.
- `PipelineManifest`: binds the selected ISO + configurable working directory + build date,
  consumed by the Engine/Orchestrator.

**Confirmed MVP catalog (real build per edition):**

| Edition | Build | Year | Patch Strategy |
|---|---|---|---|
| Edition | Build | SSU handling (verified against the live catalog, 2026-08) |
|---|---|---|
| Windows 10 Enterprise LTSB 2015 | 10240 | Separate SSU, frozen — **end of support 2025-10-14** |
| Windows 10 Enterprise LTSB 2016 | 14393 | Separate SSU, **re-published monthly** (KB5120236 in 2026-08) |
| Windows 10 Enterprise LTSC 2019 | 17763 | **One-time** SSU prerequisite (KB5005112, 2021-08 — the last standalone SSU published); combined thereafter |
| Windows 10 Enterprise LTSC 2021 | 19044 | Combined SSU+LCU |
| Windows 11 Enterprise LTSC 2024 | 26100 | Combined SSU+LCU, plus a checkpoint chain |

The original "pre-2004 means separate SSU" rule was **too coarse**. Empirically each build
behaves differently, and 17763's one-time prerequisite is structurally the same idea as
26100's checkpoint. This is precisely why SSU/LCU sequencing lives in `catalog.json` as data
with explicit `apply_order`, not as version comparisons in code.



### IoT versus Enterprise LTSC: mostly an edition key, not a different image

Read from massgrave's LTSC documentation, and it changes several assumptions.

| | Enterprise LTSC | IoT Enterprise LTSC |
|---|---|---|
| Support | 5 years — 2027 (2021), 2029 (2024) | 10 years — 2032 (2021), 2034 (2024) |
| Digital licence (HWID) | Not supported | Supported |
| **TPM / Secure Boot / UEFI / 4 GB (Win11)** | **All required** | **Not required** |
| Reserved Storage | Enabled | Disabled |
| Automatic Device Encryption (Win11) | Enabled | Disabled |
| Two simultaneous RDP sessions (Win11) | No | Yes |
| `$OEM$` folder support (Win10) | Yes | No |

**The two are switchable after installation** by entering the corresponding edition key in
Windows Settings. The difference is largely licensing, not image content, which reframes the
whole SKU question.

**IoT ISOs exist only in English**, and that turns out not to matter. A user wanting IoT in
another language downloads the per-language Enterprise LTSC ISO and switches edition after
installing. So the tool never needs IoT images in other languages — they do not exist and are
not the answer. When someone asks for IoT in Spanish, the honest response is not "unavailable"
but "take the Spanish Enterprise image; the edition is changed afterwards", which is a route
rather than a dead end. Naming the mechanism is a pointer, not activation (§4).

**Correction to the boot-path note above.** It said only the UEFI path matters for 26100
because Windows 11 requires UEFI. That is true of Enterprise LTSC 2024 and **false of IoT
Enterprise LTSC 2024**, which drops the TPM, Secure Boot and UEFI requirements outright. Since
IoT is the variant most of this audience wants, **the BIOS path must be validated for 26100
too.**

**This also largely retires roadmap item 5.** Bypassing the Windows 11 requirements via
appraiserres.dll or LabConfig was listed as a future feature; for LTSC 2024 it is unnecessary,
because IoT Enterprise LTSC does not impose them in the first place. Recommending the right
edition beats defeating a check.

**Confirms the catalog's SKU coverage.** There is no distinct IoT edition for LTSC 2019, LTSB
2016 or LTSB 2015 — ISOs described as IoT for those releases differ only in the preinstalled
key. The catalog already declares IoT for 2021 and 2024 alone, which is right.

### The PID.txt route, and why the index model may be wrong

An earlier reading of this took the "install non-IoT, then switch edition afterwards" route as
the answer for non-English IoT. That is the *fallback*. The primary method is different and
lands squarely in what this tool already does.

**Writing `\sources\PID.txt` onto the medium makes Setup choose the edition:**

```
[PID]
Value=<edition selection key>
```

Setup then installs IoT Enterprise LTSC directly. It works only with the new installer in
Windows 11 24H2 and later, and the user must not pick "Previous version of the setup".

**This fits the pipeline exactly.** Files are already written into `\sources\` — `setup.exe`,
`setuphost.exe`, the expanded Setup Dynamic Update. A small text file is nothing beside that.
What it enables does not otherwise exist: a user asks for IoT Enterprise LTSC 2024 in Spanish,
the tool services the Spanish Enterprise image and writes the PID, and the result installs IoT,
in Spanish, on hardware without TPM or Secure Boot. No such ISO is downloadable anywhere.

**It also casts doubt on the index model recorded above.** If IoT is selected by a key, it is
plausibly a *virtual edition* derived from Enterprise rather than a separate WIM index. That
would explain three things at once: why the IoT ISO "contains" three editions, why switching
between them is only a key, and why no per-language IoT images exist. So "contains" may mean
WIM indices, virtual editions, or both, and only inspecting a real IoT ISO settles which.

**Scope judgement.** Selecting which edition to deploy is a deployment operation, not
activation: the installed system is still unlicensed and needs its own key. The mechanism is
Microsoft's own and sits on the right side of §4. What is not yet established is the
provenance of the specific key value — if it is a generic edition-selection key published by
Microsoft, it is documentation; otherwise it is a different conversation. **Implement the
mechanism, but confirm where the value comes from first.**
### An image contains editions; the user picks an edition, not an ISO

The catalog currently records `sku` on the image, as though each ISO carried one edition. That
is wrong, and the IoT media makes it obvious:

| ISO | Contains |
|---|---|
| Windows 11 IoT Enterprise LTSC 2024 | Enterprise LTSC, IoT Enterprise LTSC, IoT Enterprise Subscription LTSC |
| Windows 10 IoT Enterprise LTSC 2021 | Enterprise LTSC, IoT Enterprise LTSC |

The same thing was already measured here without being recognised for what it was: the
Enterprise LTSC 2021 ISO holds two indices, Enterprise LTSC and Enterprise N LTSC. That was
treated as a quirk and worked around with a fixed `-index 1`. It is the general case.

**Correct model:** an image *contains* editions, each at an index. The user chooses an edition
and the tool resolves which ISO to fetch and which index to service. Today the index is a loose
parameter someone has to get right, and servicing the wrong one produces an ISO carrying an
edition nobody asked for — undetectable until installation.

**This also explains the language asymmetry**, which is not a Microsoft mistake but two
distribution channels. The IoT filename gives it away:
`X23-81951_..._CLIENT_ENTERPRISES_OEM_x64FRE_en-us.iso` — an OEM, multi-edition, single-language
image, built so a manufacturer picks the SKU at install time. The per-language LTSC ISOs come
from volume licensing, one edition per disc.

**Practical consequence worth stating plainly:** IoT in Spanish probably does not exist. That is
exactly the case the "selection never guesses" rule exists for — say so, rather than quietly
substituting English.

**Blocked on data, not on design.** Which index holds which edition is not yet verified, and the
order matters. Confirming it costs one IoT ISO download and a run of `internal/tools/inspectmedia`,
which already reports indices and names.
### Servicing complexity is U-shaped, and it dictates implementation order

Complexity does not increase with age — it is lowest in the middle:

```
  10240    14393    17763    19044    26100
  ██████   █████    ███      █        ██████
  sep SSU  monthly  one-time  combined  combined
  + EOL    SSU      SSU       only      + checkpoint chain
                                        + Setup/SafeOS DU
                                        + setuphost.exe
```

Newer builds are complex because Microsoft **added** machinery (checkpoints to shrink
downloads, Dynamic Update for setup binaries, the 24H2 `setuphost.exe` split). Older builds
are complex because they **lack** the combined package and need manual SSU sequencing.
**19044 sits at the minimum:** new enough to have a combined SSU+LCU, old enough to predate
checkpoints.

**Therefore, build and validate the pipeline against 19044 first.** It exercises mount →
inject → cleanup → export → repack with the fewest moving parts, so a failure there is a
real pipeline bug rather than an edition quirk. Then add 26100 (checkpoint chain + Dynamic
Updates + binary copying), then the pre-combined builds (SSU resolution). Starting with
26100 — the headline edition — would mean debugging the pipeline and the hardest servicing
model simultaneously.

**LTSB 2015 (10240) — deliberate inclusion despite being out of support.** Its last CU is
KB5066837 (2025-10) and no further updates will ever ship. The value proposition *inverts*
here: for supported editions Kintsugi saves time that Windows Update would otherwise spend;
for LTSB 2015, Windows Update has nothing left to serve, so slipstreaming is the **only**
way to obtain a patched installation — roughly ten years of updates that stock media cannot
otherwise acquire. Its catalog entry is a constant: the scraper can skip it, and staleness
warnings must not fire on it.

Its intended audience is **very old hardware**, where it is a more defensible choice than
Windows 7: a modern NT 10.0 kernel, driver model and TLS stack, rather than a platform whose
browser support ended years earlier. (Worth verifying before stating publicly: current
browser vendor support for build 10240 specifically — Chrome and Firefox both require
"Windows 10 or later", but neither commits to the original 1507 build.)

**Required UI treatment:** the edition must carry a persistent `end_of_support` flag showing
the exact date and the final revision it can reach, with an explicit acknowledgement step
before the build starts.

**Date presentation rule (applies UI-wide):** dates are stored in `catalog.json` as ISO
`YYYY-MM-DD`, because that is unambiguous and sorts correctly. Dates *shown to the user* are
written out with the month as a word — `14 October 2025`, not `2025-10-14` or `10/14/2025`.
Numeric formats invite day/month ambiguity, which matters most on exactly the screens where a
date carries weight, such as an end-of-support warning. It is offered as the best available option for
hardware with no better one — never as a current, maintained system.

`dism.exe` validation must read the binary's real version via the native Windows API (do not
parse stdout, and trust the registry only for the install path, never for the version). Two
findings from implementing this, both verified on a live system:

- **Only the build number is usable.** `Dism.exe` on Windows 10 reports `6.2.19041.3636` in
  its `VS_FIXEDFILEINFO` resource, while the string resource says `10.0.19041.1`. Many Windows
  components keep that legacy major/minor. Servicing decisions must therefore compare build
  numbers alone; a check on major version would reject every valid DISM.
- **`MinDISMBuild` is the servicing family base, not the image build.** Builds 19041 through
  19045 share one servicing family, so DISM 19041 services a 19044 image correctly. Comparing
  the host DISM against the *image* build would reject a working toolchain — LTSC 2021 is
  build 19044 but its `min_dism_build` is 19041. LTSC 2024 is a genuinely different family,
  which is why a stock Windows 10 host cannot service 26100 without the ADK.

---

## 17. TUI design — flow and screens

**Screen flow (linear, with free backtracking up to the point of no return):**

```
[1] Splash/logo
      ↓
[2] Edition selector ─────────┐
      ↓                       │ ESC goes back
[3] Options (arch/lang/wd) ───┤
      ↓                       │
[4] Preflight (validations) ──┘
      ↓  ← last point of return; past here, only abort
[5] Pipeline running
      ↓
[6] Result (success / failure + log path)
```

**Screen 4 (Preflight) is the most important screen in the MVP.** It concentrates everything
that can fail *before* spending hours: free space vs estimate, presence of `oscdimg.exe`,
`dism.exe` version ≥ `MinDISMBuild`, administrator privileges, connectivity. Nothing starts
until everything is green or the user explicitly accepts a warning.

**Mockup — main screen (2) and execution screen (5):**

```
╔══════════════════════════════════════════════════════════════════════╗
║   ██   ██ ██ ███    ██ ████████ ███████ ██  ██  ██████  ██  ██       ║
║   ██  ██  ██ ████   ██    ██    ██      ██  ██ ██       ██  ██       ║
║   █████   ██ ██ ██  ██    ██    ███████ ██  ██ ██   ███ ██  ██       ║
║   ██  ██  ██ ██  ██ ██    ██         ██ ██  ██ ██    ██ ██  ██       ║
║   ██   ██ ██ ██   ████    ██    ███████  ████   ██████   ████        ║
║                                          download · patch · done     ║
╚══════════════════════════════════════════════════════════════════════╝
┌─ EDITION ───────────────────┬─ DETAILS ──────────────────────────────┐
│                             │                                        │
│  › Win 11 Ent. LTSC 2024    │  Base build ....... 26100.1742         │
│    Win 10 Ent. LTSC 2021    │  Available CU ..... 26100.2033         │
│    Win 10 Ent. LTSC 2019    │  KB ............... KB5044284          │
│    Win 10 Ent. LTSB 2016    │  Strategy ......... Combined SSU+LCU   │
│                             │  Dynamic Update ... Setup DU + SafeOS  │
│                             │  Download ......... ~5.8 GB            │
│                             │  Disk peak ........ ~27 GB             │
│                             │                                        │
└─────────────────────────────┴────────────────────────────────────────┘
  ↑↓/jk navigate · ENTER select · ESC back · ? help · q quit

────────────────────────────────────────────────────────────────────────
  ✔ Download ISO      ████████████████████████████████  100%   5.8 GB
  ✔ Verify SHA256     ████████████████████████████████  100%   OK
  ✔ Extract ISO       ████████████████████████████████  100%
  ⠋ Patch WIM         ██████████████░░░░░░░░░░░░░░░░░░   43%
      └ install.wim · applying LCU (KB5044284) .......... 43.0%
    ○ Cleanup (ResetBase)
    ○ Rebuild ISO
────────────────────────────────────────────────────────────────────────
  Elapsed 00:18:42 · Remaining ~00:24:10 · Free disk 61 GB
  [Ctrl+C] abort with automatic cleanup · [l] live log
```

**UX decisions:**
- **Live detail panel** next to the selector: the user sees the cost (GB, time, disk peak)
  *before* committing, not after.
- **Two-level progress hierarchy:** per-stage bar plus a sub-task line naming the WIM and the
  concrete KB. WIM patching is the long stage (20-40 min) and looks hung without sub-detail.
- **Ctrl+C always visible** during execution, with an explicit cleanup promise — it is the
  guarantee that separates Kintsugi from a loose script.
- **No scrolling on the main screen.** If the catalog outgrows the viewport, add text
  filtering, not blind scrolling.

---

## 18. ISO naming convention — APPROVED

The §10 convention is **approved and closed**, including the rule that the year is always
present in the edition tag. No open items.

---

## 19. Logging — DECISION

**The constraint that overrides everything else:** Bubble Tea owns the terminal (alternate
screen mode). **Nothing may write to stdout/stderr while the TUI is running** — a single
stray `fmt.Println` corrupts the render. Therefore all logging goes to files, always.

**Three separate streams, with distinct purposes:**

| Stream | File | Purpose |
|---|---|---|
| Structured app log | `logs/kintsugi_<timestamp>.jsonl` | Kintsugi diagnostics: stages, decisions, errors, timings |
| Raw DISM log | `logs/dism_<stage>.log` (via `/LogPath`) | Servicing diagnostics; what gets pasted into a bug report |
| Result manifest | `<iso-name>.manifest.json` | What the produced ISO contains — shipped alongside the ISO |

**Format:** JSONL via `log/slog` (Go standard library, `slog.NewJSONHandler`) — zero extra
dependencies. One object per line, fixed fields: `time`, `level`, `stage`, `msg`, plus
arbitrary context.

**Location:** inside the configurable working directory (`<workdir>/logs/`), not
`%LOCALAPPDATA%`. Reason: the workdir already holds everything heavy from the pipeline;
keeping logs beside it makes attaching them to a report trivial, and avoids leaving traces
outside a directory the user already chose.

**Levels:** `debug` (full DISM commands + raw stdout), `info` (stage transitions — default),
`warn` (recoverable: download retry, ADK not found on first path), `error` (aborts the
pipeline). Flag `--log-level`, default `info`.

**Retention:** one session = one file; keep the last 10 sessions, delete older ones at
startup.

**The manifest is a deliverable, not a byproduct.** It must contain: edition and final
build.revision, KBs applied in order with their hashes, SHA256 of both the original and
generated ISO, DISM and oscdimg versions used, per-stage duration, and Kintsugi's version.
It is what answers "what exactly is in this ISO?" six months later.

---

## 20. Async DISM parser — DECISION

**Correction to the first draft:** the assumed regex, `\[(\d+)%\]`, **does not match DISM's
real output**. Taking it at face value would have cost a debugging session at build time.

The real output is a fixed-width bar with the percentage embedded, carrying **one decimal**:

```
[===========================75.0%                          ]
```

Three design consequences, none optional:

1. **Corrected by measurement: when stdout is a pipe, DISM terminates every progress update
   with `\r\n`.** Captured from a real run (`pkg/dism/testdata/mount-wim.txt`), each update is
   literally `\r[=====   9.0%   ] \r\n` — a leading carriage return, then the bar, then CRLF.
   The counts make it unambiguous: 206 CR against 106 LF in one capture, so the extra CRs are
   the leading ones, not unterminated lines.

   This **contradicts the original claim** in this section, which held that DISM emits no
   newlines and that a default `bufio.Scanner` would therefore block until the stage ended.
   Under a pipe — the only way Kintsugi ever invokes DISM — `ScanLines` works, yielding lines
   that carry a leading `\r` to strip.

   A `SplitFunc` splitting on both `\r` and `\n` is still what we implement, for two reasons:
   it costs nothing, and console-attached DISM may genuinely behave as originally described.
   But the reasoning is now "cheap insurance", not "the thing that makes or breaks the
   section". The fixtures are the specification; re-derive nothing from the old assumption.
2. **The correct regex targets a decimal:** `(\d{1,3}(?:[.,]\d)?)%`. Comma is accepted
   alongside period because of the next point.
3. **DISM localizes its output to the system language**, and with it the decimal separator
   (`75,0%` under es-ES/es-AR). **Mitigation: always invoke `dism.exe` with the global
   `/English` flag**, which forces English output and normalizes the separator. The
   comma-tolerant regex stays as a safety net.

**Architecture:**

```
  dism.exe (subprocess)
      │ stdout (pipe)
      ▼
  bufio.Scanner + SplitFunc(\r|\n)      ← dedicated goroutine per command
      │
      ├─→ raw write to the stage log (unfiltered, for diagnostics)
      │
      ▼
  line classifier
      ├─ progress → throttle (max ~10/s) → chan ProgressMsg
      ├─ error    → detect "Error: 0x…"  → chan ErrorMsg
      └─ noise    → drop from the channel (already in the log)
      │
      ▼
  tea.Program.Send()  ← the only contact point with the TUI
```

**Key decisions:**
- **Throttling is mandatory.** DISM emits hundreds of updates per second; unthrottled it
  saturates Bubble Tea's event loop. Cap at ~10 messages/second per stage.
- **The exit code is the truth, not stdout.** The parser feeds the UI; success or failure is
  decided by the process exit code. Never infer success from having seen "100.0%".
- **A `ProgressMsg` carries stage + sub-task + percentage**, to feed the two-level display
  from §17.
- **Golden files for testing.** Capture real DISM output (success, error 0x800f081e, mid-run
  abort) into text files and test the parser against them, with no VM required. This is what
  makes this section CI-testable.

---


### Go style: track the modern idioms — DECISION

The codebase is checked against the `modernize` analyzer, which encodes the Go team's own
direction on which older patterns have been superseded:

```
go run golang.org/x/tools/gopls/internal/analysis/modernize/cmd/modernize@latest -fix ./...
```

It found eight places on first run — C-style loops that should be `for i := range n`, manual
searches that are `slices.Contains`, a reverse iteration that is `slices.Backward`. The
analyzer is deliberately conservative, so a few equivalents it does not flag were applied by
hand: `slices.ContainsFunc` where the predicate is not equality, `slices.DeleteFunc` for
filtering in place, `slices.SortFunc` over `sort.Slice`.

This is run as a tool rather than added as a dependency, so it never appears in `go.mod` and
the single-binary goal is untouched. Worth repeating whenever the Go version in `go.mod` moves,
since the set of available replacements grows with it.

The value is not tidiness. Code written to older idioms reads as though it predates the
features it should be using, and a reviewer then has to decide each time whether the older
form was deliberate. Keeping to what the standard library now offers removes that question.
## 21. Testing strategy — DECISION

**Premise:** a full pipeline run takes ~40 minutes and needs real Windows. If all validation
depends on that, nobody runs it. The strategy is to push as much verification as possible
down the pyramid.

**Level 1 — unit (in CI, seconds, no Windows):** `PatchStrategy` selection by build, ISO name
construction, disk space estimation, DISM parser against golden files, version comparison.

**Level 2 — integration (local, minutes, Windows without a VM):** ADK/oscdimg detection,
reading the `dism.exe` version via the native API, mount/unmount against a minimal synthetic
WIM (created with `dism /Capture-Image` from a test folder, not a 5 GB install.wim), and
**the Signal Guard: kill the process mid-mount and verify no orphaned mounts remain**
(`dism /Get-MountedWimInfo` must come back clean).

**Level 3 — end-to-end (VM with snapshot, ~40 min, pre-release):** mandatory matrix across
all 4 catalog editions. For each: clean snapshot → full pipeline → validate the produced ISO
(`dism /Get-WimInfo` reports the expected revision) → install in a VM through OOBE →
`winver` confirms build.revision → restore snapshot.

**Specific validation of the `/ResetBase` risk (§8), mandatory for LTSC 2024 / build 26100:**
it is not enough that the ISO builds and installs. The scenario to test is the one reported
by the community: install from the generated ISO with ResetBase applied, and **then apply the
next monthly LCU via Windows Update on the installed system**, verifying it does not fail. If
it does fail, the decision is to make `/ResetBase` conditional per build — accepting the size
cost on 26100 — not to drop it from the pipeline entirely.


### Both boot paths must be tested, and only a VM can do it

The rebuilt ISO carries two boot entries — `etfsboot.com` for BIOS and `efisys.bin` for UEFI —
so it must be validated on both. A modern board with CSM disabled can only exercise the UEFI
half, and bare metal therefore cannot cover this on its own.

A virtual machine can, because its firmware is independent of the host's: VirtualBox boots BIOS
by default with an EFI toggle, and Hyper-V exposes the choice as Generation 1 versus 2. This is
a reason to prefer a VM over spare hardware beyond convenience — it is the only way to reach
both paths from one machine.

**The BIOS path is not a legacy nicety here.** The audience for LTSB 2015 and 2016 is old
hardware, which is frequently BIOS-only, so a broken BIOS entry would fail precisely the users
those editions exist for, and would be invisible to anyone testing on a modern board. Windows
11 LTSC 2024 is the exception: it requires UEFI, so only that path is meaningful for 26100.
**Release rule:** no version ships without the Level 3 matrix complete and the result
recorded. Snapshots before every run, no exceptions.

---

## 22. Distribution and code signing — DECISION

**The problem is real and expected:** unsigned Go binaries trigger antivirus false positives
and SmartScreen warnings with notable frequency. Combined with Kintsugi downloading ISOs,
mounting images and running DISM as administrator, the behavioral profile is exactly what
heuristics flag.

**MVP decision: do not buy a certificate.** An OV certificate costs money and **does not
remove the SmartScreen prompt** until reputation accrues; only an EV avoids it from day one,
at a cost that is not justified before having users. Revisit if the project gains traction.

**Mitigations applied from the MVP onward:**
- Publish the SHA256 of every binary in the release, and build with `-trimpath` +
  `-ldflags="-s -w"` aiming for reproducible builds (same commit + same Go version → same
  hash, verifiable by third parties).
- **Do not use UPX or any packer.** Compressing the executable is one of the strongest AV
  heuristic triggers; the size saving is not worth it.
- Submit each release to VirusTotal and report false positives to whichever vendors flag it.
- Document the warning in the README, openly: what the user will see, why it happens, and how
  to verify the hash. Explaining it is more honest and more effective than hiding it.
- Sign git tags and publish only from CI, so the binary's provenance is auditable even
  without a certificate.

---

## 23. Update discovery and catalog — DECISION

**The problem:** Microsoft offers no public API to ask "what is the latest CU for build 26100
and where do I download it?". The Microsoft Update Catalog is a website built for humans, not
a queryable data source.

**Evaluated alternatives (verified):**

| Option | Actual status | Why it is not sufficient alone |
|---|---|---|
| `wsusscn2.cab` | Official, Microsoft-signed, monthly | Microsoft does not publish the schema ("subject to change"), and there is documented lag of days to weeks before the newest CU is included — incompatible with our value proposition |
| WSUS server-sync protocol ([`microsoft/update-server-server-sync`](https://github.com/microsoft/update-server-server-sync)) | Real SOAP protocol, official Microsoft repo, can query Microsoft Update without a WSUS server | It is a .NET library; requires reimplementing the SOAP client in Go |
| Scraping the catalog | What the whole community does | Fragile against any HTML change |

**Reference prior art — how adavak solves it (verified in `Update-Meta4.ps1`):** it scrapes
`Search.aspx`, `DownloadDialog.aspx` (POST) and `ScopedViewInline.aspx`, plus the
`support.microsoft.com` update history pages to map build↔KB, using regex over raw HTML.
**But that scraping does not run on the user's machine:** the result is materialized into
`.meta4` files (Metalink, RFC 5854) committed to the repo, which `aria2c` then consumes.
Scraping is maintainer work; the user's run only reads a pre-generated index.


### Microsoft publishes the build↔KB map, and it caught five nulls

Finding the newest cumulative update for an edition looked like the hard part of generating the
catalog. It is not: `learn.microsoft.com/windows/release-health/` carries a table titled
*Enterprise and IoT Enterprise LTSB/LTSC editions* holding, per edition, the servicing option,
availability date, mainstream and extended support end dates, the latest update with its KB as
a link, its date, and the resulting build. One table, everything the catalog's `servicing` and
`skus` blocks need, from Microsoft rather than from a tracker site.

Checking the committed catalog against it immediately paid for the trip:

| Field | Was | Microsoft publishes |
|---|---|---|
| 17763 revision | `null` | `9121` |
| 14393 revision | `null` | `9418` |
| 19044 support (Non-IoT / IoT) | `null` | `2027-01-12` / `2032-01-13` |
| 17763 support | `null` | `2029-01-09` |
| 14393 support | `null` | `2026-10-13` |

The KB numbers already in the catalog matched the table exactly, so only the derived values
were missing. Two consequences worth recording separately:

**`B` and `D` are not interchangeable.** The update type column distinguishes `2026-08 B`, the
Patch Tuesday security release, from `2026-07 D`, an optional preview. A generator that takes
the newest row rather than the newest `B` row would ship a preview build to everyone. There are
also out-of-band rows. **Only `B` may be selected.**

**LTSB 2016 leaves support on 2026-10-13**, seven weeks from this writing, which nothing in the
codebase would have announced. `TestExpiredEditionsAreFrozen` now fails on the day any edition
passes its date without a lifecycle block — a deliberate tripwire, since the calendar is the
only thing that signals the moment and the consequence of missing it is the pipeline warning
that a frozen edition looks out of date forever.
### Decision: pre-generated index, maintainer-side scraping

1. **`cmd/kintsugi-catalog`** — separate maintainer binary. Scrapes and generates
   `catalog.json` (KB, build.revision, URLs, SHA256, size) for the 4 MVP editions.
2. **Runs in CI**, not on the user's machine. If Microsoft changes the HTML, one of our jobs
   breaks — nobody's install does.
3. **The TUI consumes `catalog.json`** from GitHub Releases (a few KB), with the last known
   copy **embedded in the binary** as an offline fallback.
4. Later, replace the scraper's internals with the server-sync protocol without changing
   anything user-facing: **`catalog.json` is the contract**.

**Derived benefit:** pinning each package's SHA256 in the index extends the non-negotiable
rule from §4 ("always verify the hash") to updates, not just the ISO.



### The early pass belongs to `combined`, and only to it

Two of the five editions have been serviced; both are on the `combined` strategy, where the
servicing stack ships inside the cumulative update. The other three are `separate`: the stack
arrives as its own package at `apply_order` 1, ahead of the update. That path had never run, and
preparing LTSB 2016 surfaced why it would not have.

The main OS is traversed twice. The reason, in the orchestrator's own words, is "to let a
combined SSU+LCU install its servicing-stack half and then use it" — the chicken-and-egg that
produces `0x800F0823` and the retry. **A separate edition has no such problem**: its stack is
already installed by the time the cumulative update is applied, one package earlier. The early
pass has nothing to do there.

Running it anyway has two possible outcomes and neither is useful. Either DISM silently
re-applies packages already in the image, or it raises **`0x800F081E`** — `CBS_E_NOT_APPLICABLE`,
which Microsoft documents as meaning a requirement is missing *or* "the files that are already
installed are already of a higher version than the ones that are pending". That is a precise
description of re-applying a cumulative update to an image that already has it, and it is not in
the tolerated set, so it would abort the run after roughly half an hour of work.

This is not speculative surgery ahead of a measurement. The measurement worth making is whether
the separate chain services an image correctly; whether a redundant re-application errors is a
question about a step that should not happen. So the early pass is now conditional on the
strategy, which is what rule 2 always said: **the strategy decides.**

That corrects a claim this document and `catalog.go` both carried — that `PatchStrategy` was
descriptive metadata only. Ordering genuinely does come from `apply_order` and a new chain shape
still needs no code change. What the strategy decides is the shape of the traversal, and that
distinction is now written where both readers will find it.

**Still unmeasured, and the point of the LTSB 2016 run:** whether the separate chain services
correctly at all, whether `0x800F0823` stays absent as it should when the stack is not combined,
and whether a 2016 image services cleanly under a 26100 DISM. That last one is documented as the
supported direction — newer DISM services older images, never the reverse — and is exactly what
`min_dism_build` records.

#### The separate strategy works, and it settles what causes `0x800F0823`

LTSB 2016 was serviced on 8 September 2026: the first run on the separate strategy, and the
oldest media this pipeline has touched — RTM from July 2016, `ServicePack Build 0`, taken to
`.9418`. A ten-year gap. Phase 1 completed in **3h37m54s** with exit code 0, a clean mount table,
and **zero occurrences of every documented error code**.

**That result corrects the explanation this file carried.** Rule 11 said how often `0x800F0823`
fires tracks how old the media is, on the evidence of LTSC 2021 firing four times out of four
and LTSC 2024 firing none. LTSB 2016 has *twice* LTSC 2021's gap and fired none either — so
media age was a confound, and the real variable is the strategy. A combined package installs its
own servicing-stack half and then needs it; a separate chain applies the stack as its own package
first, and the chicken-and-egg never arises. The retry is a combined-strategy mechanism.

**The cost profile is not uniform, and two failed predictions are why that is worth writing
down.** Estimating this run first as shorter than LTSC 2024 and then, after seeing WinRE, as
several times longer, both missed — because different steps scale with different things:

| Step | LTSC 2024 | LTSB 2016 | Factor |
|---|---|---|---|
| Apply packages to `install.wim` | 52m43s | 56m44s | **1.1×** |
| `/StartComponentCleanup` | 9m12s | **1h24m48s** | **9.2×** |
| Unmount with `/Commit` | 47m36s | 44m2s | 0.9× |
| Phase 1 total | 1h59m15s | 3h37m54s | 1.8× |

Applying packages scales with the size of the update — and LTSB 2016's cumulative update is
*smaller* at 1.8 GB against 4.75 GB, which is why that step barely moved. Committing scales with
the image being written, and the 2016 image is smaller. **Cleanup scales with accumulated
component history**, and ten years of superseded components is a different problem from two. That
single step is the whole difference between the two runs.

The practical consequence for the preflight: an estimate must come from the edition, not from a
constant, and the number that predicts it is the age of the media rather than the size of the
download the user is watching.
### Four ways to fetch the wrong package, all of which install cleanly

Writing the generator turned out to be less about scraping than about refusing to guess. A KB
number does not identify a file. Every one of these was found by running the tool against the
committed catalog, and every one produces a package that downloads, verifies against its own
hash, passes its Authenticode check and installs without complaint:

**One KB, two Windows versions.** KB5121003 is published for Windows 11 24H2 *and* 25H2, in
x64 and arm64 — four rows. Matching on architecture alone picks 26200 packages for 26100 media
half the time. The same shape appears on Windows 10, where 21H2 and 22H2 share a KB.

**One KB, two packagings.** KB5120249 is published for x64 21H2 twice: as "Cumulative Update",
a `.msu`, and as "Dynamic Cumulative Update", a `.cab`. Both are that month's update for build
19044. Only the `.msu` is what `Add-WindowsPackage` takes, and nothing outside the title says
which is which — the extension appears only after the download dialog is fetched.

**One KB, client and server.** KB5043080 is published as "Windows 11 Version 24H2" and as
"Microsoft server operating system version 24H2". Both carry the version label. The older
"Windows Server 2016" naming carried no client version and fell out of every query by accident,
which made this look solved when it had simply never been tested.

**One update, several languages.** Search results come back with localised titles on some
requests — "2026-x64 tabanlı Sistemler için Windows 10 Version 21H2 08 Toplu Güncelleştirmesi"
is the same update as its English row, with the same architecture and version label. A lookup
ties against a translation of itself.

So `Select` refuses ambiguity rather than resolving it by position, and every rejection names
what it saw. The failure to be afraid of here is not an error, it is a plausible answer.

**The catalog is also not deterministic.** One run failed to resolve KB5120238 while the
identical query immediately before and after returned the row. Asking for English explicitly
did not fix it, so the search is retried three times. This is the concrete reason the daily
canary in the section above is not optional: an intermittently missing row looks exactly like a
withdrawn update.

**It reports rather than writes.** Every field is compared against the committed catalog and
the differences printed. A month's update is a reviewed diff, not a file that changed itself —
the cost of being wrong is a two-and-a-half-hour build that produces the wrong disc.

Verified end to end: every revision, KB, date, support window, filename and hash in the
committed catalog matches what Microsoft publishes.
### Validation — never trust the scrape blindly

**CI side, before publishing the catalog (if any check fails, nothing is published and an
alert is raised):**
- The new catalog must carry all 4 editions. None may be missing its KB.
- **No revision may go backwards.** If 26100 goes from `.2033` to `.1742`, the scrape is
  broken or read a stale row → abort.
- Each package's size must be within a sane range (~100 MB – 8 GB). A 4 KB "package" is an
  error page, not an `.msu`. Take the size from the download's `Content-Length`, **not from
  the catalog's "Size" column** — verified: that column reports the *sum* of every file in
  the update (5376.4 MB for KB5121003 = 509 MB checkpoint + 4.75 GB LCU), so using it
  per-file would be wrong for every chained update.
- **URLs must belong to Microsoft download domains — and there is more than one host.**
  Verified against the live catalog: Windows 11 26100 packages come from
  `catalog.sf.dl.delivery.mp.microsoft.com` (paths under
  `/filestreamingservice/files/<guid>/public/`), while all three Windows 10 editions come from
  `catalog.s.download.windowsupdate.com` (paths under `/{c,d}/msdownload/update/software/`).
  Both are legitimate; an allowlist naming only one would reject a whole product family.
  Allow `*.delivery.mp.microsoft.com` and `*.download.windowsupdate.com`, and re-verify the
  host set whenever the scraper is touched.
- Reachability check on each URL (HEAD request), which also yields the authoritative size.
- **Hash availability is not uniform — verified against the live catalog.**
  `DownloadDialog.aspx` exposes `digest` (SHA1, base64) and `sha256` (base64) per file, but
  **`sha256` is empty for the Windows 10 editions** (KB5120249/5120238/5120418 all return
  blank) while populated for Windows 11 26100. Therefore:
  - Store SHA256 when published; always store SHA1, which is always present.
  - The SHA1 also appears as the hex suffix of the filename — confirmed identical — giving a
    free cross-check that the row was parsed correctly.
  - For editions without a published SHA256, CI must download once and compute it. Budget for
    that: it is the only case that moves gigabytes.
  - Never treat a missing SHA256 as "no verification": SHA1 plus the Authenticode signature
    check still gate the package.
- **Daily canary:** the scraper runs every day even when there is no new CU, purely to confirm
  it still works. That way we find out it broke at a calm moment, not the day someone needs it.

**Client side, before using the catalog:**
- `schema_version` field: if it is newer than the binary understands, show "update Kintsugi"
  instead of failing in a confusing way.
- If the remote catalog is **older** than the embedded copy, use the embedded one.
- `generated_at` field: if older than ~60 days, show a visible warning in the preflight ("the
  catalog is N days old, a newer CU may exist") — informational, not blocking.
- **Verify the Authenticode signature of the downloaded `.msu`** (`WinVerifyTrust`), not just
  the hash. This is the strongest safety net in the design: even if scraping broke or the
  index were corrupted, a package not signed by Microsoft never enters the WIM. The hash
  protects against corruption; the signature protects against substitution.

---

## 24. Open items

- [x] ~~Define the version selector data structure~~ → §16
- [x] ~~Main TUI screen design (mockup/flow)~~ → §17
- [x] ~~Approve the final ISO naming convention~~ → §18 (approved)
- [x] ~~Define logging (format, location, verbosity)~~ → §19
- [x] ~~Async DISM parser architecture~~ → §20
- [x] ~~Define testing strategy (VMs + snapshots)~~ → §21
- [x] ~~Validate binary code signing~~ → §22 (decision: no certificate in the MVP)
- [x] ~~Confirm the Microsoft Update Catalog query method~~ → §23 (maintainer-side scraping,
      pre-generated index)
- [x] ~~Embedded or external catalog?~~ → §23 (both: external as source, embedded as fallback)

- [x] ~~Decide whether `/ResetBase` becomes conditional per build~~ → §8: the supported
      sequence never applies it to `install.wim` at all; `/ResetBase /Defer` is used only on
      `winre.wim` and `boot.wim`. The 26100 concern is moot.
- [x] ~~Define the `catalog.json` schema~~ → `docs/catalog.example.json`, populated with real
      verified data for all four MVP editions.

**Still open:**
- [ ] Capture real DISM output golden files (blocks Level 1 parser testing)
- [ ] Locate the separate SSU packages for 14393 and 17763 — they are *not* listed in the
      LCU's download dialog and need their own catalog search
- [ ] Confirm whether 19044 still needs any SSU handling, or whether the combined package is
      sufficient in all cases
- [ ] Choose a signing mechanism for `catalog.json` itself (minisign vs. relying on GitHub
      Releases HTTPS alone)
- [ ] Decide arm64 support for the MVP (recommendation: defer; the schema already allows it)


### Measured against a real medium (LTSC 2021, 2026-08)

Extracting the actual ISO corrected four assumptions in this document. All figures below come
from `dism /Get-WimInfo` on the real image, not from documentation.

**`install.wim` contains two editions, not one.** §3 claimed LTSC "usually ships as a single
edition, avoiding the multi-edition WIM problem". That is wrong:

| Index | Name | Expanded size |
|---|---|---|
| 1 | Windows 10 Enterprise LTSC | 13.55 GB |
| 2 | Windows 10 Enterprise N LTSC | 13.15 GB |

The N variant is the EU build without media playback components. The multi-edition problem is
therefore smaller than in consumer channels, but real. Microsoft's reference script services
every index, which would double both runtime and the servicing peak.

**Decision: service and export only the index the user selected.** Servicing the N edition to
produce an image nobody asked for doubles a forty-minute stage and enlarges the output. The
selected index is exported alone, which also shrinks the resulting ISO. The choice must be
explicit in the UI, since an image silently containing one edition instead of two is a
difference the user should see.

**`boot.wim` also carries two images** — WinPE (index 1) and Windows Setup (index 2). This is
expected and matches Microsoft's sequence, where index 2 is the one `setup.exe` is taken from.

**`setup.exe` exists twice, at different versions.** On the medium root it is 10.0.19041.1,
while `sources\setup.exe` is 10.0.19041.1266. The root file is a launcher stub; the copy step
in §8 targets `sources\setup.exe`. Copying to the wrong one would leave Setup mismatched in
exactly the way Microsoft warns about.

**`setuphost.exe` is not exclusive to 24H2.** It is present in the 19044 medium at version
10.0.19041.1253. The earlier note here misread Microsoft's script: what is gated on build
26100 or newer is *extracting it from `boot.wim`*, not the file existing at all.

**Boot manager paths must be searched, not assumed.** `efi\microsoft\boot\bootmgfw.efi` does
not exist on this medium. Microsoft's script scans recursively for `b*.efi` and matches by
filename for exactly this reason; hardcoding a path fails silently on media that place it
elsewhere.

**Disk implication.** One mounted index needs about 13.5 GB, and the export needs room for a
new `install.wim` beside the original. Servicing a single index keeps the peak near the §9
estimate; servicing both would not.

### First complete servicing run — measured 2026-08-18

The full sequence ran against real media for the first time and completed cleanly. Timings
below are from LTSC 2021 (19044.1288 base) receiving KB5120249, on a 7200 RPM SATA drive:

| Step | Duration |
|---|---|
| Mount install.wim | 1m13s |
| Copy winre.wim out of the mount | 7s |
| Mount winre.wim (nested) | 9s |
| Add cumulative update to winre.wim | 12m56s |
| Clean up winre.wim | 4s |
| Unmount winre.wim | 38s |
| Add cumulative update to install.wim (first pass) | **47m19s** |
| Add cumulative update to install.wim (final pass) | 6m35s |
| Clean up install.wim | 5m32s |
| Unmount install.wim | 2m17s |
| **Total** | **~77 minutes** |

**The estimate elsewhere in this document of "20-40 minutes" for patching was low.** One
edition, one architecture, one language takes over an hour before the ISO is even rebuilt, and
that is with the mount on a spinning disk. The UI must not promise a number it cannot keep;
quote a range and show elapsed time rather than a countdown.

**One step dominates.** Applying the cumulative update to install.wim is 70% of the run. Any
future optimisation belongs there and nowhere else.

**`0x800F0823` is normal, not exceptional.** It fired on *both* the WinRE and the main OS
passes. A combined SSU+LCU installs its servicing-stack half, then needs that half in place to
install the rest, and DISM says so plainly: "Try the command again." Microsoft's reference
script does not handle this, because its example starts from recent media. Ours starts from
November 2021 media receiving an August 2026 update — a gap of almost five years — and this is
what that gap produces. Retrying once resolves it; the retry is why the first pass costs 47
minutes rather than roughly half that.

**Still unverified.** Neither `0x8007007e` nor `0x800F0806` appeared in this run, so both
remain implemented from documentation alone. The former is documented for WinRE and WinPE and
may yet appear when boot.wim is serviced; the latter follows from adding optional components,
which this run did not do. Committing, exporting, servicing boot.wim, copying the media
binaries and rebuilding the ISO are all still untested — this run discarded its changes by
design.

### End to end: a serviced ISO, measured 2026-08-19

The complete sequence ran with changes committed and produced a bootable image. LTSC 2021
(19044.1288 base) receiving KB5120249, single index, on a 7200 RPM SATA drive.

| Phase | Duration |
|---|---|
| install.wim: mount, nested winre.wim, update ×2, cleanup | 1h20m |
| install.wim: **unmount with save** | **34m49s** |
| install.wim: export | 52s |
| boot.wim: both indices, update, cleanup, export | 32m |
| Copy serviced binaries onto the medium | 2s |
| Rebuild ISO with oscdimg | 1m37s |
| **Total** | **2h34m33s** |

**Committing costs fifteen times what discarding does.** The same unmount took 34m49s with
`/Commit` and 2m17s with `/Discard` in the earlier trial run. Writing a serviced 13.5 GB image
back is a first-class stage, not a formality, and any progress display must treat it as one —
a UI that shows "finishing up" for thirty-five minutes is lying.

**Exporting is nearly free by comparison:** 52 seconds to write 4.68 GB. It is a WIM-to-WIM
copy of already-compressed data, so its cost is bandwidth, not servicing.

**The image grows, and by a lot.** Despite dropping the N edition, running component cleanup
and exporting:

| | Before | After |
|---|---|---|
| install.wim | 3.79 GB (two editions) | 4.68 GB (one edition) |
| boot.wim | 612 MB | 564 MB |
| ISO | 4.56 GB | **5.45 GB** |

Five years of cumulative updates add roughly 900 MB to the finished ISO even after every size
reduction available. This must be stated up front rather than discovered: users expect
slipstreaming to save time, not to shrink anything, but a 20% larger ISO is still a surprise
worth pre-empting. Note `boot.wim` did shrink, which is `/ResetBase` doing its job there.

**`0x800F0823` fired on all four update applications** — WinRE, install.wim, and both boot.wim
indices. It is not an edge case for this class of input; it is what happens whenever the base
media is much older than the update. Without the retry the pipeline fails four times over.

**Proof the binary copy step worked.** The medium's Setup binaries were 10.0.19041.1266 and
.1253 before servicing and are 10.0.19041.7663 after, matching the revision KB5120249 produces.
This is the step Microsoft warns causes Setup to fail at install time when skipped, and it is
now verifiable by reading a version resource rather than by trusting that a copy happened.

**Still unverified.** `0x8007007e` and `0x800F0806` did not appear even once, including on
WinPE where the former is documented, so both remain implemented from documentation alone.
And the decisive test is still outstanding: **nothing has booted this ISO.** Structure and
versions are right; whether Windows Setup runs from it needs a VM.

### Dynamic Updates differ by product family — verified 2026-08

The first complete run silently skipped Dynamic Updates for LTSC 2021, because the catalog had
none for it. Searching properly turned up two facts that are not obvious from Microsoft's
documentation table alone:

**Windows 10 no longer receives a Setup Dynamic Update.** Searching for the product across the
whole catalog returns Setup DUs for Windows 11 only — 24H2, 25H2 and 26H1. Every Windows 10
release gets exactly one Dynamic Update, and all of them describe themselves as
`ComponentUpdate`, which is the Safe OS DU. So for the four Windows 10 editions there is one DU
to apply, into `winre.wim`, and nothing to expand onto the medium.

**For Windows 10, the title does not identify the package.** Windows 11 names them plainly —
"Safe OS Dynamic Update", "Setup Dynamic Update". Windows 10 calls both simply "Dynamic Update
for Windows 10 Version 21H2", and the only reliable discriminator is the Description field,
`ComponentUpdate` versus `SetupUpdate`, read from the ScopedViewInline page. A generator that
matches on titles alone will silently mis-classify Windows 10 packages.

**SHA256 availability is per package, not per product family.** An earlier note here concluded
that Windows 10 packages have no published SHA256, based on the cumulative updates. These
Dynamic Updates do publish one. The generator must check each package rather than assume by
edition.

Also added: 1607 and 1809 receive monthly Safe OS Dynamic Updates as well (KB5120246 and
KB5120247 for 2026-08), so LTSB 2016 and LTSC 2019 need them too. LTSB 2015 is out of support
and its final DU, if one exists, predates October 2025; it remains unpopulated pending a
search of the frozen catalog.

### Catalog-driven servicing — verified 2026-08-19

The orchestrator no longer takes a single `.msu` on the command line. It reads the edition from
the catalog and applies each package to the images that package declares as targets, in the
order the catalog fixes. Confirmed working on a corrected LTSC 2021 run:

```
=== apply packages to winre.wim ===
  applying KB5120249 (lcu)
  servicing stack updated by this package; retrying
  applying KB5120248 (safeos_du)
```

**This is where putting order in the data rather than in code finally pays.** A checkpoint
chain (26100), a one-time servicing-stack prerequisite (17763), a monthly standalone SSU
(14393) and a plain combined update (19044) are four different shapes, and from the
orchestrator all four are one sorted list. No branch anywhere compares an edition name.

The two cumulative passes over the main OS and WinPE are expressed as "apply the servicing
packages again, skipping the Dynamic Updates", because repeating a Safe OS package would be
wrong while repeating the cumulative update is the documented sequence.

**Timings for the corrected run**, which now includes the Dynamic Update the first run skipped:

| | First run | Corrected run |
|---|---|---|
| Total | 2h34m33s | **2h17m24s** |
| install.wim, first pass | 51m33s | 46m17s |
| install.wim, unmount with save | 34m49s | 28m31s |
| Exported install.wim | 4.68 GB | 4.80 GB |
| Final ISO | 5.45 GB | **5.57 GB** |

The image is larger because `winre.wim` now carries the Safe OS package it should have had.
The run was faster, which is variance on a spinning disk rather than an improvement — nothing
was optimised between the two.

`0x800F0823` fired again on all four applications. The Safe OS package itself applied first
time, so the retry is specific to the combined SSU+LCU rather than to `Add-Package` generally.

### Downloads resume rather than restart — DECISION

A real download failed mid-stream during the LTSC 2024 fetch: `unexpected EOF`, a dropped
connection. The downloader behaved correctly, leaving nothing partial behind, but that
correctness had a cost — 165 MB thrown away, and on the 4.75 GB cumulative update it would have
been far worse.

**Downloads now retry up to three times and resume from what is already on disk.** The servers
involved advertise `Accept-Ranges`, verified, so continuing is a matter of asking for the rest.

Three details are load-bearing:

- **The partial keeps a deterministic name and survives between runs.** An interrupted session
  resumes rather than restarts, which matters on a connection that drops and on a machine that
  loses power. The safety property was never "leave nothing behind" — it was "leave nothing
  that can be mistaken for a finished download", and a distinct `.partial` suffix preserves
  exactly that, since only the fully verified file ever gets the real name.
- **A hash mismatch is not retried.** Whatever is on disk is wrong and resuming from it would
  fail identically forever, so the partial is deleted and the error returned immediately. A
  short file, by contrast, *is* retried: that is the transient case resuming exists for.
- **A partial larger than the expected size is discarded**, since it belongs to something else
  and resuming past the end would verify the wrong bytes.

Verification reads the finished file back rather than hashing in flight. Hashing while
streaming is free on a fresh download but impossible after a resume, because the earlier bytes
were written by a previous attempt. One implementation that is correct either way beats two
that can diverge, and a single sequential pass is cheap against re-downloading gigabytes.

**A test caught a real bug here.** After a successful retry the function still returned the
first attempt's error, so a recovered download would have been reported as a failure. It passed
review and compiled; only exercising an actually-dropped connection exposed it.

### LTSC 2024 serviced end to end — measured 2026-08-26

The most complex edition completed cleanly: 2h42m31s, exit 0, a 6.88 GB ISO. Four code paths
ran for the first time — the checkpoint chain, the Safe OS Dynamic Update, the Setup Dynamic
Update expanded with `expand.exe`, and `setuphost.exe` extracted from `boot.wim`.

**Zero errors in the entire run.** Not one `0x800F0823`, against four on LTSC 2021. The
checkpoint is why: KB5043080 brings the servicing stack current before the cumulative update
lands, so nothing has to be retried. It is not merely a prerequisite to satisfy — it removes
the failure it exists to prevent.

The effect on WinRE is stark: **3m22s here against 14m6s on LTSC 2021**, for the same class of
work. A newer servicing engine with a two-year gap to close beats an older one with five.

| | LTSC 2021 | LTSC 2024 |
|---|---|---|
| Total | 2h17m | 2h42m |
| WinRE update | 14m6s | **3m22s** |
| install.wim first pass | 46m17s | 46m7s |
| Retries needed | 4 | **0** |
| ISO growth | 4.56 → 5.57 GB (+22%) | 4.77 → 6.88 GB (**+44%**) |

**The boot manager jumped branch, and this needs the boot test to settle.** The pristine ISO
carries `bootmgr.efi` and `bootx64.efi` at 10.0.26100.1041; after servicing they are
**10.0.28000.352** — a different build family. That is not an error on this side: the files came
out of the serviced `boot.wim`, where Microsoft's own cumulative update placed them, and copying
them onto the medium is the documented step. It also shows why the step exists, since leaving
the originals would pair a 26100.1041 boot manager with a serviced environment expecting newer.

Whether media boots with a boot manager from another branch is exactly the kind of question no
amount of reading answers. Flagged for the VM run.

**`0x8007007e` still has never appeared.** Two editions, six WinPE images serviced, zero
occurrences.

One of the two tolerances can be explained rather than merely observed: `0x800F0806` arises
when cleanup runs with operations pending, and pending operations come from adding optional
components or languages. Neither run added any, so its absence is the correct outcome rather
than luck. `0x8007007e` has no such explanation — Microsoft documents it as a known issue with
combined cumulative updates, and it simply did not occur.

**The real exposure is not the missing error but the untested handling.** Code that reacts to a
condition which never arises has never run, and could be wrong without anyone knowing. That is
now covered directly: `pkg/dism` drives a stand-in that prints a chosen code and exits non-zero,
proving a tolerated failure is reported rather than swallowed, that an untolerated code stays
fatal, and that tolerating something never turns a clean exit into a warning. Waiting for DISM
to produce a condition it may never produce was the wrong way to gain that confidence.
### Captured fixtures and what they do not cover

`pkg/dism/testdata` holds real DISM output captured by `internal/tools/dismcapture`, with the
exit code stored beside each capture. What they establish:

- Progress framing and percentage format, verified rather than assumed.
- The mount table output the Signal Guard parses, including the clean "No mounted images
  found." case.
- The **decimal** error form: a failing command prints `Error: 2`, not a hex code. The parser
  must accept both `Error: <decimal>` and `Error: 0x…`, since this document's tolerated-error
  list (§8) is written in hex.

What they do **not** cover, and must not be assumed from them:

- The two errors the pipeline deliberately tolerates, `0x8007007e` and `0x800F0806`. Producing
  either needs a real Windows image; the synthetic WIM has no `Windows` directory, so every
  `/Image:` operation against it fails early with `Error: 2` instead.
- Any output from a long-running servicing operation. The captured runs last seconds; a real
  LCU injection runs for tens of minutes and may pace its output differently.

Both gaps close on the first real servicing run and should be captured then.
