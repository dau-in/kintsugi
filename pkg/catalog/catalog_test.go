package catalog

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// examplePath is the catalog committed in docs/. Testing against the real file
// rather than a fixture means the schema and the data cannot drift apart
// silently.
var examplePath = filepath.Join("..", "..", "docs", "catalog.example.json")

func TestLoadExample(t *testing.T) {
	c, err := Load(examplePath)
	if err != nil {
		t.Fatalf("loading the committed catalog must succeed: %v", err)
	}
	if c.SchemaVersion != SupportedSchemaVersion {
		t.Errorf("schema version = %d, want %d", c.SchemaVersion, SupportedSchemaVersion)
	}
	if len(c.Editions) != 5 {
		t.Errorf("editions = %d, want 5 (the MVP catalog)", len(c.Editions))
	}
}

// TestMVPEditionsPresent pins the five editions the MVP commits to, so dropping
// one is a test failure rather than a silent regression.
func TestMVPEditionsPresent(t *testing.T) {
	c, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]int{
		"win11-ltsc-2024": 26100,
		"win10-ltsc-2021": 19044,
		"win10-ltsc-2019": 17763,
		"win10-ltsb-2016": 14393,
		"win10-ltsb-2015": 10240,
	}

	got := make(map[string]int, len(c.Editions))
	for _, e := range c.Editions {
		got[e.ID] = e.Build
	}
	for id, build := range want {
		if got[id] != build {
			t.Errorf("edition %s: build = %d, want %d", id, got[id], build)
		}
	}
}

// TestCheckpointPrecedesLCU guards the ordering rule that 24H2 depends on: the
// checkpoint cumulative update must be applied before the target LCU, or the
// servicing stack rejects it.
func TestCheckpointPrecedesLCU(t *testing.T) {
	c, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range c.Editions {
		var checkpoint, lcu int
		for _, p := range e.Packages {
			switch p.Kind {
			case KindCheckpointLCU:
				checkpoint = p.ApplyOrder
			case KindLCU:
				lcu = p.ApplyOrder
			}
		}
		if checkpoint != 0 && checkpoint > lcu {
			t.Errorf("%s: checkpoint applies at %d, after the LCU at %d", e.ID, checkpoint, lcu)
		}
	}
}

// TestSSUPrecedesLCU guards the equivalent rule for the pre-combined builds.
func TestSSUPrecedesLCU(t *testing.T) {
	c, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range c.Editions {
		var ssu, lcu int
		for _, p := range e.Packages {
			switch p.Kind {
			case KindSSU:
				ssu = p.ApplyOrder
			case KindLCU:
				lcu = p.ApplyOrder
			}
		}
		if ssu != 0 && ssu > lcu {
			t.Errorf("%s: SSU applies at %d, after the LCU at %d", e.ID, ssu, lcu)
		}
		if e.Strategy == StrategySeparate && ssu == 0 {
			t.Errorf("%s: declares the separate strategy but has no SSU package", e.ID)
		}
	}
}

// TestFrozenEditionIsMarked checks that the out-of-support edition carries the
// lifecycle data the UI needs to warn about it.
func TestFrozenEditionIsMarked(t *testing.T) {
	c, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range c.Editions {
		if e.ID != "win10-ltsb-2015" {
			continue
		}
		if !e.IsFrozen() {
			t.Fatal("win10-ltsb-2015 must be marked frozen: it is out of support")
		}
		if e.Lifecycle.SupportEnded == "" {
			t.Error("a frozen edition must carry its end-of-support date for the UI warning")
		}
		return
	}
	t.Fatal("win10-ltsb-2015 not found")
}

func TestRejectsForeignHost(t *testing.T) {
	cases := []struct {
		name string
		url  string
		ok   bool
	}{
		{"windows 11 host", "https://catalog.sf.dl.delivery.mp.microsoft.com/f/x.msu", true},
		{"windows 10 host", "https://catalog.s.download.windowsupdate.com/d/x.msu", true},
		{"lookalike domain", "https://microsoft.com.evil.example/x.msu", false},
		{"plain http", "http://catalog.s.download.windowsupdate.com/d/x.msu", false},
		{"unrelated host", "https://example.com/x.msu", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkHost(tc.url)
			if tc.ok && err != nil {
				t.Errorf("expected %s to be accepted, got: %v", tc.url, err)
			}
			if !tc.ok && err == nil {
				t.Errorf("expected %s to be rejected", tc.url)
			}
		})
	}
}

func TestRejectsNewerSchema(t *testing.T) {
	c := &Catalog{SchemaVersion: SupportedSchemaVersion + 1}
	if err := c.Validate(); err == nil {
		t.Error("a catalog from a newer schema must be rejected, not partially parsed")
	}
}

func TestRejectsGappedApplyOrder(t *testing.T) {
	e := Edition{
		ID: "test", MajorVersion: 11, Build: 26100, Strategy: StrategyCombined,
		Packages: []Package{
			{Kind: KindCheckpointLCU, ApplyOrder: 1, Targets: []string{"install"}},
			{Kind: KindLCU, ApplyOrder: 3, Targets: []string{"install"}},
		},
	}
	if err := e.validate(); err == nil {
		t.Error("a gap in apply_order must be rejected: the sequence would be ambiguous")
	}
}

// buildable returns an edition that passes validation apart from its packages.
func buildable(pkgs ...Package) Edition {
	return Edition{
		ID: "test", MajorVersion: 10, Build: 10240, Strategy: StrategySeparate,
		SKUs: map[string]SKU{"non-iot": {}},
		Images: []Image{{
			SKU: "non-iot", Arch: "x64", Language: "en-us", Filename: "test.iso",
			SizeBytes: 1, SHA1: "0", Sources: []Source{{URL: "https://example.com/test.iso"}},
		}},
		Packages: pkgs,
	}
}

// Each architecture is its own sequence: x86 starts again at 1 rather than
// continuing where x64 stopped.
func TestApplyOrderCountsPerArch(t *testing.T) {
	e := buildable(
		Package{Kind: KindSSU, Arch: "x64", ApplyOrder: 1, Targets: []string{"install"}},
		Package{Kind: KindLCU, Arch: "x64", ApplyOrder: 2, Targets: []string{"install"}},
		Package{Kind: KindSSU, Arch: "x86", ApplyOrder: 1, Targets: []string{"install"}},
		Package{Kind: KindLCU, Arch: "x86", ApplyOrder: 2, Targets: []string{"install"}},
	)
	if err := e.validate(); err != nil {
		t.Fatalf("two complete sequences must validate: %v", err)
	}

	e.Packages[3].ApplyOrder = 3
	if err := e.validate(); err == nil {
		t.Error("x86 numbered as a continuation of x64 must be rejected")
	}
}

func TestRejectsPackageWithoutArch(t *testing.T) {
	e := buildable(Package{Kind: KindLCU, ApplyOrder: 1, Targets: []string{"install"}})
	if err := e.validate(); err == nil {
		t.Error("a package with no architecture must be rejected: it could be applied to any image")
	}
}

func TestRejectsUnknownAndMixedTargets(t *testing.T) {
	unknown := buildable(Package{Kind: KindLCU, Arch: "x64", ApplyOrder: 1, Targets: []string{"instal"}})
	if err := unknown.validate(); err == nil {
		t.Error("a misspelt target must be rejected: the package would silently apply nowhere")
	}
	mixed := buildable(Package{Kind: KindLCU, Arch: "x64", ApplyOrder: 1, Targets: []string{"install", TargetFirstBoot}})
	if err := mixed.validate(); err == nil {
		t.Error("first_boot combined with an offline target must be rejected")
	}
}

// TestLTSB2015CumulativeUpdatesInstallAtFirstBoot pins the one routing that
// protects the host: applied offline, a 10240 cumulative update tries to
// replace the host's own SSShim.dll.
func TestLTSB2015CumulativeUpdatesInstallAtFirstBoot(t *testing.T) {
	c, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range c.Editions {
		if e.Build != 10240 {
			continue
		}
		for _, p := range e.Packages {
			if p.Kind == KindLCU && !slices.Equal(p.Targets, []string{TargetFirstBoot}) {
				t.Errorf("%s %s %s targets %v, want only %s", e.ID, p.Arch, p.KB, p.Targets, TargetFirstBoot)
			}
		}
	}
}

// TestPackagesForSeparatesArchitectures checks against the real catalog that
// an x86 run is handed x86 files and nothing else. The architecture is also in
// Microsoft's filename, which makes this checkable without trusting the field.
func TestPackagesForSeparatesArchitectures(t *testing.T) {
	c, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range c.Editions {
		for _, arch := range []string{"x64", "x86"} {
			for _, p := range e.PackagesFor(arch) {
				if !p.Populated {
					continue
				}
				if !strings.Contains(p.Filename, "-"+arch) {
					t.Errorf("%s: %s package %s is %s", e.ID, arch, p.KB, p.Filename)
				}
			}
		}
	}

	var e Edition
	for _, ed := range c.Editions {
		if ed.ID == "win10-ltsb-2015" {
			e = ed
		}
	}
	if got := len(e.PackagesFor("x86")); got != 2 {
		t.Errorf("win10-ltsb-2015 has %d x86 packages, want the SSU and the cumulative update", got)
	}
}

// TestImagesArePresent checks every edition can actually be built: without a
// base image the update packages have nothing to apply to.
func TestImagesArePresent(t *testing.T) {
	c, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range c.Editions {
		t.Run(e.ID, func(t *testing.T) {
			if len(e.Images) == 0 {
				t.Fatal("no images")
			}
			for _, im := range e.Images {
				algo, hash := im.BestHash()
				if hash == "" {
					t.Errorf("%s/%s/%s has no hash: an image from a mirror must be verifiable",
						im.SKU, im.Arch, im.Language)
				}
				t.Logf("%-11s %-5s %-6s %.2f GB  %s  corroborated=%v",
					im.SKU, im.Arch, im.Language,
					float64(im.SizeBytes)/(1<<30), algo, im.HashCorroborated)
			}
		})
	}
}

// TestIoTSKUPresentWhereItExists pins the SKUs that matter. IoT Enterprise LTSC
// is not a nicety: it carries a ten-year support window against Enterprise's
// five, and it is what many users actually run.
func TestIoTSKUPresentWhereItExists(t *testing.T) {
	c, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}

	withIoT := map[string]bool{"win10-ltsc-2021": true, "win11-ltsc-2024": true}

	for _, e := range c.Editions {
		t.Run(e.ID, func(t *testing.T) {
			if got := e.HasSKU("iot"); got != withIoT[e.ID] {
				t.Errorf("HasSKU(iot) = %v, want %v", got, withIoT[e.ID])
			}
			if !e.HasSKU("non-iot") {
				t.Error("every edition ships in a Non-IoT variant")
			}
			if withIoT[e.ID] {
				if _, ok := e.SelectImage("iot", "x64", "en-us"); !ok {
					t.Error("declares the IoT SKU but has no IoT image")
				}
			}
		})
	}
}

// TestSelectImageDoesNotGuess covers the rule that a missing combination is a
// question to ask, not something to substitute silently.
func TestSelectImageDoesNotGuess(t *testing.T) {
	c, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := find(c, "win10-ltsc-2021")
	if !ok {
		t.Fatal("win10-ltsc-2021 not found")
	}

	if _, ok := e.SelectImage("non-iot", "x86", "es-es"); !ok {
		t.Error("Spanish x86 should be available for LTSC 2021")
	}
	if _, ok := e.SelectImage("non-iot", "x86", "ja-jp"); ok {
		t.Error("an unavailable language must not fall back to another")
	}
	if _, ok := e.SelectImage("iot", "x86", "en-us"); ok {
		t.Error("an unavailable architecture must not fall back to another")
	}

	langs := e.Languages("non-iot", "x64")
	if len(langs) < 2 {
		t.Errorf("expected several languages for enterprise/x64, got %v", langs)
	}
	t.Logf("enterprise/x64 languages: %v", langs)
}

func find(c *Catalog, id string) (Edition, bool) {
	for _, e := range c.Editions {
		if e.ID == id {
			return e, true
		}
	}
	return Edition{}, false
}

// TestImageRejectsUnverifiable pins the rule that matters most for images: the
// bytes come from a mirror, so a missing hash is not a gap to fill in later, it
// is a reason to refuse the entry.
func TestImageRejectsUnverifiable(t *testing.T) {
	valid := Image{
		SKU: "non-iot", Arch: "x64", Language: "en-us",
		Filename: "x.iso", SizeBytes: 100, SHA1: "abc",
		Sources: []Source{{Host: "archive.org", URL: "https://example.org/x.iso"}},
	}
	if err := valid.validate(); err != nil {
		t.Fatalf("a well-formed image must validate: %v", err)
	}

	cases := map[string]func(Image) Image{
		"no hash":     func(i Image) Image { i.SHA1 = ""; i.SHA256 = ""; return i },
		"no sources":  func(i Image) Image { i.Sources = nil; return i },
		"no filename": func(i Image) Image { i.Filename = ""; return i },
		"no size":     func(i Image) Image { i.SizeBytes = 0; return i },
		"plain http": func(i Image) Image {
			i.Sources = []Source{{URL: "http://example.org/x.iso"}}
			return i
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			if err := mutate(valid).validate(); err == nil {
				t.Errorf("%s must be rejected", name)
			}
		})
	}
}

// TestImageHostIsNotRestricted documents a deliberate asymmetry: update packages
// must come from Microsoft hosts, images need not. The image is verified by
// hash, so pinning a host would only remove the ability to fall back.
func TestImageHostIsNotRestricted(t *testing.T) {
	i := Image{
		SKU: "non-iot", Arch: "x64", Language: "en-us",
		Filename: "x.iso", SizeBytes: 100, SHA1: "abc",
		Sources: []Source{{Host: "elsewhere", URL: "https://not-microsoft.example/x.iso"}},
	}
	if err := i.validate(); err != nil {
		t.Errorf("a non-Microsoft image host must be allowed when a hash is present: %v", err)
	}
	if err := checkHost("https://not-microsoft.example/x.msu"); err == nil {
		t.Error("update packages must still be restricted to Microsoft hosts")
	}
}

// TestRejectsDuplicateImage guards against the generator emitting the same disc
// twice, which would make selection a coin flip.
func TestRejectsDuplicateImage(t *testing.T) {
	im := Image{
		SKU: "non-iot", Arch: "x64", Language: "en-us",
		Filename: "x.iso", SizeBytes: 100, SHA1: "abc",
		Sources: []Source{{URL: "https://example.org/x.iso"}},
	}
	e := Edition{
		ID: "test", MajorVersion: 10, Build: 19044, Strategy: StrategyCombined,
		SKUs:     map[string]SKU{"non-iot": {}},
		Images:   []Image{im, im},
		Packages: []Package{{Kind: KindLCU, Arch: "x64", ApplyOrder: 1, Targets: []string{"install"}}},
	}
	if err := e.validate(); err == nil {
		t.Error("a duplicate image must be rejected")
	}
}

// TestIoTIndexIsNotOne is the regression test for the bug this field was added
// to prevent. The LTSC 2024 IoT disc carries Enterprise LTSC at index 1 and IoT
// Enterprise LTSC at index 2, both measured with DISM against the real media.
//
// Servicing index 1 there produces a Non-IoT install that looks entirely
// correct and loses five years of support, which is precisely the kind of
// failure nobody notices in time.
func TestIoTIndexIsNotOne(t *testing.T) {
	c, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}

	var e Edition
	for _, cand := range c.Editions {
		if cand.ID == "win11-ltsc-2024" {
			e = cand
		}
	}

	img, ok := e.SelectImage("iot", "x64", "en-us")
	if !ok {
		t.Fatal("no iot/x64/en-us image for LTSC 2024")
	}

	got, err := img.IndexFor("iot")
	if err != nil {
		t.Fatalf("IndexFor(iot): %v", err)
	}
	if got != 2 {
		t.Errorf("iot index = %d, want 2", got)
	}

	// The same disc also carries Non-IoT, which is why it cannot be treated as
	// an IoT-only image.
	if got, err := img.IndexFor("non-iot"); err != nil || got != 1 {
		t.Errorf("non-iot index = %d, %v; want 1, nil", got, err)
	}
}

// TestIndexForRefusesUninspectedImage pins the refusal. An image nobody has
// opened has an unknown layout, and defaulting to index 1 is the assumption
// that produces the wrong edition.
func TestIndexForRefusesUninspectedImage(t *testing.T) {
	img := Image{Filename: "unopened.iso"}
	if _, err := img.IndexFor("iot"); err == nil {
		t.Fatal("IndexFor must refuse an image with no recorded contents, not default to 1")
	}
}

// TestIndexForRefusesAbsentEdition covers the other half: the LTSC 2024 IoT
// disc has no Enterprise N LTSC on it, so neither disc is a superset of the
// other and asking for what is not there must fail rather than fall back.
func TestIndexForRefusesAbsentEdition(t *testing.T) {
	c, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range c.Editions {
		if e.ID != "win11-ltsc-2024" {
			continue
		}
		img, ok := e.SelectImage("non-iot", "x64", "en-us")
		if !ok {
			t.Fatal("no non-iot image")
		}
		if _, err := img.IndexFor("iot"); err == nil {
			t.Error("the Non-IoT disc carries no IoT edition; IndexFor must say so")
		}
	}
}

// TestContentsAgreeWithPublishedSKU guards the data rather than the code: an
// image published for a SKU it does not contain would be a catalog that
// contradicts itself, and the loader rejects it.
func TestContentsAgreeWithPublishedSKU(t *testing.T) {
	c, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range c.Editions {
		for _, img := range e.Images {
			if len(img.Contents) == 0 {
				continue
			}
			if _, err := img.IndexFor(img.SKU); err != nil {
				t.Errorf("%s: %v", img.Filename, err)
			}
		}
	}
}

// TestDotNetFollowsLCU pins the last third of rule 1. A .NET update applied
// before the cumulative update it depends on is the ordering mistake the rule
// exists to prevent, and it would only surface as a broken image hours later.
func TestDotNetFollowsLCU(t *testing.T) {
	c, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range c.Editions {
		var lcu, dotnet int
		for _, p := range e.Packages {
			switch p.Kind {
			case KindLCU:
				lcu = p.ApplyOrder
			case KindDotNet:
				dotnet = p.ApplyOrder
			}
		}
		if dotnet == 0 {
			continue
		}
		if lcu == 0 {
			t.Errorf("%s: carries a .NET update but no cumulative update", e.ID)
			continue
		}
		if dotnet < lcu {
			t.Errorf("%s: .NET at order %d precedes the LCU at %d", e.ID, dotnet, lcu)
		}
	}
}

// TestDotNetTargetsInstallOnly guards the other half. WinPE and WinRE carry no
// .NET Framework, so targeting them asks DISM to patch a component that is not
// in the image.
func TestDotNetTargetsInstallOnly(t *testing.T) {
	c, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range c.Editions {
		for _, p := range e.Packages {
			if p.Kind != KindDotNet {
				continue
			}
			if len(p.Targets) != 1 || p.Targets[0] != "install" {
				t.Errorf("%s: .NET targets %v, want [install] only", e.ID, p.Targets)
			}
		}
	}
}

// TestDotNetSkipsTheServicingPass documents why the two main-OS passes are not
// interchangeable: repeating .NET in the first one would apply it before the
// cumulative update completes.
func TestDotNetSkipsTheServicingPass(t *testing.T) {
	if KindDotNet.AppliesInSSUPass() {
		t.Error("the .NET update must not repeat in the servicing-stack pass")
	}
	if !KindLCU.AppliesInSSUPass() {
		t.Error("the cumulative update is exactly what the servicing-stack pass repeats")
	}
}

// TestExpiredEditionsAreFrozen is a deliberate tripwire.
//
// An edition past its support end date will never receive another update, and
// the pipeline must stop warning that its catalog entry looks stale. Nothing
// signals that moment except the calendar, so this test fails on the day it
// arrives and names what to do.
//
// LTSB 2016 is the near one: support ends 2026-10-13.
func TestExpiredEditionsAreFrozen(t *testing.T) {
	c, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}

	// An edition freezes when its last SKU leaves support, not its first. LTSC
	// 2021 Non-IoT ends in 2027 while IoT continues to 2032 on the same
	// cumulative updates; that edition must keep receiving them.
	today := time.Now().UTC()
	for _, e := range c.Editions {
		if e.IsFrozen() {
			continue
		}
		var dated, ended int
		var last string
		for sku, s := range e.SKUs {
			if s.SupportEnds == nil || *s.SupportEnds == "" {
				continue
			}
			ends, err := time.Parse("2006-01-02", *s.SupportEnds)
			if err != nil {
				t.Errorf("%s/%s: support_ends %q is not a date: %v", e.ID, sku, *s.SupportEnds, err)
				continue
			}
			dated++
			if today.After(ends) {
				ended++
				last = max(last, *s.SupportEnds)
			}
		}
		if dated > 0 && ended == dated {
			t.Errorf("%s reached end of support on %s for every SKU and is not marked frozen: "+
				"add a lifecycle block so staleness warnings stop firing on it", e.ID, last)
		}
	}
}
