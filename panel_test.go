package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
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

// TestSidebarAutoCollapseLifecycle covers the automatic side-panel behavior:
// starting a task tucks the panel away, finishing that task brings it back,
// and a manual toggle always takes precedence over the automatic state.
func TestSidebarAutoCollapseLifecycle(t *testing.T) {
	t.Run("auto collapse and restore", func(t *testing.T) {
		a := newApp()
		a.defaults.AutoCollapseSidebar = true
		a.onTaskStatusChange("idle", "starting")
		if !a.sidebarCollapsed || !a.sidebarAutoCollapsed {
			t.Fatal("starting a task must tuck the panel away automatically")
		}
		a.onTaskStatusChange("starting", "running")
		a.onTaskStatusChange("running", "stopping")
		if !a.sidebarCollapsed || !a.sidebarAutoCollapsed {
			t.Fatal("panel must stay tucked while the task is active")
		}
		a.onTaskStatusChange("stopping", "idle")
		if a.sidebarCollapsed || a.sidebarAutoCollapsed {
			t.Fatal("finishing an auto-collapsed task must bring the panel back")
		}
	})

	t.Run("manual expand during run sticks", func(t *testing.T) {
		a := newApp()
		a.defaults.AutoCollapseSidebar = true
		a.onTaskStatusChange("idle", "running")
		if !a.sidebarCollapsed {
			t.Fatal("auto collapse did not run")
		}
		a.toggleSidebar() // user reopens it while the task runs
		if a.sidebarCollapsed || a.sidebarAutoCollapsed {
			t.Fatal("manual expand must clear the automatic-collapse marker")
		}
		a.onTaskStatusChange("running", "idle")
		if a.sidebarCollapsed {
			t.Fatal("a user-expanded panel must stay open after the task ends")
		}
	})

	t.Run("manual collapse is respected across runs", func(t *testing.T) {
		a := newApp()
		a.defaults.AutoCollapseSidebar = true
		a.toggleSidebar()
		if !a.sidebarCollapsed || a.sidebarAutoCollapsed {
			t.Fatal("manual collapse must not be marked automatic")
		}
		a.onTaskStatusChange("idle", "starting")
		a.onTaskStatusChange("stopping", "idle")
		if !a.sidebarCollapsed {
			t.Fatal("a manual collapse must survive a task lifecycle")
		}
	})

	t.Run("preference off keeps panel open", func(t *testing.T) {
		a := newApp()
		a.defaults.AutoCollapseSidebar = false
		a.onTaskStatusChange("idle", "starting")
		if a.sidebarCollapsed || a.sidebarAutoCollapsed {
			t.Fatal("auto collapse must be off when the preference is off")
		}
	})
}

func settleTester(tt *ui.Tester) {
	for i := 0; i < 8; i++ {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
}

// TestSidebarAndSettingsView drives the real view headlessly: the title-bar
// toggle tucks the panel away (panelW reaches zero and the reveal handle takes
// over), reopening restores it, and settings opens as an in-window page whose
// appearance tiles preview live and roll back on Cancel.
func TestSidebarAndSettingsView(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	a := newApp()
	a.recents = nil
	a.profiles = nil
	a.lang = "zh"
	a.langVal.Store("zh")
	a.themeMode = "dark"
	a.defaults = normalizeSettings(a.defaults)
	a.defaults.Lang = "zh"
	a.defaults.Theme = "dark"
	tt := ui.NewTesterWith(a.view, 1440, 900, ui.TesterOptions{})
	tt.SetTitleBar(ui.TitleBar{Height: 48, Right: 118})
	settleTester(tt)
	if a.panelW != panelWidth {
		t.Fatalf("initial panelW = %v, want %v", a.panelW, panelWidth)
	}

	// Tuck away from the title bar, then reopen through the left-edge reveal
	// handle. Both controls share the same label, so click the handle by its
	// fixed mid-left position instead of the title-bar button.
	if err := tt.Click(trLang("zh", "ui.sidebar.collapseHint", primaryModifier())); err != nil {
		t.Fatal(err)
	}
	settleTester(tt)
	if !a.sidebarCollapsed || a.panelW != 0 {
		t.Fatalf("after collapse: collapsed=%v panelW=%v", a.sidebarCollapsed, a.panelW)
	}
	tt.ClickAt(12, 450)
	settleTester(tt)
	if a.sidebarCollapsed || a.panelW != panelWidth {
		t.Fatalf("reveal handle did not reopen the panel: collapsed=%v panelW=%v", a.sidebarCollapsed, a.panelW)
	}
	// The title-bar toggle reopens it too.
	if err := tt.Click(trLang("zh", "ui.sidebar.collapseHint", primaryModifier())); err != nil {
		t.Fatal(err)
	}
	settleTester(tt)
	if err := tt.Click(trLang("zh", "ui.sidebar.expandHint", primaryModifier())); err != nil {
		t.Fatal(err)
	}
	settleTester(tt)
	if a.sidebarCollapsed || a.panelW != panelWidth {
		t.Fatalf("title-bar toggle did not reopen: collapsed=%v panelW=%v", a.sidebarCollapsed, a.panelW)
	}

	// Segmented setup mode reads its click back into professionalMode.
	if err := tt.Click(trLang("zh", "ui.mode.professional")); err != nil {
		t.Fatal(err)
	}
	settleTester(tt)
	if !a.professionalMode {
		t.Fatal("clicking Professional did not enable professionalMode")
	}
	if err := tt.Click(trLang("zh", "ui.mode.simple")); err != nil {
		t.Fatal(err)
	}
	settleTester(tt)
	if a.professionalMode {
		t.Fatal("clicking Basic did not disable professionalMode")
	}

	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	settleTester(tt)
	if !a.settingsOpen {
		t.Fatal("settings page did not open")
	}
	if a.settingsDirty() {
		t.Fatal("freshly opened settings should be clean")
	}
	// Scale segmented previews live and reads back into the draft.
	if err := tt.Click("125%"); err != nil {
		t.Fatal(err)
	}
	settleTester(tt)
	if a.settingsDraft.Scale != "125" || a.scalePct != "125" {
		t.Fatalf("scale segmented: draft=%q applied=%q, want 125", a.settingsDraft.Scale, a.scalePct)
	}
	if err := tt.Click("浅色"); err != nil {
		t.Fatal(err)
	}
	settleTester(tt)
	if a.settingsDraft.Theme != "light" || a.themeMode != "light" {
		t.Fatalf("theme tile preview: draft=%q applied=%q, want light", a.settingsDraft.Theme, a.themeMode)
	}
	if !a.settingsDirty() {
		t.Fatal("changing appearance must mark settings dirty")
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	settleTester(tt)
	if a.settingsOpen {
		t.Fatal("Cancel must leave the settings page")
	}
	if a.themeMode != "dark" || a.scalePct != "100" {
		t.Fatalf("Cancel leaked preview: theme=%q scale=%q", a.themeMode, a.scalePct)
	}
}

// TestSettingsViewSavesSidebarPreference saves the Workspace section through
// the view and checks that the new preference is written and saving returns to
// the workspace with a settings-saved notice.
func TestSettingsViewSavesSidebarPreference(t *testing.T) {
	prevChecks := applyAutoUpdateChecks
	applyAutoUpdateChecks = func(bool) {}
	t.Cleanup(func() { applyAutoUpdateChecks = prevChecks })
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	a := newApp()
	a.recents = nil
	a.profiles = nil
	a.lang = "en"
	a.langVal.Store("en")
	a.themeMode = "dark"
	a.defaults = normalizeSettings(a.defaults)
	a.defaults.Lang = "en"
	a.defaults.Theme = "dark"
	a.openSettings()
	a.settingsSection = 1
	tt := ui.NewTesterWith(a.view, 1440, 900, ui.TesterOptions{})
	tt.SetTitleBar(ui.TitleBar{Height: 48, Right: 118})
	settleTester(tt)

	rect, ok := tt.Find("Tuck the sidebar away while a task runs")
	if !ok {
		t.Fatal("auto-collapse row title not found")
	}
	// The switch sits at the far right of the row, vertically centered with
	// its title; clicking the title itself is not a control.
	contentW := settingsContentWidth(1440)
	contentLeft := float32(settingsNavWidth) + (float32(1440-settingsNavWidth)-contentW)/2
	tt.ClickAt(contentLeft+contentW-34, rect.Y+rect.H+3)
	settleTester(tt)
	if a.settingsDraft.AutoCollapseSidebar {
		t.Fatal("switch did not toggle the auto-collapse draft")
	}
	if err := tt.Click("Save settings"); err != nil {
		t.Fatal(err)
	}
	settleTester(tt)
	if a.settingsOpen {
		t.Fatal("saving should return to the workspace")
	}
	if a.defaults.AutoCollapseSidebar {
		t.Fatal("saved defaults did not keep the disabled auto-collapse setting")
	}
	if a.noticeKey != "notice.settingsSaved" {
		t.Fatalf("notice key = %q, want settings-saved toast", a.noticeKey)
	}
}

// TestWorkspaceKeyboardShortcuts checks the new window-level shortcuts:
// Ctrl/Cmd+B tucks the panel away, Ctrl/Cmd+S saves the open settings page,
// and Esc leaves settings while rolling back an appearance preview.
func TestWorkspaceKeyboardShortcuts(t *testing.T) {
	prevChecks := applyAutoUpdateChecks
	applyAutoUpdateChecks = func(bool) {}
	t.Cleanup(func() { applyAutoUpdateChecks = prevChecks })
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	a := newApp()
	a.recents, a.profiles = nil, nil
	a.lang, a.themeMode = "en", "dark"
	a.langVal.Store("en")
	a.defaults = normalizeSettings(a.defaults)
	a.defaults.Lang, a.defaults.Theme = "en", "dark"
	tt := ui.NewTesterWith(a.view, 1440, 900, ui.TesterOptions{})
	tt.SetTitleBar(ui.TitleBar{Height: 48, Right: 118})
	settleTester(tt)

	tt.Key(ui.Cmd, ui.KeyB)
	settleTester(tt)
	if !a.sidebarCollapsed || a.panelW != 0 {
		t.Fatalf("Ctrl+B did not collapse the panel: collapsed=%v panelW=%v", a.sidebarCollapsed, a.panelW)
	}
	tt.Key(ui.Cmd, ui.KeyB)
	settleTester(tt)
	if a.sidebarCollapsed || a.panelW != panelWidth {
		t.Fatalf("Ctrl+B did not reopen the panel: collapsed=%v panelW=%v", a.sidebarCollapsed, a.panelW)
	}

	a.openSettings()
	settleTester(tt)
	// Ctrl+B is ignored inside Settings, and Ctrl+S on a clean page is a no-op.
	tt.Key(ui.Cmd, ui.KeyB)
	settleTester(tt)
	if a.sidebarCollapsed || !a.settingsOpen {
		t.Fatalf("Ctrl+B in settings should be ignored: collapsed=%v open=%v", a.sidebarCollapsed, a.settingsOpen)
	}
	tt.Key(ui.Cmd, ui.KeyS)
	settleTester(tt)
	if !a.settingsOpen {
		t.Fatal("Ctrl+S with no changes should leave the settings page open")
	}
	a.settingsDraft.Theme = "light"
	tt.Frame()
	settleTester(tt)
	if a.themeMode != "light" {
		t.Fatalf("draft theme did not preview before Esc: %q", a.themeMode)
	}
	tt.Key(0, ui.KeyEscape)
	settleTester(tt)
	if a.settingsOpen || a.themeMode != "dark" {
		t.Fatalf("Esc should leave settings and restore dark: open=%v theme=%q", a.settingsOpen, a.themeMode)
	}

	a.openSettings()
	settleTester(tt)
	a.settingsDraft.AutoCollapseSidebar = false
	tt.Frame()
	settleTester(tt)
	tt.Key(ui.Cmd, ui.KeyS)
	settleTester(tt)
	if a.settingsOpen {
		t.Fatal("Ctrl+S did not save and close settings")
	}
	if a.defaults.AutoCollapseSidebar {
		t.Fatal("saved defaults did not pick up the draft auto-collapse change")
	}
}

// TestViewAutoCollapseAndSettingsDraft exercises the real view wiring between
// a run's auto-collapse, Settings remaining clean while that collapse is only
// transient, and the panel reopening when the run ends (including while
// Settings is open).
func TestViewAutoCollapseAndSettingsDraft(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	a := newApp()
	a.recents, a.profiles = nil, nil
	a.lang, a.themeMode = "zh", "dark"
	a.langVal.Store("zh")
	a.defaults = normalizeSettings(a.defaults)
	a.defaults.Lang, a.defaults.Theme = "zh", "dark"
	tt := ui.NewTesterWith(a.view, 1440, 900, ui.TesterOptions{})
	tt.SetTitleBar(ui.TitleBar{Height: 48, Right: 118})
	settleTester(tt)

	a.mu.Lock()
	a.status = "running"
	a.mu.Unlock()
	settleTester(tt)
	if !a.sidebarCollapsed || !a.sidebarAutoCollapsed || a.panelW != 0 {
		t.Fatalf("view did not auto-collapse on start: collapsed=%v auto=%v panelW=%v",
			a.sidebarCollapsed, a.sidebarAutoCollapsed, a.panelW)
	}
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	settleTester(tt)
	if !a.settingsOpen || a.settingsDirty() || a.settingsDraft.SidebarCollapsed {
		t.Fatalf("settings during auto-collapsed run: open=%v dirty=%v draft.collapsed=%v",
			a.settingsOpen, a.settingsDirty(), a.settingsDraft.SidebarCollapsed)
	}
	tt.Key(0, ui.KeyEscape)
	settleTester(tt)

	a.mu.Lock()
	a.status = "idle"
	a.mu.Unlock()
	settleTester(tt)
	if a.sidebarCollapsed || a.sidebarAutoCollapsed || a.panelW != panelWidth {
		t.Fatalf("view did not restore the panel after the run: collapsed=%v auto=%v panelW=%v",
			a.sidebarCollapsed, a.sidebarAutoCollapsed, a.panelW)
	}

	// The run ends while Settings stays open: the live panel reopens, the
	// draft stays clean and does not suddenly look manually collapsed.
	a.mu.Lock()
	a.status = "running"
	a.mu.Unlock()
	settleTester(tt)
	a.mu.Lock()
	a.status = "idle"
	a.mu.Unlock()
	a.openSettings()
	settleTester(tt)
	if a.settingsDirty() || a.settingsDraft.SidebarCollapsed {
		t.Fatalf("settings after run: dirty=%v draft.collapsed=%v", a.settingsDirty(), a.settingsDraft.SidebarCollapsed)
	}
}

// TestNoticeToastOnStageAndModalScoping verifies the floating notice renders
// even with the side panel collapsed, and steps aside for confirmation modals
// (including the recordings delete confirm built inside the stage overlay).
func TestNoticeToastOnStageAndModalScoping(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	a := newApp()
	a.recents, a.profiles = nil, nil
	a.lang, a.themeMode = "zh", "dark"
	a.langVal.Store("zh")
	a.defaults = normalizeSettings(a.defaults)
	a.defaults.Lang, a.defaults.Theme = "zh", "dark"
	a.sidebarCollapsed = true
	a.mu.Lock()
	a.notice = "已截图 3 张"
	a.noticeKind = "success"
	a.noticeKey = ""
	a.noticeArgs = nil
	a.noticeTag = ""
	a.noticePath = ""
	a.mu.Unlock()
	tt := ui.NewTesterWith(a.view, 1440, 900, ui.TesterOptions{})
	tt.SetTitleBar(ui.TitleBar{Height: 48, Right: 118})
	settleTester(tt)
	if !tt.HasText("已截图 3 张") {
		t.Fatal("notice toast did not render on the stage while the panel was collapsed")
	}
	a.confirmStop = true
	tt.Frame()
	settleTester(tt)
	if tt.HasText("已截图 3 张") {
		t.Fatal("notice toast stayed visible above the stop confirmation modal")
	}
	a.confirmStop = false
	tt.Frame()
	settleTester(tt)
	if !tt.HasText("已截图 3 张") {
		t.Fatal("notice toast did not return after the confirmation modal closed")
	}
	a.recView.deleteOpen = true
	tt.Frame()
	settleTester(tt)
	if tt.HasText("已截图 3 张") {
		t.Fatal("notice toast stayed visible above the recordings delete confirmation")
	}
	a.recView.deleteOpen = false
}

// TestSettingsCompactNavRail covers the narrow-window breakpoint: Settings
// switches to a 64 DIP icon rail with a wider content column, and the compact
// rail buttons still navigate sections.
func TestSettingsCompactNavRail(t *testing.T) {
	if got := settingsNavWidthFor(667); got != settingsNavCompact {
		t.Fatalf("nav width at 667 DIP = %v, want compact %v", got, settingsNavCompact)
	}
	if got := settingsNavWidthFor(1000); got != settingsNavWidth {
		t.Fatalf("nav width at 1000 DIP = %v, want full %v", got, settingsNavWidth)
	}
	if got := settingsContentWidth(667); got < 500 {
		t.Fatalf("compact settings content width = %v, want at least 500", got)
	}
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	a := newApp()
	a.recents, a.profiles = nil, nil
	a.lang, a.themeMode, a.scalePct = "zh", "dark", "150"
	a.langVal.Store("zh")
	a.defaults = normalizeSettings(a.defaults)
	a.defaults.Lang, a.defaults.Theme, a.defaults.Scale = "zh", "dark", "150"
	a.openSettings()
	tt := ui.NewTesterWith(a.view, 1000, 640, ui.TesterOptions{})
	tt.SetTitleBar(ui.TitleBar{Height: 48, Right: 118})
	settleTester(tt)
	if err := tt.Click(trLang("zh", "ui.settings.workspace")); err != nil {
		t.Fatal(err)
	}
	settleTester(tt)
	if a.settingsSection != 1 {
		t.Fatalf("compact nav click selected section %d, want 1", a.settingsSection)
	}
	if err := tt.Click(trLang("zh", "ui.settings.appearance")); err != nil {
		t.Fatal(err)
	}
	settleTester(tt)
	if a.settingsSection != 0 {
		t.Fatalf("compact nav click selected section %d, want 0", a.settingsSection)
	}
}
