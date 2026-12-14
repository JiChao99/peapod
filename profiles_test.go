package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pinProfileHome redirects userArtifactRoot (and thus profilesRoot) into a
// temp dir for the duration of the test.
func pinProfileHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	return home
}

func sampleProfile() profileData {
	return profileData{
		Template:     "https://{host}/{lang}",
		ViewMode:     "mobile",
		UAPreset:     "iphone",
		ShareStorage: true,
		PrimaryOnly:  true,
		Record:       true,
		Diagnostics:  true,
		Pages: []profilePage{
			{Name: "primary", Vars: "host=example.com, lang=en-us", InjectJS: "document.body.dataset.qa = 'primary';", NetworkOffline: true, NetworkLatencyMs: 200, NetworkDownloadKbps: 1200, NetworkUploadKbps: 400, NetworkPreset: networkPresetCustom, ResW: 390, ResH: 844},
			{Name: "de", Vars: "host=example.com, lang=de", InjectJS: "document.body.dataset.qa = 'de';", ResW: 390, ResH: 844},
		},
	}
}

func TestProfileFileRoundTrip(t *testing.T) {
	pinProfileHome(t)
	want := sampleProfile()
	if err := writeProfileFile("qa", want); err != nil {
		t.Fatalf("writeProfileFile: %v", err)
	}
	got, err := readProfileFile("qa")
	if err != nil {
		t.Fatalf("readProfileFile: %v", err)
	}
	if got.Template != want.Template || got.ViewMode != want.ViewMode || got.UAPreset != want.UAPreset ||
		got.ShareStorage != want.ShareStorage || got.PrimaryOnly != want.PrimaryOnly || got.Record != want.Record || got.Diagnostics != want.Diagnostics || len(got.Pages) != 2 ||
		got.Pages[0].Vars != want.Pages[0].Vars || got.Pages[0].InjectJS != want.Pages[0].InjectJS || !got.Pages[0].NetworkOffline || got.Pages[0].NetworkLatencyMs != 200 || got.Pages[0].NetworkDownloadKbps != 1200 || got.Pages[0].NetworkUploadKbps != 400 || got.Pages[0].NetworkPreset != networkPresetCustom || got.Pages[1].ResH != 844 {
		t.Fatalf("round trip mismatch: %+v vs %+v", got, want)
	}
}

func TestListProfilesSortedAndFiltered(t *testing.T) {
	pinProfileHome(t)
	for _, n := range []string{"beta", "alpha"} {
		if err := writeProfileFile(n, sampleProfile()); err != nil {
			t.Fatalf("writeProfileFile(%q): %v", n, err)
		}
	}
	if err := os.MkdirAll(profilesRoot(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profilesRoot(), "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := listProfiles()
	if len(got) != 2 || got[0] != "alpha" || got[1] != "beta" {
		t.Fatalf("listProfiles = %v, want [alpha beta]", got)
	}
}

func TestProfileSaveSanitizesName(t *testing.T) {
	home := pinProfileHome(t)
	a := newApp()
	a.profileName = "a/b"
	a.saveProfile(a.profileName)
	want := filepath.Join(home, "Pictures", "Peapod", "profiles", "a_b.json")
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("sanitized file missing: %v", err)
	}
	if len(a.profiles) != 1 || a.profiles[0] != "a_b" {
		t.Fatalf("profiles = %v, want [a_b]", a.profiles)
	}
	if a.profileSel != "a_b" {
		t.Fatalf("profileSel = %q, want a_b", a.profileSel)
	}
	if a.profileName != "a_b" {
		t.Fatalf("profileName = %q, want the sanitized selection", a.profileName)
	}
}

func TestApplyProfileFreeCanvas(t *testing.T) {
	pinProfileHome(t)
	a := newApp()
	p := sampleProfile()
	p.ViewMode = "free"
	if err := a.applyProfile(p); err != nil {
		t.Fatal(err)
	}
	if a.viewMode != "free" || !a.primaryOnly {
		t.Fatalf("free-canvas settings not restored: mode=%q primaryOnly=%v", a.viewMode, a.primaryOnly)
	}
}

func TestSaveLoadFormRoundTrip(t *testing.T) {
	pinProfileHome(t)
	a := newApp()
	a.template = "https://{host}/{lang}"
	a.viewMode, a.lastViewMode = "mobile", "desktop"
	a.uaPreset, a.uaCustom = "ipad", ""
	a.shareStorage, a.record, a.diagnostics = true, true, true
	a.configs = []*pageConfig{
		{id: "c1", vars: "host=a.com, lang=en", injectJS: "document.body.dataset.qa = 'en';", networkOffline: true, networkLatencyMs: 200, networkDownloadKbps: 1200, networkUploadKbps: 400, networkPreset: networkPresetCustom, resW: 400, resH: 900},
		{id: "c2", vars: "host=a.com, lang=de", injectJS: "document.body.dataset.qa = 'de';", resW: 400, resH: 900},
	}
	a.saveProfile("qa")

	// Scramble the form, then load the profile back.
	b := newApp()
	b.template = ""
	b.viewMode = "desktop"
	b.uaPreset = uaDefault
	b.configs = []*pageConfig{
		{id: "c1", resW: 1280, resH: 800},
		{id: "c2", resW: 1280, resH: 800},
		{id: "c3", resW: 1280, resH: 800},
	}
	b.profileSel = "qa"
	b.loadProfileIntoForm()

	if b.notice != trLang("zh", "notice.profilesLoaded", "qa") {
		t.Fatalf("notice = %q, want loaded", b.notice)
	}
	if b.template != a.template || b.viewMode != "mobile" || b.uaPreset != "ipad" ||
		!b.professionalMode || !b.shareStorage || !b.record || !b.diagnostics {
		t.Fatalf("form not restored: %+v", b.currentProfile())
	}
	if len(b.configs) != 2 {
		t.Fatalf("configs = %d, want 2", len(b.configs))
	}
	if b.configs[0].vars != "host=a.com, lang=en" || b.configs[0].injectJS != "document.body.dataset.qa = 'en';" || !b.configs[0].networkOffline || b.configs[0].networkLatencyMs != 200 || b.configs[0].networkDownloadKbps != 1200 || b.configs[0].networkUploadKbps != 400 || b.configs[0].networkPreset != networkPresetCustom || b.configs[0].resW != 400 || b.configs[0].resH != 900 {
		t.Fatalf("page 0 not restored: %+v", *b.configs[0])
	}
	if b.configs[0].id == "c1" || b.configs[0].id == b.configs[1].id {
		t.Fatalf("loaded rows need fresh unique ids, got %q/%q", b.configs[0].id, b.configs[1].id)
	}
	// lastViewMode must equal viewMode so the panel does not reseed resolutions.
	if b.lastViewMode != b.viewMode {
		t.Fatalf("lastViewMode = %q, want %q", b.lastViewMode, b.viewMode)
	}
	if b.resW != 400 || b.resH != 900 {
		t.Fatalf("seed res = %v×%v, want the profile's 400×900", b.resW, b.resH)
	}
}

func TestApplyProfileGuards(t *testing.T) {
	pinProfileHome(t)
	base := sampleProfile()

	count := func(n int) profileData {
		p := base
		p.Pages = make([]profilePage, n)
		for i := range p.Pages {
			p.Pages[i] = profilePage{Name: "p"}
		}
		return p
	}
	cases := []struct {
		name string
		p    profileData
	}{
		{"zero pages", count(0)},
		{"eleven pages", count(11)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := newApp()
			before := len(a.configs)
			if err := a.applyProfile(c.p); err == nil {
				t.Fatal("want invalid-page-count error")
			}
			if len(a.configs) != before {
				t.Fatalf("form must be untouched on error: %d rows", len(a.configs))
			}
		})
	}

	a := newApp()
	p := count(2)
	p.UAPreset = "nokia-3310"
	p.ViewMode = "tablet"
	p.Pages[0].ResW = 10  // below range
	p.Pages[0].ResH = 9e4 // above range
	p.Pages[1].ResW = 0   // unset falls back to the seed
	p.Pages[1].ResH = 0
	if err := a.applyProfile(p); err != nil {
		t.Fatalf("applyProfile: %v", err)
	}
	if a.uaPreset != uaDefault {
		t.Fatalf("uaPreset = %q, want the default fallback", a.uaPreset)
	}
	if a.viewMode != "desktop" {
		t.Fatalf("viewMode = %q, want desktop fallback", a.viewMode)
	}
	if a.configs[0].resW != 200 || a.configs[0].resH != 3840 {
		t.Fatalf("res not clamped: %v×%v", a.configs[0].resW, a.configs[0].resH)
	}
	if a.configs[1].resW != 1280 || a.configs[1].resH != 800 {
		t.Fatalf("unset res should inherit the seed: %v×%v", a.configs[1].resW, a.configs[1].resH)
	}
}

func TestProfileNetworkConditionsRoundTripAndValidation(t *testing.T) {
	pinProfileHome(t)
	a := newApp()
	a.configs[0].networkOffline = true
	a.configs[0].networkLatencyMs = 300
	a.configs[0].networkDownloadKbps = 1200
	a.configs[0].networkUploadKbps = 600
	a.saveProfile("network")

	b := newApp()
	b.profileSel = "network"
	b.loadProfileIntoForm()
	got := b.configs[0]
	if !got.networkOffline || got.networkLatencyMs != 300 || got.networkDownloadKbps != 1200 || got.networkUploadKbps != 600 {
		t.Fatalf("network conditions not restored: %+v", got)
	}

	before := b.configs[0]
	p := sampleProfile()
	p.Pages[0].NetworkLatencyMs = -1
	if err := b.applyProfile(p); err == nil {
		t.Fatal("negative network latency was accepted")
	}
	if b.configs[0] != before {
		t.Fatal("invalid profile partially replaced setup rows")
	}
}

func TestProfileEmptyNameAndMissingFile(t *testing.T) {
	pinProfileHome(t)
	a := newApp()
	a.profileName = "  "
	a.saveProfile(a.profileName)
	if a.notice != trLang("zh", "err.profilesName") {
		t.Fatalf("notice = %q, want empty-name error", a.notice)
	}

	a.profileSel = ""
	a.loadProfileIntoForm()
	if a.notice != trLang("zh", "err.profilesPick") {
		t.Fatalf("notice = %q, want pick-first error", a.notice)
	}

	a.profileSel = "ghost"
	a.loadProfileIntoForm()
	if !strings.Contains(a.notice, trLang("zh", "err.profilesRead", "")) {
		t.Fatalf("notice = %q, want read-failure error", a.notice)
	}
}

func TestDeleteProfile(t *testing.T) {
	pinProfileHome(t)
	if err := writeProfileFile("gone", sampleProfile()); err != nil {
		t.Fatal(err)
	}
	a := newApp()
	a.profiles = listProfiles()
	a.profileSel = "gone"
	a.deleteProfile()
	if _, err := os.Stat(profilePath("gone")); !os.IsNotExist(err) {
		t.Fatalf("file still present: %v", err)
	}
	if a.profileSel != "" || len(a.profiles) != 0 {
		t.Fatalf("sel=%q profiles=%v, want cleared", a.profileSel, a.profiles)
	}
	if a.notice != trLang("zh", "notice.profilesDeleted", "gone") {
		t.Fatalf("notice = %q, want deleted", a.notice)
	}
}

// TestRequestSaveProfileOverwriteGate checks that a new name saves directly
// while an existing name opens the confirm modal and leaves the file untouched
// until the overwrite is confirmed.
func TestRequestSaveProfileOverwriteGate(t *testing.T) {
	pinProfileHome(t)
	a := newApp()
	a.template = "https://first.example"
	a.requestSaveProfile("qa")
	if a.profileOverwriteOpen {
		t.Fatal("new name must save directly, without the overwrite modal")
	}
	if _, err := os.Stat(profilePath("qa")); err != nil {
		t.Fatalf("first save missing: %v", err)
	}

	// Same name again: the gate opens and the stored profile stays unchanged.
	a.template = "https://second.example"
	a.requestSaveProfile("qa")
	if !a.profileOverwriteOpen || a.profileOverwriteName != "qa" {
		t.Fatalf("overwrite gate = %v/%q, want open for qa", a.profileOverwriteOpen, a.profileOverwriteName)
	}
	p, err := readProfileFile("qa")
	if err != nil || p.Template != "https://first.example" {
		t.Fatalf("profile changed before confirm: %+v err=%v", p, err)
	}

	// Confirming the modal saves over the old file.
	a.profileOverwriteOpen = false
	a.saveProfile(a.profileOverwriteName)
	p, err = readProfileFile("qa")
	if err != nil || p.Template != "https://second.example" {
		t.Fatalf("confirmed overwrite not applied: %+v err=%v", p, err)
	}

	// An empty name still errors without opening the gate.
	a.requestSaveProfile("   ")
	if a.profileOverwriteOpen || a.notice != trLang("zh", "err.profilesName") {
		t.Fatalf("empty name: gate=%v notice=%q, want closed + name error", a.profileOverwriteOpen, a.notice)
	}
}

func TestProfileRestoresCanvasLayout(t *testing.T) {
	pinProfileHome(t)
	a := newApp()
	a.viewMode = "free"
	p := sampleProfile()
	p.ViewMode = "free"
	width := 512.0
	p.Pages[0].Canvas = &profileCanvasLayout{Width: width, X: 40, Y: 60}
	p.Pages[1].Canvas = &profileCanvasLayout{Width: 333, X: 700, Y: 20}
	if err := a.applyProfile(p); err != nil {
		t.Fatal(err)
	}
	pages := []*pageRecord{
		{id: "p1", resW: 1280, resH: 800},
		{id: "p2", resW: 1280, resH: 800},
	}
	a.pages = map[string]*pageRecord{"p1": pages[0], "p2": pages[1]}
	a.order = []string{"p1", "p2"}
	a.mu.Lock()
	a.ensureCanvasLayoutLocked(pages)
	got1 := a.canvasWidths["p1"]
	pos2 := a.canvasPos["p2"]
	a.mu.Unlock()
	if got1 != width || pos2 != [2]float64{700, 20} {
		t.Fatalf("restored layout = width %v pos %v, want %v and [700 20]", got1, pos2, width)
	}
	// Saving the profile preserves the live canvas arrangement by page order.
	a.status = "running"
	a.canvasPos["p1"] = [2]float64{11, 22}
	saved := a.currentProfile()
	if saved.Pages[0].Canvas == nil || saved.Pages[0].Canvas.X != 11 || saved.Pages[0].Canvas.Y != 22 || saved.Pages[0].Canvas.Width != width {
		t.Fatalf("saved canvas layout = %+v", saved.Pages[0].Canvas)
	}
}
