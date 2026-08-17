package catalog

import (
	"path/filepath"
	"testing"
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
