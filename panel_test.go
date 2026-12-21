package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSetupRowCollapseHelpers covers the professional-mode setup row fold:
// rows default expanded, one row toggles independently, and the header's
// all-pages action folds and unfolds every row. Simple mode always stays open.
func TestSetupRowCollapseHelpers(t *testing.T) {
	a := newApp()
	a.professionalMode = true
	a.configs[0].name = "Primary"
	a.configs[1].name = "Follower"

	if a.setupRowCollapsed(a.configs[0]) || !a.setupRowExpanded(a.configs[0]) {
		t.Fatal("setup rows must default to expanded")
	}
	if !a.anySetupExpanded() {
		t.Fatal("fresh professional form should report expanded rows")
	}

	a.toggleSetupDetails(a.configs[0].id)
	if !a.setupRowCollapsed(a.configs[0]) || a.setupRowExpanded(a.configs[0]) {
		t.Fatal("toggling one row must collapse only that row")
	}
	if a.setupRowCollapsed(a.configs[1]) || !a.anySetupExpanded() {
		t.Fatal("the other row must stay expanded")
	}

	a.setAllSetupCollapsed(true)
	for _, cfg := range a.configs {
		if !a.setupRowCollapsed(cfg) || a.setupRowExpanded(cfg) {
			t.Fatalf("collapse all left %q expanded", cfg.id)
		}
	}
	if a.anySetupExpanded() {
		t.Fatal("collapse all should make the header action offer expand all")
	}

	a.setAllSetupCollapsed(false)
	for _, cfg := range a.configs {
		if a.setupRowCollapsed(cfg) || !a.setupRowExpanded(cfg) {
			t.Fatalf("expand all left %q collapsed", cfg.id)
		}
	}

	// Simple mode has no foldable professional fields, so the stored preference
	// must not hide the only name/URL inputs.
	a.professionalMode = false
	if a.setupRowCollapsed(a.configs[0]) || !a.setupRowExpanded(a.configs[0]) {
		t.Fatal("simple mode rows must always stay expanded")
	}
}

// TestSetupValidationRevealsCollapsedRowOnce: a validation failure opens its
// collapsed row, and fixing the field must not fold the row back under the
// cursor while the user is still editing.
func TestSetupValidationRevealsCollapsedRowOnce(t *testing.T) {
	a := newApp()
	a.professionalMode = true
	a.configs[0].url = "https://example.com"
	a.configs[1].url = "https://example.com/other"
	a.configs[1].networkLatencyMs = -1
	a.setAllSetupCollapsed(true)

	a.startTask()
	if a.setupRowCollapsed(a.configs[1]) {
		t.Fatal("invalid collapsed row was not revealed on Start")
	}
	if !a.setupRowCollapsed(a.configs[0]) {
		t.Fatal("the valid collapsed row should stay folded")
	}

	a.configs[1].networkLatencyMs = 0
	if _, err := a.buildRequest(); err != nil {
		t.Fatalf("buildRequest after fixing the field: %v", err)
	}
	if a.setupRowCollapsed(a.configs[1]) {
		t.Fatal("row collapsed again as soon as its validation error cleared")
	}
}

func TestRevealSetupErrorFieldsAllPrefixes(t *testing.T) {
	a := newApp()
	a.professionalMode = true
	for _, prefix := range []string{"page", "vars", "inject", "network"} {
		a.setAllSetupCollapsed(true)
		a.fieldErr = nil
		a.scrollErrField = ""
		a.revealedFieldErr = ""
		_ = a.fieldError(prefix+":"+a.configs[0].id, "bad")
		a.revealSetupErrorFields()
		if a.setupRowCollapsed(a.configs[0]) {
			t.Fatalf("%s: error did not reopen the collapsed row", prefix)
		}
		if !a.setupRowCollapsed(a.configs[1]) {
			t.Fatalf("%s: unrelated row should stay folded", prefix)
		}
	}
}

// TestRevalidationRevealsNextFailingRow: when fixing the first failing field
// makes validation advance to an error in another collapsed row, that row
// opens; collapsing it manually while the same error remains must stick.
func TestRevalidationRevealsNextFailingRow(t *testing.T) {
	a := newApp()
	a.professionalMode = true
	a.configs[0].url = "https://example.com"
	a.addPage()
	a.configs[1].url = "ftp://bad.example"
	a.configs[2].url = "ftp://bad.example"
	a.setAllSetupCollapsed(true)

	a.startTask()
	if a.setupRowCollapsed(a.configs[1]) {
		t.Fatal("first failing collapsed row was not revealed on Start")
	}
	if !a.setupRowCollapsed(a.configs[2]) {
		t.Fatal("second failing row should stay folded until it is the active error")
	}

	// Fix row 2 and revalidate like setupBody does; row 3 becomes the failing
	// field and must open.
	a.configs[1].url = "https://good.example"
	if _, err := a.buildRequest(); err == nil {
		t.Fatal("expected row 3 to still fail validation")
	}
	a.revealSetupErrorFields()
	if a.setupRowCollapsed(a.configs[2]) {
		t.Fatal("newly failing row was not revealed during revalidation")
	}

	// A deliberate manual collapse while that same error remains is preserved.
	a.toggleSetupDetails(a.configs[2].id)
	if !a.setupRowCollapsed(a.configs[2]) {
		t.Fatal("manual collapse failed")
	}
	if _, err := a.buildRequest(); err == nil {
		t.Fatal("expected row 3 to still fail validation")
	}
	a.revealSetupErrorFields()
	if !a.setupRowCollapsed(a.configs[2]) {
		t.Fatal("revalidation undid a manual collapse of the still-failing row")
	}
}

func TestSetupCollapseStateLifecycle(t *testing.T) {
	// Removing a row drops its stale fold state.
	a := newApp()
	a.professionalMode = true
	removedID := a.configs[1].id
	a.setupCollapsed[removedID] = true
	a.removePage(removedID)
	if _, ok := a.setupCollapsed[removedID]; ok {
		t.Fatal("removed page left stale collapse state")
	}

	// Bulk add replacing the blank defaults gives fresh expanded rows.
	a = newApp()
	a.professionalMode = true
	a.setupCollapsed[a.configs[0].id] = true
	if n, err := a.bulkAddURLs("https://a.example/\nhttps://b.example/\n"); err != nil || n != 2 {
		t.Fatalf("bulkAddURLs = %d, %v", n, err)
	}
	if len(a.setupCollapsed) != 0 {
		t.Fatalf("bulk replace kept stale collapse state: %+v", a.setupCollapsed)
	}

	// Loading a profile replaces the rows with fresh expanded ones.
	a = newApp()
	a.professionalMode = true
	a.setupCollapsed[a.configs[0].id] = true
	err := a.applyProfile(profileData{
		Pages: []profilePage{{URL: "https://example.com", Name: "Site", ResW: 1280, ResH: 800}},
	})
	if err != nil {
		t.Fatalf("applyProfile: %v", err)
	}
	if len(a.setupCollapsed) != 0 {
		t.Fatalf("profile load kept stale collapse state: %+v", a.setupCollapsed)
	}
}

func TestNavErrorReasonSimulatedOffline(t *testing.T) {
	for _, lang := range []string{"zh", "zh-Hant", "ja", "en"} {
		got := navErrorReason("DISCONNECTED", lang, true)
		want := trLang(lang, "naverr.simulatedOffline")
		if got != want {
			t.Errorf("navErrorReason offline %s = %q, want %q", lang, got, want)
		}
		if got == trLang(lang, "naverr.DISCONNECTED") {
			t.Errorf("offline %s still tells the user to check the network", lang)
		}
	}
	if got := navErrorReason("DISCONNECTED", "zh", true); !strings.Contains(got, "该页正在模拟离线") {
		t.Errorf("zh offline copy = %q, want the simulated-offline explanation", got)
	}
	if got := navErrorReason("DISCONNECTED", "en", true); !strings.Contains(strings.ToLower(got), "simulating offline") {
		t.Errorf("en offline copy = %q, want the simulated-offline explanation", got)
	}
	if got := navErrorReason("DISCONNECTED", "en", false); got != trLang("en", "naverr.DISCONNECTED") {
		t.Errorf("non-offline failure copy = %q, want normal DISCONNECTED message", got)
	}
}

func TestSnapshotIncludesSimulatedOfflineForPanel(t *testing.T) {
	a := newApp()
	a.mu.Lock()
	a.status = "running"
	a.pages = map[string]*pageRecord{
		"p1": {id: "p1", name: "Offline", url: "https://example.com/", status: "error", isPrimary: true,
			simulatedOffline: true,
			navError:         &navFailure{URL: "https://example.com/", Code: 11, Name: "DISCONNECTED"}},
	}
	a.order = []string{"p1"}
	a.primaryID = "p1"
	a.mu.Unlock()

	st := a.snapshot()
	if len(st.Pages) != 1 || !st.Pages[0].simulatedOffline {
		t.Fatalf("snapshot dropped simulatedOffline: %+v", st.Pages)
	}
	// The panel-only flag must not leak into the MCP status JSON contract.
	data, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("marshal appState: %v", err)
	}
	if strings.Contains(string(data), "simulatedOffline") {
		t.Fatalf("appState JSON leaked panel-only simulatedOffline: %s", data)
	}
}
