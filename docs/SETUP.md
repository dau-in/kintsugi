# Setting up a machine

What a working copy needs beyond the repository, and how a disc is built with it. First written
after moving the project between machines, because what a fresh clone lacks is invisible until
it is missing.

---

## The toolchain

| Tool | Version in use | Needed for |
|---|---|---|
| **Go** | 1.26.6 — pinned in `go.mod` | everything; the module has no dependencies |
| **Git** | any | — |
| **Windows ADK**, Deployment Tools feature | ADK 10.1.28000.1 (DISM 10.0.28000.1) | servicing and inspecting discs only |
| **7-Zip** | 26.02 | extracting an ISO to a media folder |
| **Node** | 26.7 | optional — used for surgical edits to `catalog.json` |

**Only Go and Git are needed to work on the code.** The TUI, the catalog package, the DISM
parser and its golden-file tests all build and pass with nothing else installed. The ADK is a
several-gigabyte install that only earns its place the day an image is actually serviced.

The ADK is the one with a real constraint: install the **Deployment Tools** feature, which
provides both `dism.exe` and `oscdimg.exe`. Use the ADK copy rather than the one in
`C:\Windows\System32` — `pkg/iso.Detect` prefers it for a reason. DISM services images at or
below its own build, never above, so a newer ADK is always the safer side of that line.

`oscdimg.exe` is not redistributable and must never be bundled; detect it and guide the user to
the ADK instead.

---

## What `git clone` does not bring

**`bin/`** is ignored and rebuilt:

```
for %d in (internal\tools\*) do go build -o bin\%~nxd.exe .\internal\tools\%~nxd
go build -o bin\kintsugi-catalog.exe .\cmd\kintsugi-catalog
```

Rebuild these after any change to `catalog.json`'s shape. The loader uses
`DisallowUnknownFields`, so a binary built before a field existed refuses the catalog outright,
and the error names the catalog while the fault is the binary.

The operational rules are committed, in `AGENTS.md`, and `CLAUDE.md` imports them. Anything
about one person's own machine belongs outside the repository: `.git/info/exclude` already
suits `.claude/` and `*.local.md`.

---

## The working directory

Kept off the system drive and outside the repository. Roughly 111 GB at its fullest, of which
very little is precious:

```
<work>/
  iso/            source ISOs downloaded from archive.org, verified by hash
  packages/       .msu and .cab update packages, hash- and signature-verified
  media-<build>/  an ISO extracted with 7-Zip; servicing modifies this in place
  scratch-*/      DISM mount points — empty between runs, safe to delete
  *.iso           the built output
  *.log           one per run; the record a timing or an error code comes from
```

**Only the built ISOs and the source ISOs are worth preserving.** The `media-*` folders are
regenerated in minutes by re-extracting, and `scratch-*` is nothing at all. Deleting both
recovers about half the space.

Peak usage measured at **~25 GB for one edition**, on top of whatever the ISOs occupy. A 256 GB
NVMe holds one edition's run comfortably and the full archive not at all.

---

## Elevation

DISM refuses to mount an image without elevation, and a servicing run is hours long, so runs go
through a scheduled task rather than a UAC prompt per command:

```
schtasks /Create /TN KintsugiElevated /SC ONCE /ST 00:00 /RL HIGHEST ^
  /TR "<repo>\bin\elevated-task.cmd"
schtasks /Run /TN KintsugiElevated
```

**Elevating from inside a packaged app is not enough.** A process started by an MSIX-packaged
host — the Claude desktop app is one — inherits its registry silo even through a UAC prompt, and
inside it every `reg load` fails with "The filename or extension is too long" (error 206). DISM
reports the same failure as error 87 the first time it needs the image's registry, which is
applying the first package to `winre.wim`. Measured 2026-10-21: it failed identically for a 10240
hive, a hive copied alone without its logs, and the host's own `Default\NTUSER.DAT`, and the
same script then ran cleanly from an elevated terminal the user opened. Mounting works either
way, so the failure arrives minutes into a run rather than at the start. Launch runs from an
ordinary elevated terminal or through the task above.

`bin/elevated-task.cmd` is the payload, rewritten for each job and left as `exit /b 0` between
jobs. The task is registered once, with one prompt, and runs elevated thereafter. **Delete it
when the project is finished** — a standing scheduled task that runs a rewritable script at
highest privileges is not something to leave behind.

Task Scheduler runs tasks below normal priority by default. Measured once: mounting the same
`install.wim` took 4m51s through the task against 2m07s from a terminal. It has not been
changed, only noticed.

---

## Building a disc

The tools run in this order, all from the repository root. The edition, SKU, architecture and
language select one image in the catalog; these are the values of the LTSB 2015 x86 build.

```
bin\fetchimage.exe  -edition win10-ltsb-2015 -sku non-iot -arch x86 -language es-es -out <work>\iso
bin\fetchpkg.exe    -edition win10-ltsb-2015 -arch x86 -out <work>\packages-10240-x86
```

Both verify what they download and keep a partial file for resuming. Extract the ISO to
`<work>\media-<build>-<arch>` (mount it and copy, or use 7-Zip), then, elevated:

```
bin\inspectmedia.exe -media <work>\media-10240-x86
```

**An image whose `contents` are not in the catalog cannot be serviced** (rule 12). Record what
inspection shows, comparing `EditionID` rather than the display name, before going on.

```
bin\service.exe -media <work>\media-10240-x86 -catalog docs\catalog.example.json ^
  -edition win10-ltsb-2015 -sku non-iot -arch x86 -language es-es ^
  -packages <work>\packages-10240-x86 -work <work>\scratch -commit -phases install,boot,media
bin\service.exe ... -phases iso -out <work>\<name>.iso
```

Without `-commit` every mount is discarded, which makes a dry run of the whole sequence. A
profile, when one is wanted, runs between the `media` and `iso` phases; build the ISO once
before it and keep that one, since a profile changes the media in place:

```
profiles\lowmem-hdd\tune.cmd <work>\media-10240-x86 <work>\scratch [<apps dir>]
```

---

## Optional

`bx`, the Brave Search CLI, is used for research. It needs an API key that lives in
`%APPDATA%\brave-search\config.json` and therefore does not travel:

```
npm install -g @brave/brave-search-cli
bx config set-key <key>
```

PowerShell blocks the `.ps1` shim by default; the `.cmd` shim and Git Bash both work without
changing the execution policy.

---

## Confirming a machine is ready

```
go build ./...
go vet ./...
go test ./...
```

Five packages, all green. That is enough to work on everything except servicing.

For servicing, additionally: the ADK on `PATH` or at its default location, 7-Zip installed, and
about 25 GB free on the working drive.
