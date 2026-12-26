package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeSettings(t *testing.T) {
	got := normalizeSettings(userSettings{
		Lang:                "zh-TW",
		Theme:               "invalid",
		Scale:               "125",
		AutoUpdate:          true,
		DefaultViewMode:     "free",
		DefaultShareStorage: true,
		DefaultPrimaryOnly:  true,
		DefaultRecord:       true,
		DefaultSyncDelay:    "250",
	})
	if got.Lang != "zh-Hant" || got.Theme != "system" || got.Scale != "125" {
		t.Fatalf("normalized appearance = %+v", got)
	}
	if got.DefaultViewMode != "free" || got.DefaultSyncDelay != "250" {
		t.Fatalf("normalized task defaults = %+v", got)
	}
	if !got.AutoUpdate || !got.DefaultShareStorage || !got.DefaultPrimaryOnly || !got.DefaultRecord {
		t.Fatalf("normalized booleans = %+v", got)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Peapod", "settings.json")
	want := userSettings{
		Lang:                "ja",
		Theme:               "dark",
		Scale:               "150",
		AutoUpdate:          true,
		SidebarCollapsed:    true,
		DefaultViewMode:     "mobile",
		DefaultShareStorage: true,
		DefaultPrimaryOnly:  true,
		DefaultRecord:       true,
		DefaultSyncDelay:    "500",
	}
	if err := writeSettingsTo(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := readSettingsFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("settings round trip = %+v, want %+v", got, want)
	}
	if err := writeSettingsTo(path, defaultUserSettings()); err != nil {
		t.Fatalf("replace settings: %v", err)
	}
	got, err = readSettingsFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != defaultUserSettings() {
		t.Fatalf("replacement settings = %+v", got)
	}
}

func TestSaveAutomaticChecksSetting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Peapod", "settings.json")
	initial := normalizeSettings(userSettings{Lang: "ja", Theme: "dark", AutoUpdate: true})

	got, err := saveAutomaticChecksSetting(path, initial, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.AutoUpdate || got.Lang != initial.Lang || got.Theme != initial.Theme {
		t.Fatalf("updated settings = %+v", got)
	}
	persisted, err := readSettingsFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if persisted != got {
		t.Fatalf("persisted settings = %+v, want %+v", persisted, got)
	}
}

func TestReadSettingsRejectsOversizeFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, make([]byte, settingsMaxBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSettingsFrom(path); err == nil {
		t.Fatal("oversize settings file was accepted")
	}
}

func TestLoadSettingsBacksUpInvalidFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	invalid := []byte(`{"language":`)
	if err := os.WriteFile(path, invalid, 0o600); err != nil {
		t.Fatal(err)
	}
	a := newApp()
	if err := a.loadSettingsFrom(path); err == nil {
		t.Fatal("invalid settings file was accepted")
	}
	if a.defaults != defaultUserSettings() {
		t.Fatalf("defaults after invalid settings = %+v", a.defaults)
	}
	backups, err := filepath.Glob(path + ".invalid-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups = %v, err=%v", backups, err)
	}
	got, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(invalid) {
		t.Fatalf("backup contents = %q, want %q", got, invalid)
	}
}

func TestAppearanceChangesAutosaveWithoutLosingTaskDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	a := newApp()
	a.defaults = userSettings{
		Lang:                "zh",
		Theme:               "system",
		Scale:               "100",
		AutoUpdate:          true,
		DefaultViewMode:     "mobile",
		DefaultShareStorage: true,
		DefaultPrimaryOnly:  true,
		DefaultRecord:       true,
		DefaultSyncDelay:    "250",
	}
	a.lang, a.themeMode, a.scalePct = "en", "dark", "125"
	if err := a.saveAppearanceChanges(path); err != nil {
		t.Fatal(err)
	}
	got, err := readSettingsFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Lang != "en" || got.Theme != "dark" || got.Scale != "125" {
		t.Fatalf("saved appearance = %+v", got)
	}
	if !got.AutoUpdate || got.DefaultViewMode != "mobile" || !got.DefaultShareStorage || !got.DefaultPrimaryOnly || !got.DefaultRecord || got.DefaultSyncDelay != "250" {
		t.Fatalf("task defaults were lost: %+v", got)
	}
}

func TestOpenSettingsKeepsReadErrorVisible(t *testing.T) {
	a := newApp()
	a.settingsErr = "settings read failed"
	a.openSettings()
	if !a.settingsOpen || a.settingsErr != "settings read failed" {
		t.Fatalf("settings warning = %q, open=%v", a.settingsErr, a.settingsOpen)
	}
}

func TestSaveSettingsAppearancePreservesPageResolutions(t *testing.T) {
	a := newApp()
	a.status = "idle"
	a.defaults = defaultUserSettings()
	for _, cfg := range a.configs {
		cfg.resW, cfg.resH = 1111, 777
	}
	a.settingsDraft = a.defaults
	a.settingsDraft.Lang = "en"
	a.saveSettingsTo(filepath.Join(t.TempDir(), "settings.json"))
	for _, cfg := range a.configs {
		if cfg.resW != 1111 || cfg.resH != 777 {
			t.Fatalf("appearance save reset page resolution to %gx%g", cfg.resW, cfg.resH)
		}
	}
}

func TestSaveSettingsTaskDefaultsApplyWhenIdle(t *testing.T) {
	a := newApp()
	a.status = "idle"
	a.defaults = defaultUserSettings()
	a.settingsDraft = a.defaults
	a.settingsDraft.DefaultViewMode = "mobile"
	a.saveSettingsTo(filepath.Join(t.TempDir(), "settings.json"))
	for _, cfg := range a.configs {
		if cfg.resW != 390 || cfg.resH != 844 {
			t.Fatalf("task default resolution = %gx%g, want 390x844", cfg.resW, cfg.resH)
		}
	}
}

func TestSaveSettingsOptionDefaultsPreservePageResolutions(t *testing.T) {
	a := newApp()
	a.status = "idle"
	a.defaults = defaultUserSettings()
	for _, cfg := range a.configs {
		cfg.resW, cfg.resH = 1111, 777
	}
	a.settingsDraft = a.defaults
	a.settingsDraft.DefaultShareStorage = true
	a.settingsDraft.DefaultPrimaryOnly = true
	a.settingsDraft.DefaultRecord = true
	a.settingsDraft.DefaultSyncDelay = "250"
	a.saveSettingsTo(filepath.Join(t.TempDir(), "settings.json"))
	for _, cfg := range a.configs {
		if cfg.resW != 1111 || cfg.resH != 777 {
			t.Fatalf("option defaults reset page resolution to %gx%g", cfg.resW, cfg.resH)
		}
	}
	if !a.shareStorage || !a.primaryOnly || !a.record || a.syncDelay != "250" {
		t.Fatalf("option defaults were not applied: share=%v primary=%v record=%v delay=%q", a.shareStorage, a.primaryOnly, a.record, a.syncDelay)
	}
}

func TestSaveSettingsOptionDefaultsWaitForIdle(t *testing.T) {
	a := newApp()
	a.status = "running"
	a.defaults = defaultUserSettings()
	for _, cfg := range a.configs {
		cfg.resW, cfg.resH = 1111, 777
	}
	a.settingsDraft = a.defaults
	a.settingsDraft.DefaultShareStorage = true
	a.saveSettingsTo(filepath.Join(t.TempDir(), "settings.json"))
	if !a.pendingTaskDefaults || a.pendingTaskDefaultsMode {
		t.Fatalf("pending option defaults = %v, mode=%v", a.pendingTaskDefaults, a.pendingTaskDefaultsMode)
	}
	a.status = "idle"
	a.applyPendingTaskDefaults()
	if !a.shareStorage {
		t.Fatal("deferred option defaults were not applied")
	}
	for _, cfg := range a.configs {
		if cfg.resW != 1111 || cfg.resH != 777 {
			t.Fatalf("deferred option defaults reset page resolution to %gx%g", cfg.resW, cfg.resH)
		}
	}
}

func TestSaveSettingsTaskDefaultsWaitForIdle(t *testing.T) {
	a := newApp()
	a.status = "running"
	a.defaults = defaultUserSettings()
	for _, cfg := range a.configs {
		cfg.resW, cfg.resH = 1111, 777
	}
	a.settingsDraft = a.defaults
	a.settingsDraft.DefaultViewMode = "mobile"
	a.saveSettingsTo(filepath.Join(t.TempDir(), "settings.json"))
	if !a.pendingTaskDefaults {
		t.Fatal("task defaults were not deferred while running")
	}
	for _, cfg := range a.configs {
		if cfg.resW != 1111 || cfg.resH != 777 {
			t.Fatalf("running task default save reset page resolution to %gx%g", cfg.resW, cfg.resH)
		}
	}
	a.status = "idle"
	a.applyPendingTaskDefaults()
	if a.pendingTaskDefaults {
		t.Fatal("pending task defaults were not cleared")
	}
	for _, cfg := range a.configs {
		if cfg.resW != 390 || cfg.resH != 844 {
			t.Fatalf("deferred task default resolution = %gx%g, want 390x844", cfg.resW, cfg.resH)
		}
	}
}

func TestAppearanceSaveFailureKeepsPreviousDefaults(t *testing.T) {
	a := newApp()
	a.defaults = defaultUserSettings()
	a.lang = "en"
	dir := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(dir, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "settings.json")
	if err := a.saveAppearanceChanges(path); err == nil {
		t.Fatal("appearance save unexpectedly succeeded")
	}
	if a.defaults != defaultUserSettings() {
		t.Fatalf("failed save changed defaults: %+v", a.defaults)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := a.saveAppearanceChanges(path); err != nil {
		t.Fatal(err)
	}
	if a.defaults.Lang != "en" {
		t.Fatalf("retry did not save appearance: %+v", a.defaults)
	}
}

func TestApplyTaskDefaults(t *testing.T) {
	a := newApp()
	a.applyUserSettings(userSettings{
		Lang:                "en",
		Theme:               "light",
		Scale:               "125",
		DefaultViewMode:     "free",
		DefaultShareStorage: true,
		DefaultPrimaryOnly:  true,
		DefaultRecord:       true,
		DefaultSyncDelay:    "0",
	})
	if a.viewMode != "free" || a.resW != 1280 || a.resH != 800 {
		t.Fatalf("view defaults = %q %gx%g", a.viewMode, a.resW, a.resH)
	}
	for _, cfg := range a.configs {
		if cfg.resW != 1280 || cfg.resH != 800 {
			t.Fatalf("page resolution = %gx%g", cfg.resW, cfg.resH)
		}
	}
	if !a.shareStorage || !a.primaryOnly || !a.record || a.syncDelay != "0" {
		t.Fatalf("task toggles = share:%v primary:%v record:%v delay:%q", a.shareStorage, a.primaryOnly, a.record, a.syncDelay)
	}
	if a.lang != "en" || a.themeMode != "light" || a.scalePct != "125" {
		t.Fatalf("appearance defaults = %q %q %q", a.lang, a.themeMode, a.scalePct)
	}
}

// TestAutoCollapseSidebarSetting: settings files written before the sidebar
// existed default to auto-collapse on, while an explicit false survives a
// round trip.
func TestAutoCollapseSidebarSetting(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "legacy.json")
	if err := os.WriteFile(legacy, []byte(`{"language":"en","theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readSettingsFrom(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if !got.AutoCollapseSidebar {
		t.Fatalf("legacy settings should default autoCollapseSidebar to true: %+v", got)
	}
	explicit := filepath.Join(dir, "explicit.json")
	if err := writeSettingsTo(explicit, userSettings{AutoCollapseSidebar: false}); err != nil {
		t.Fatal(err)
	}
	got, err = readSettingsFrom(explicit)
	if err != nil {
		t.Fatal(err)
	}
	if got.AutoCollapseSidebar {
		t.Fatal("explicit false autoCollapseSidebar was overwritten")
	}
	if !defaultUserSettings().AutoCollapseSidebar {
		t.Fatal("defaultUserSettings must enable auto-collapse")
	}
}

// TestSettingsPreviewAndCancel: appearance edits preview immediately while
// the page is open, Cancel restores the saved values, and Reset puts the
// factory values into the draft without writing anything.
func TestSettingsPreviewAndCancel(t *testing.T) {
	a := newApp()
	a.defaults = normalizeSettings(userSettings{Lang: "zh", Theme: "dark", Scale: "100", AutoCollapseSidebar: true})
	a.lang, a.themeMode, a.scalePct = "zh", "dark", "100"
	a.langVal.Store("zh")
	a.openSettings()
	if a.settingsDirty() {
		t.Fatal("freshly opened settings should not be dirty")
	}
	a.settingsDraft.Lang = "en"
	a.settingsDraft.Theme = "light"
	a.settingsDraft.Scale = "125"
	a.previewSettingsAppearance()
	if a.lang != "en" || a.currentLang() != "en" || a.themeMode != "light" || a.scalePct != "125" {
		t.Fatalf("preview did not apply: lang=%q theme=%q scale=%q", a.lang, a.themeMode, a.scalePct)
	}
	if !a.settingsDirty() {
		t.Fatal("previewed draft should be dirty")
	}
	a.cancelSettings()
	if a.settingsOpen {
		t.Fatal("cancel did not close settings")
	}
	if a.lang != "zh" || a.currentLang() != "zh" || a.themeMode != "dark" || a.scalePct != "100" {
		t.Fatalf("cancel leaked preview: lang=%q theme=%q scale=%q", a.lang, a.themeMode, a.scalePct)
	}

	// Sidebar visibility is not edited on this page, and a run-time auto
	// collapse is not a manual preference. Opening Settings while the panel is
	// auto-collapsed must stay clean and must neither show nor persist that
	// transient state; Reset must keep the remembered manual layout instead.
	a.sidebarCollapsed, a.sidebarAutoCollapsed = true, true
	a.openSettings()
	if a.settingsDirty() {
		t.Fatal("opening settings while auto-collapsed must not look dirty")
	}
	if a.settingsDraft.SidebarCollapsed {
		t.Fatal("auto-collapse must not leak into the settings draft")
	}
	a.settingsDraft.Theme = "light"
	a.settingsDraft.AutoCollapseSidebar = false
	a.resetSettingsDraft()
	if a.settingsDraft.SidebarCollapsed {
		t.Fatal("Reset defaults must preserve the remembered sidebar state")
	}
	if a.settingsDraft != defaultUserSettings() {
		t.Fatalf("reset draft = %+v, want factory defaults", a.settingsDraft)
	}
	// A manual collapse stored in defaults still survives Reset.
	a.defaults.SidebarCollapsed = true
	a.sidebarCollapsed, a.sidebarAutoCollapsed = true, false
	a.openSettings()
	a.resetSettingsDraft()
	if !a.settingsDraft.SidebarCollapsed {
		t.Fatal("Reset defaults must keep a persisted manual collapse")
	}
	a.defaults.SidebarCollapsed = false
	a.sidebarCollapsed, a.sidebarAutoCollapsed = false, false
	a.settingsDraft.SidebarCollapsed = false
	a.previewSettingsAppearance()
	if a.themeMode != "system" || a.lang != "zh" || a.scalePct != "100" {
		t.Fatalf("reset preview = %q/%q/%q, want factory appearance", a.lang, a.themeMode, a.scalePct)
	}
}

// TestSettingsDoNotPersistAutomaticSidebarCollapse guards the interaction
// between run-time auto-collapse and saving unrelated settings, both when
// saving during a run and when the run ends while Settings stays open.
func TestSettingsDoNotPersistAutomaticSidebarCollapse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	a := newApp()
	a.defaults = normalizeSettings(userSettings{Lang: "zh", Theme: "dark", AutoCollapseSidebar: true})
	a.lang, a.themeMode, a.scalePct = "zh", "dark", "100"
	a.langVal.Store("zh")

	a.onTaskStatusChange("idle", "running")
	if !a.sidebarCollapsed || !a.sidebarAutoCollapsed {
		t.Fatal("task start did not auto-collapse the panel")
	}
	a.openSettings()
	if a.settingsDirty() || a.settingsDraft.SidebarCollapsed {
		t.Fatalf("auto-collapsed state leaked into settings: dirty=%v draft.collapsed=%v",
			a.settingsDirty(), a.settingsDraft.SidebarCollapsed)
	}
	a.settingsDraft.AutoCollapseSidebar = false
	a.saveSettingsTo(path)
	if a.defaults.SidebarCollapsed {
		t.Fatal("saving settings during an auto-collapsed run persisted sidebarCollapsed=true")
	}
	got, err := readSettingsFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.SidebarCollapsed || got.AutoCollapseSidebar {
		t.Fatalf("saved settings = %+v, want collapsed=false autoCollapse=false", got)
	}
	a.onTaskStatusChange("running", "idle")
	if a.sidebarCollapsed {
		t.Fatal("ending the run did not restore the auto-collapsed panel")
	}

	// The task finishes while Settings is still open: what gets saved must
	// still be the remembered manual preference, not the old live width.
	b := newApp()
	b.defaults = normalizeSettings(userSettings{Lang: "zh", Theme: "dark", AutoCollapseSidebar: true})
	b.onTaskStatusChange("idle", "running")
	b.openSettings()
	b.settingsDraft.Theme = "light"
	b.onTaskStatusChange("running", "idle")
	if b.sidebarCollapsed {
		t.Fatal("task end should reopen the auto-collapsed panel")
	}
	b.saveSettingsTo(path)
	if b.defaults.SidebarCollapsed {
		t.Fatal("saving after the run ended persisted a stale auto-collapsed state")
	}
}

// TestSaveSettingsWritesAutoCollapse verifies the new workspace preference
// lands in settings.json and closes the page.
func TestSaveSettingsWritesAutoCollapse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	a := newApp()
	a.settingsOpen = true
	a.settingsDraft = a.defaults
	a.settingsDraft.AutoCollapseSidebar = false
	a.saveSettingsTo(path)
	if a.settingsOpen || a.settingsErr != "" {
		t.Fatalf("save failed: open=%v err=%q", a.settingsOpen, a.settingsErr)
	}
	if a.defaults.AutoCollapseSidebar {
		t.Fatal("saved defaults did not update auto-collapse")
	}
	got, err := readSettingsFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.AutoCollapseSidebar {
		t.Fatal("settings.json lost the auto-collapse preference")
	}
}
