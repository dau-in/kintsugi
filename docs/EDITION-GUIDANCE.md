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
| TPM / Secure Boot / UEFI / 4 GB (Windows 11) | Required | **Not required** |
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

## For English, the IoT image is a superset

The IoT ISO contains the Non-IoT edition as well — three editions on Windows 11 LTSC 2024,
two on Windows 10 LTSC 2021. So for `en-us` there is no reason to build from the Non-IoT image:
starting from IoT yields both, without the hardware requirements.

That inverts for every other language, since IoT images are published only in English. There
the per-language Non-IoT image is the base, and IoT is reached through `PID.txt` at install
time or an edition switch afterwards.

| Language | Base image | Gets IoT how |
|---|---|---|
| en-us | IoT | already inside |
| anything else | Non-IoT, that language | `PID.txt`, or edition switch after install |

**Older releases have no IoT variant at all.** LTSC 2019, LTSB 2016 and LTSB 2015 ship one
edition; ISOs labelled IoT for them differ only in the preinstalled key.
