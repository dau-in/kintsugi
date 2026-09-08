# Edition guidance

Content for the selector's detail panel. Users arrive at this tool having heard LTSC is
"lighter" or "more private", and both are false. The panel exists so people choose on facts
rather than on forum folklore, including talking them out of LTSC when it is wrong for them.

Facts here are drawn from Microsoft's lifecycle and activation documentation and from
massgrave.dev's LTSC guide, rewritten rather than copied. Anything stated as a difference
should be verifiable against one of those.

---

## Is LTSC the right choice?

**Usually not.** The honest default is the General Availability Channel — Home, Pro,
Enterprise. LTSC exists for machines whose function must not change for years: medical
equipment, industrial controllers, kiosks. It is not a consumer optimisation.

**Reasons to choose it**
- Annual feature upgrades are unwelcome.
- No preinstalled Store apps.
- Longer support on one build, which for Windows 10 is the main draw.

**Reasons to avoid it**
- Games and applications track the GA channel. Once a build leaves GA support, third-party
  support tends to follow, even though Microsoft keeps patching it.
- Some games require the Store and Xbox apps, which have to be installed by hand.
- A build is released roughly every three years, so newer hardware may not be fully supported
  by a two or three year old LTSC.
- Features added to GA in the meantime are absent.

**Two misconceptions worth contradicting directly**
- *"LTSC is faster."* It is not. There is slightly less background activity because Store apps
  are absent, and the same can be had on any edition by disabling background and startup apps.
- *"LTSC is more private."* No. The telemetry settings are identical to GA Enterprise.

---

## IoT versus Non-IoT

| | Non-IoT | IoT |
|---|---|---|
| Support window | 5 years | 10 years |
| Windows 10 LTSC 2021 | until 2027 | until 2032 |
| Windows 11 LTSC 2024 | until 2029 | until 2034 |
| Digital licence (HWID) | No | Yes |
| TPM / Secure Boot / UEFI / 4 GB (Windows 11) | Required | **Not required — see below** |
| Reserved Storage | Enabled | Disabled |
| Automatic Device Encryption (Windows 11) | Enabled | Disabled |
| Two simultaneous RDP sessions (Windows 11) | No | Yes |
| `$OEM$` folder support (Windows 10) | Yes | No |

**IoT is the default, and Non-IoT is a deliberate choice.** It is the better option for nearly everyone this tool serves, and doubly so on Windows 11:
it drops the TPM, Secure Boot and UEFI requirements outright, which is what makes LTSC 2024
installable on hardware Windows 11 otherwise refuses.

IoT Enterprise Subscription LTSC differs from IoT Enterprise LTSC only in supporting a
subscription licence.

**Older releases have no distinct IoT edition.** ISOs labelled IoT for LTSC 2019, LTSB 2016 and
LTSB 2015 differ only in the preinstalled key.

**And the five-versus-ten split is newer than LTSC itself.** It arrived with LTSC 2021.
Enterprise LTSB 2016 and LTSC 2019 were given the full ten years, which is why "Enterprise gets
five years" is a fair summary of what to choose today and a wrong statement about half the
catalog. From Microsoft's release-health tables:

| Edition | Released | Enterprise until | IoT until |
|---|---|---|---|
| LTSB 2016 | 2016-08-02 | **2026-10-13** | — |
| LTSC 2019 | 2018-11-13 | 2029-01-09 | — |
| LTSC 2021 | 2021-11-16 | 2027-01-12 | 2032-01-13 |
| LTSC 2024 | 2024-10-01 | 2029-10-09 | 2034-10-10 |

Note what that table makes obvious and a prose summary hides: **LTSB 2016 leaves support in
October 2026**, before LTSC 2021's Enterprise variant does. Recommending by release year alone
would put someone on the edition that expires first.

---

## Language, and how IoT is actually obtained

IoT ISOs are published in English only. That is a distribution decision, not an omission: those
images are OEM multi-edition builds where the manufacturer selects the edition at install time,
while the per-language ISOs come from volume licensing with one edition each.

So "IoT in Spanish" has a route rather than a dead end:

1. **During installation (Windows 11 24H2 and later).** A `PID.txt` file in the medium's
   `sources` folder names the edition, and Setup installs it directly. This is what lets the
   tool produce an IoT image in any language, which is not otherwise downloadable. The user must
   not choose "Previous version of the setup", which uses the old installer.
2. **After installation (any release).** Enter the edition's key on the Activation page and the
   edition changes in place.

The keys involved are **GVLKs** — Generic Volume License Keys, published by Microsoft:

| Edition | EditionID | GVLK |
|---|---|---|
| Windows 11 Enterprise LTSC 2024 / Windows 10 Enterprise LTSC 2021, 2019 | `EnterpriseS` | `M7XTQ-FN8P6-TTKYV-9D4CC-J462D` |
| Windows IoT Enterprise LTSC 2024 / Windows IoT Enterprise LTSC 2021 | `IoTEnterpriseS` | `KBN8V-HFGQ4-MGXVD-347P6-PDQGT` |

**A GVLK identifies an edition; it does not license one.** Microsoft states plainly that these
keys cannot activate a retail installation and require a KMS host. Selecting an edition to
deploy and activating it are separate matters, and this tool does only the first (§4).

---

## Naming, and why IoT comes first

The two variants are called **IoT** and **Non-IoT** throughout this project. Microsoft's own
names — "Enterprise LTSC" and "IoT Enterprise LTSC" — differ by one word in the middle, which
is exactly the kind of distinction a user skims past while choosing something they cannot
easily change afterwards. "Non-IoT" is not Microsoft's word, and it is used anyway because it
makes the choice visible.

**The catalog marks IoT as recommended**, and the interface should present it that way rather
than listing both as equals. The reasons are not marginal: twice the support window, no TPM,
Secure Boot or UEFI requirement on Windows 11, and digital licence support. Non-IoT remains
available for anyone who wants it, chosen rather than defaulted into.

**Where Non-IoT is genuinely better**, and the panel should say so rather than pretending IoT
wins on everything:

- **`$OEM$` folder support** exists on Non-IoT and not on Windows 10 IoT.
- **KMS licensing** works on Non-IoT throughout, while Windows 10 IoT only gained it after
  build 19044.2788.

Neither affects what this tool does, but both affect what a user may want to do afterwards.

## For English, the IoT image covers almost everything

The IoT ISO contains the Non-IoT edition as well, so for `en-us` it is the image to start from
in nearly every case. Measured with DISM against the real discs rather than assumed:

| LTSC 2024 disc | Index 1 | Index 2 | Index 3 |
|---|---|---|---|
| Non-IoT | Enterprise LTSC (`EnterpriseS`) | Enterprise **N** LTSC (`EnterpriseSN`) | — |
| IoT | Enterprise LTSC (`EnterpriseS`) | IoT Enterprise LTSC (`IoTEnterpriseS`) | IoT Enterprise Subscription LTSC (`IoTEnterpriseSK`) |

**"Almost" matters: the IoT disc has no N edition.** N editions ship without Windows Media
Player and related media features, and exist because the European Commission required them.
Someone who needs N can only get it from the Non-IoT disc, so both stay in the catalog and
neither is a superset of the other.

Note also that **index 1 on the IoT disc is Non-IoT**. Servicing it would hand someone
Enterprise LTSC when they asked for IoT — an install that looks correct in every respect and
loses five years of support. The catalog records each disc's layout for exactly this reason.

That inverts for every other language, since IoT images are published only in English. There
the per-language Non-IoT image is the base, and IoT is reached through `PID.txt` at install
time or an edition switch afterwards.

| Language | Base image | Gets IoT how |
|---|---|---|
| en-us | IoT | already inside |
| anything else | Non-IoT, that language | `PID.txt`, or edition switch after install |

**Older releases have no IoT variant at all.** LTSC 2019, LTSB 2016 and LTSB 2015 ship one
edition; ISOs labelled IoT for them differ only in the preinstalled key.

---

## Choosing between IoT and Non-IoT

The question is not "do you have a TPM". IoT does not forbid TPM or Secure Boot, it only stops
requiring them, so a machine that has both runs IoT perfectly well and keeps the longer support
window. Branching on hardware would send people to the weaker option for a reason that does not
apply.

**The right question is whether anything rules IoT out**, and that list is short:

- The N edition is needed, which only the Non-IoT disc carries
- `$OEM$` folder support is needed (Windows 10 only — see below)
- KMS licensing is needed on a Windows 10 build older than 19044.2788

Otherwise IoT, every time.

### Choosing Non-IoT does not survive HWID activation

Worth saying plainly, because it surprises people: **the digital licence does not exist for
Enterprise LTSC.** Activating by HWID therefore installs the IoT LTSC key first, which changes
the edition, and only then activates. massgrave documents this directly — "the IoTEnterpriseS
(LTSC) 2024 key will be used to activate the unsupported EnterpriseS (LTSC) 2024 edition".

So someone who selects Non-IoT and activates by HWID ends up on IoT regardless. That is not a
reason to remove the choice: KMS activates Enterprise LTSC directly, TSforge activates whatever
edition is present without converting anything, and a genuine volume licence is unaffected.
Non-IoT is meaningful for all of those, and for the N edition.

It is a reason to **say so at the point of choosing**, so nobody discovers it afterwards and
concludes the tool did something behind their back. The tool should never ask how someone
intends to activate; that is their business. It should only make sure the consequence is not a
surprise.

### The `$OEM$` exception, and why it inverts the recommendation

`$OEM$` is a folder placed at `\sources\$OEM$` on the media whose contents are copied to the
installed system, driving `setupcomplete.cmd` — the usual route for pre-activation and for any
post-install automation.

Windows disables `setupcomplete.cmd` when the edition's default key comes from the OEM channel,
excepting Enterprise editions. **Windows 10 IoT Enterprise LTSC was left out of that exception
list**, so it cannot run `setupcomplete.cmd` at all, while plain Enterprise LTSC can. Windows 11
IoT LTSC is unaffected; Microsoft fixed it there.

massgrave's own workaround is the part that inverts our default: **start from the Non-IoT
Windows 10 Enterprise LTSC disc**, because HWID activation will install the IoT key and change
the edition anyway. The user ends up on IoT LTSC *and* keeps `$OEM$` support.

This is the one documented case where the Non-IoT image is the better base for someone who
wants IoT, and it applies to LTSC 2021 only.

**Anti-cheat deserves care here, because it is easy to answer wrongly.** Secure Boot is a
firmware feature rather than an edition feature, and IoT supports it, so IoT is not the problem.
What some games and anti-cheat systems drop is support for **LTSC as a whole**, without
distinguishing variant. Someone whose priority is playing those games should be steered away
from LTSC entirely — which the guidance above already does — not from IoT toward Non-IoT.

## Getting IoT in a language other than English

Both routes keep the user's language. Neither requires installing language packs afterwards.

| Edition | Method | Result |
|---|---|---|
| Windows 11 LTSC 2024 | `PID.txt` written onto the medium | Setup installs IoT directly, in that language |
| Windows 10 LTSC 2021 | Enter the IoT key on the Activation page after installing | Edition changes in place; language untouched |

The Windows 11 route is the interesting one, because the tool builds the medium and can write
the file. Someone asks for IoT in Spanish, the Spanish Non-IoT image is serviced, the PID is
written, and the result installs IoT in Spanish on hardware without a TPM. That combination is
not downloadable anywhere.

**`PID.txt` is not new, but using it to pick an edition is.** The file itself has shipped on
Windows 10 media for a decade — measured on the LTSB 2016 disc, which carries both a
`sources\pid.txt` holding the GVLK `DCPHK-NFMTC-H88MJ-PFHPY-QJ4BJ` and an `ei.cfg` whose
`[EditionID]` is `EnterpriseS`. There the two have separate jobs: `ei.cfg` names the edition and
`pid.txt` supplies the key, so Setup installs one edition without asking and without prompting
for a product key.

What arrived with Windows 11 24H2 is `PID.txt` *deciding* the edition — entering an IoT key
selects IoT out of a multi-edition image. That is the route Windows 10 does not have, so Windows
10 uses the second one above. Changing edition there is a text field in Settings, not a
reinstall.

---

## What "not required" means, precisely

Microsoft publishes two tiers of minimum requirements for Windows IoT Enterprise: *preferred*,
which matches consumer Windows, and *optional*, intended for appliance-like devices. The
optional tier for **Windows 11 IoT Enterprise LTSC** is the operative one:

| Component | Preferred | Optional |
|---|---|---|
| Processor | 1 GHz, 2 cores | 1 GHz, 2 cores |
| Memory | 4 GB | **2 GB** |
| Storage | 64 GB, SSD | **16 GB; HDD, eMMC, SD or USB** |
| System firmware | UEFI | **BIOS** |
| TPM | 2.0 | **Optional** |
| Secure Boot | Enabled | **Optional** |
| DirectX | 12 | 10 or none |

Two things follow that a summary table elsewhere does not make obvious.

**BIOS is listed as acceptable firmware.** Windows 11 IoT Enterprise LTSC is not merely
installable without a TPM — it is specified to run on legacy BIOS. That is Microsoft's own
requirement document, not a workaround. It also means the BIOS boot path of a rebuilt ISO
matters for LTSC 2024 and not only for the Windows 10 editions, which an earlier note here got
wrong by reasoning from Non-IoT.

**The processor minimum is 1 GHz and two cores**, not a generation cut-off. There is a separate
supported-processor list referenced by footnote, but the stated minimum does not resemble the
consumer Windows 11 CPU restriction at all.

**And note where the requirement is enforced.** These are limits Windows Setup checks and
refuses to install against. Nothing here says IoT cannot *use* a TPM or Secure Boot: a machine
that has them runs IoT with them enabled, which is why hardware should never be the thing that
steers someone toward Non-IoT.

**The stray line in massgrave's table** — "also not required by IoT Enterprise 24H2 (Non-LTSC)"
— refers to a third product that is not in either column: the IoT variant of the General
Availability Channel. It receives feature updates like ordinary Windows 11 while also relaxing
the hardware bar, which makes it an option for someone who wants old hardware supported without
LTSC's drawbacks. It is out of scope here, but it explains why that line appears to belong to
neither column.

---

## When not to recommend IoT

Never, in practice — but two things should be said rather than acted on.

**`$OEM$` folder support is the only remaining technical reason to choose Non-IoT**, and it
applies to Windows 10 only. The other one listed in massgrave's table, KMS licensing being
unavailable to Windows 10 IoT before build 19044.2788, **does not survive contact with this
tool**: an image serviced here comes out far past that threshold, so the limitation cannot
apply to anything Kintsugi produces.

**Automatic Device Encryption is off by default on IoT**, and this is worth surfacing without
changing the recommendation. On an appliance that default is correct; on a laptop that might be
lost, someone may want encryption enabled from first boot. BitLocker can be turned on
afterwards either way, so this is something to know rather than something to decide between.

**The one genuine reason to take Non-IoT is contractual**: an organisation licensed for
Enterprise per seat. That is who the variant is sold to, and it is not a judgement the tool can
make for them. Hence recommended rather than enforced — the choice stays available and stays
theirs.

**Where an edition ships only one variant** — LTSC 2019, LTSB 2016, LTSB 2015 — that variant is
marked recommended too. A sole option flagged "not recommended" reads as a warning nobody
intended.
