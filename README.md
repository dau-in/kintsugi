# Kintsugi

Downloads a genuine Windows LTSC or LTSB image and slipstreams the current cumulative update
into it, so the disc installs a system that is already up to date.

A clean LTSC install is normally followed by hours of Windows Update — reconciling years of
components with the servicing stack that shipped on the disc, on whatever disk the machine has.
Kintsugi moves that work to a machine and a moment of your choosing, and the install finishes
with the current month's updates pending at most.

Measured on Windows 10 LTSB 2016: media from July 2016, brought to August 2026. A ten-year jump,
done once, offline.

---

## Status

**Pre-release. The pipeline works; the interface does not exist yet.**

Everything below runs today through maintainer tools in `internal/tools/` and
`cmd/kintsugi-catalog`, driven from a command line. The TUI those tools exist to serve is the
largest remaining piece of work.

Seven serviced ISOs have been built across four editions. Four have been installed and reported
working — three on physical hardware, one in a virtual machine. Both of Microsoft's patch
strategies are covered: `combined`, where the servicing stack ships inside the cumulative
update, and `separate`, where it arrives as its own package first.

| Edition | Build | Serviced | Installed |
|---|---|---|---|
| Windows 11 LTSC 2024 | 26100 | Non-IoT and IoT | Non-IoT only |
| Windows 10 LTSC 2021 | 19044 | Non-IoT | yes, physical |
| Windows 10 LTSB 2016 | 14393 | Non-IoT | yes, physical |
| Windows 10 LTSC 2019 | 17763 | not yet | — |
| Windows 10 LTSB 2015 | 10240 | x86, update installed at first boot | yes, physical (2 GB netbook) |

LTSB 2015 and LTSB 2016 are out of support. The 2015 disc exists as a last resort for hardware
nothing current runs on: its cumulative update cannot be applied offline at all, so it is
carried on the disc and installed on first boot (DESIGN.md explains why).

The committed catalog carries August 2026's updates. Refreshing it is blocked on a design
decision about out-of-band releases; [AGENTS.md](AGENTS.md) has the details.

---

## How it works

Five stages, each of which either proves its output or refuses to pass it on.

**Resolve.** Microsoft's release-health tables give the current build, KB and support dates per
edition; the Update Catalog gives the download URLs and digests. Both are scraped by a
maintainer-side generator in CI, never on a user's machine, and the result is `catalog.json` —
the contract everything downstream reads.

**Download.** Images come from mirrors (archive.org, NTriver Drive) and are trusted only by hash,
corroborated against an independent publisher where one exists; update packages come from
Microsoft. Everything is verified by reading the file back, and every `.msu` has its
Authenticode signature checked before it is injected.

**Inspect.** One ISO holds several editions as real WIM indices, and which index holds which
edition is a property of the disc. Measured, never assumed: on the LTSC 2024 IoT media, index 1
is the *Non-IoT* edition.

**Service.** Microsoft's documented 28-step sequence across three images — `install.wim`,
`boot.wim`, and the `winre.wim` nested inside the first — then component cleanup and export.

**Rebuild.** Setup binaries and boot manager files are copied out of the serviced `boot.wim`
onto the media, and `oscdimg` writes the ISO.

A full run takes between two and a half and four and a half hours depending on how old the media
is, and peaks at about 25 GB of disk.

---

## What it does not do

**It does not activate Windows.** Selecting an edition to deploy and licensing it are separate
matters, and this does only the first.

**It does not write USB drives.** Every other operation works on files, where the worst outcome
is a corrupt file. Writing a bootable USB means partitioning and formatting a whole disk, where
the worst outcome is the wrong disk. Use a tool built for that.

**It does not bundle `oscdimg.exe`**, which ships only with the Windows ADK and is not
redistributable. It is detected on the system instead.

**It does not remove components.** LTSC already ships without the Store, Cortana and the
provisioned consumer apps — that absence is what LTSC *is*. Debloat scripts aimed at the
consumer channel mostly find nothing here and risk a dependency for the rest. What it can do is
*configure* an image: `profiles/` holds settings written into the image's own registry before
first boot, every one reversible from the running system. `profiles/lowmem-hdd` is the one that
exists so far, for 2 GB machines on spinning disks.

---

## Documentation

| | |
|---|---|
| [docs/DESIGN.md](docs/DESIGN.md) | Every decision and the reasoning behind it, including the ones that turned out wrong and why |
| [docs/EDITION-GUIDANCE.md](docs/EDITION-GUIDANCE.md) | IoT versus Non-IoT, support windows, and when to talk someone out of LTSC entirely |
| [docs/SETUP.md](docs/SETUP.md) | What a working machine needs |
| [docs/catalog.example.json](docs/catalog.example.json) | The catalog format, with real data |

`DESIGN.md` is append-mostly: corrections are marked rather than deleted, because knowing that
an assumption was held and then disproved is worth more than a tidy document.

---

## Scope

Windows 10 LTSB 2016, LTSC 2019, LTSC 2021 and Windows 11 LTSC 2024. Consumer editions and
legacy Windows are out of scope for now; the reasons are in DESIGN.md §3 and §13.

## Building

Go 1.26.6, no dependencies.

```
go build ./...
go test ./...
```

Building a disc needs more: Windows, an elevated session, and the Windows ADK Deployment Tools
for `oscdimg`. [docs/SETUP.md](docs/SETUP.md) covers the machine, and the order the tools in
`internal/tools/` run in.

## Contributing

Contributions are welcome, from people and from coding agents. [CONTRIBUTING.md](CONTRIBUTING.md)
says how changes are made and reviewed; [AGENTS.md](AGENTS.md) holds the rules every change
follows and is what an agent working in this repository reads first.

## License

[Apache License 2.0](LICENSE). Contributions are accepted under the same license, as its
section 5 provides.
