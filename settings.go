package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"
)

const settingsMaxBytes = 64 << 10

type userSettings struct {
	Lang                string `json:"language"`
	Theme               string `json:"theme"`
	Scale               string `json:"scale"`
	AutoUpdate          bool   `json:"autoUpdate"`
	AutoCollapseSidebar bool   `json:"autoCollapseSidebar"`
	SidebarCollapsed    bool   `json:"sidebarCollapsed"`
	DefaultViewMode     string `json:"defaultViewMode"`
	DefaultShareStorage bool   `json:"defaultShareStorage"`
	DefaultPrimaryOnly  bool   `json:"defaultPrimaryOnly"`
	DefaultRecord       bool   `json:"defaultRecord"`
	DefaultSyncDelay    string `json:"defaultSyncDelay"`
	MCPWarnPrivate      bool   `json:"mcpWarnPrivate"`
	MCPPrivateAllowlist string `json:"mcpPrivateAllowlist"`
}

func defaultUserSettings() userSettings {
	return userSettings{
		Lang:                "zh",
		Theme:               "system",
		Scale:               "100",
		AutoCollapseSidebar: true,
		DefaultViewMode:     "desktop",
		DefaultSyncDelay:    "100",
		MCPWarnPrivate:      true,
	}
}

func normalizeSettings(s userSettings) userSettings {
	d := defaultUserSettings()
	if lang := normalizeLang(s.Lang); lang != "" {
		d.Lang = lang
	}
	if s.Theme == "system" || s.Theme == "light" || s.Theme == "dark" {
		d.Theme = s.Theme
	}
	if s.Scale == "100" || s.Scale == "125" || s.Scale == "150" {
		d.Scale = s.Scale
	}
	if s.DefaultViewMode == "desktop" || s.DefaultViewMode == "mobile" || s.DefaultViewMode == "free" {
		d.DefaultViewMode = s.DefaultViewMode
	}
	if slices.Contains(syncDelayOptions, s.DefaultSyncDelay) {
		d.DefaultSyncDelay = s.DefaultSyncDelay
	}
	d.AutoUpdate = s.AutoUpdate
	d.AutoCollapseSidebar = s.AutoCollapseSidebar
	d.SidebarCollapsed = s.SidebarCollapsed
	d.DefaultShareStorage = s.DefaultShareStorage
	d.DefaultPrimaryOnly = s.DefaultPrimaryOnly
	d.DefaultRecord = s.DefaultRecord
	d.MCPWarnPrivate = s.MCPWarnPrivate
	d.MCPPrivateAllowlist = strings.TrimSpace(s.MCPPrivateAllowlist)
	return d
}

func settingsPath() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "Peapod", "settings.json")
	}
	return filepath.Join("Peapod", "settings.json")
}

func readSettingsFrom(path string) (userSettings, error) {
	var s userSettings
	data, err := readBoundedFile(path, settingsMaxBytes)
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, err
	}
	var presence struct {
		MCPWarnPrivate      *bool `json:"mcpWarnPrivate"`
		AutoCollapseSidebar *bool `json:"autoCollapseSidebar"`
	}
	if err := json.Unmarshal(data, &presence); err != nil {
		return s, err
	}
	s.MCPWarnPrivate = defaultUserSettings().MCPWarnPrivate
	if presence.MCPWarnPrivate != nil {
		s.MCPWarnPrivate = *presence.MCPWarnPrivate
	}
	// Settings written before the collapsible sidebar existed default to
	// tucking the panel away while a task runs; an explicit false is kept.
	s.AutoCollapseSidebar = defaultUserSettings().AutoCollapseSidebar
	if presence.AutoCollapseSidebar != nil {
		s.AutoCollapseSidebar = *presence.AutoCollapseSidebar
	}
	return normalizeSettings(s), nil
}

func writeSettingsTo(path string, s userSettings) error {
	data, err := json.MarshalIndent(normalizeSettings(s), "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "settings-*.json")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (a *app) loadSettings() error {
	return a.loadSettingsFrom(settingsPath())
}

func (a *app) loadSettingsFrom(path string) error {
	s, err := readSettingsFrom(path)
	if err != nil {
		if os.IsNotExist(err) {
			a.applyUserSettings(defaultUserSettings())
			return nil
		}
		if backup, backupErr := backupInvalidSettings(path); backupErr == nil {
			return fmt.Errorf("invalid settings moved to %s: %w", backup, err)
		}
		return err
	}
	a.applyUserSettings(s)
	return nil
}

func backupInvalidSettings(path string) (string, error) {
	backup := fmt.Sprintf("%s.invalid-%s", path, time.Now().Format("20060102-150405.000000000"))
	if err := os.Rename(path, backup); err != nil {
		return "", err
	}
	return backup, nil
}

func (a *app) applyUserSettings(s userSettings) {
	s = normalizeSettings(s)
	a.defaults = s
	a.lang = s.Lang
	a.langVal.Store(s.Lang)
	a.themeMode = s.Theme
	a.scalePct = s.Scale
	a.sidebarCollapsed = s.SidebarCollapsed
	a.sidebarAutoCollapsed = false
	a.applyTaskDefaults(s)
	a.setMCPNavigationPolicy(s)
}

func (a *app) applyTaskDefaults(s userSettings) {
	mode := s.DefaultViewMode
	if mode == "" {
		mode = "desktop"
	}
	if a.resByMode == nil {
		a.resByMode = map[string][2]float64{
			"desktop": {1280, 800},
			"mobile":  {390, 844},
			"free":    {1280, 800},
		}
	}
	res := a.resByMode[mode]
	if res[0] <= 0 || res[1] <= 0 {
		res = [2]float64{1280, 800}
	}
	a.viewMode, a.lastViewMode = mode, mode
	a.resW, a.resH = res[0], res[1]
	for _, cfg := range a.configs {
		cfg.resW, cfg.resH = res[0], res[1]
	}
	a.applyTaskOptionDefaults(s)
}

func (a *app) applyTaskOptionDefaults(s userSettings) {
	a.shareStorage = s.DefaultShareStorage
	a.primaryOnly = s.DefaultPrimaryOnly
	a.record = s.DefaultRecord
	a.syncDelay = s.DefaultSyncDelay
	if a.syncDelay == "" {
		a.syncDelay = "100"
	}
}

func (a *app) applyTaskDefaultsChange(old, next userSettings) {
	if old.DefaultViewMode != next.DefaultViewMode {
		a.applyTaskDefaults(next)
		return
	}
	a.applyTaskOptionDefaults(next)
}

func (a *app) nextAppearanceSettings() userSettings {
	next := normalizeSettings(a.defaults)
	next.Lang = normalizeLang(a.lang)
	if next.Lang == "" {
		next.Lang = defaultUserSettings().Lang
	}
	next.Theme = a.themeMode
	next.Scale = a.scalePct
	return normalizeSettings(next)
}

func (a *app) saveAppearanceChanges(path string) error {
	next := a.nextAppearanceSettings()
	if next == a.defaults {
		return nil
	}
	if err := writeSettingsTo(path, next); err != nil {
		return err
	}
	a.defaults = next
	return nil
}

func (a *app) persistAppearanceChanges() {
	next := a.nextAppearanceSettings()
	if next == a.defaults {
		a.appearanceDirty = false
		return
	}
	now := time.Now()
	if !a.appearanceDirty {
		a.appearanceDirty = true
		a.appearanceRetryAt = time.Time{}
	}
	if now.Before(a.appearanceRetryAt) {
		return
	}
	if err := writeSettingsTo(settingsPath(), next); err != nil {
		a.appearanceRetryAt = now.Add(5 * time.Second)
		a.settingsErr = fmt.Sprintf("%s: %v", a.tr("err.settingsWrite"), err)
		return
	}
	a.defaults = next
	a.appearanceDirty = false
	a.appearanceRetryAt = time.Time{}
	a.settingsErr = ""
}

func (a *app) openSettings() {
	a.settingsDraft = a.defaults
	a.settingsDraft.Lang = a.lang
	a.settingsDraft.Theme = a.themeMode
	a.settingsDraft.Scale = a.scalePct
	// SidebarCollapsed mirrors the remembered manual preference in defaults,
	// never the live auto-collapsed state: an auto-collapsed running task must
	// not make Settings look dirty or persist a collapse the user never chose.
	a.settingsSection = 0
	a.settingsScroll = ui.ScrollState{}
	a.settingsOpen = true
}

// persistSidebarState remembers a manual collapse/expand choice across
// launches. Automatic collapses never touch this: only a deliberate click or
// shortcut does, and only while the real window is running (view tests have
// no window and must not write the user's settings file).
func (a *app) persistSidebarState() {
	if a.win == nil {
		return
	}
	next := normalizeSettings(a.defaults)
	next.SidebarCollapsed = a.sidebarCollapsed
	if next == a.defaults {
		return
	}
	if err := writeSettingsTo(settingsPath(), next); err != nil {
		a.settingsErr = fmt.Sprintf("%s: %v", a.tr("err.settingsWrite"), err)
		return
	}
	a.defaults = next
}

// previewSettingsAppearance applies the draft's appearance choices live while
// the settings page is open, so language, theme and zoom changes are visible
// at once. Only the appearance fields preview; task defaults, MCP navigation
// and updates still take effect on Save.
func (a *app) previewSettingsAppearance() {
	if !a.settingsOpen {
		return
	}
	if lang := normalizeLang(a.settingsDraft.Lang); lang != "" {
		a.lang = lang
	}
	switch a.settingsDraft.Theme {
	case "system", "light", "dark":
		a.themeMode = a.settingsDraft.Theme
	}
	switch a.settingsDraft.Scale {
	case "100", "125", "150":
		a.scalePct = a.settingsDraft.Scale
	}
	a.langVal.Store(a.lang)
}

// cancelSettings leaves the settings page and rolls the live appearance
// preview back to the saved values, so Cancel never leaks a theme, language
// or zoom change the user did not save.
func (a *app) cancelSettings() {
	if !a.settingsOpen {
		return
	}
	a.settingsOpen = false
	a.restoreSavedAppearance()
}

func (a *app) restoreSavedAppearance() {
	s := normalizeSettings(a.defaults)
	a.lang = s.Lang
	a.langVal.Store(s.Lang)
	a.themeMode = s.Theme
	a.scalePct = s.Scale
}

// resetSettingsDraft restores every settings control to its factory value.
// Appearance previews on the next frame; nothing is written until Save.
func (a *app) resetSettingsDraft() {
	a.settingsDraft = defaultUserSettings()
	// Sidebar visibility is not a control on this page, so Reset must not
	// silently change the remembered workspace layout behind the user's back.
	// Use the persisted manual state, not an automatic run-time collapse.
	a.settingsDraft.SidebarCollapsed = a.defaults.SidebarCollapsed
	a.settingsErr = ""
}

// settingsDirty reports whether the open draft differs from what is saved.
func (a *app) settingsDirty() bool {
	return a.settingsDraft != a.defaults
}

func taskDefaultsChanged(old, next userSettings) bool {
	return old.DefaultViewMode != next.DefaultViewMode ||
		old.DefaultShareStorage != next.DefaultShareStorage ||
		old.DefaultPrimaryOnly != next.DefaultPrimaryOnly ||
		old.DefaultRecord != next.DefaultRecord ||
		old.DefaultSyncDelay != next.DefaultSyncDelay
}

func (a *app) applyPendingTaskDefaults() {
	if !a.pendingTaskDefaults {
		return
	}
	if a.pendingTaskDefaultsMode {
		a.applyTaskDefaults(a.defaults)
	} else {
		a.applyTaskOptionDefaults(a.defaults)
	}
	a.pendingTaskDefaults = false
	a.pendingTaskDefaultsMode = false
}

// applyAutoUpdateChecks is updater.SetAutomaticChecks, stubbed by view tests
// that exercise the settings page without the desktop updater plugin active.
var applyAutoUpdateChecks = updater.SetAutomaticChecks

func (a *app) saveSettings() {
	a.saveSettingsTo(settingsPath())
	if a.settingsErr != "" {
		return
	}
	mygo.App.SetLocale(mygoLocale(a.defaults.Lang))
	applyAutoUpdateChecks(a.defaults.AutoUpdate)
}

func (a *app) syncAutomaticChecksPreference() {
	enabled := updater.AutomaticChecks()
	if enabled == a.defaults.AutoUpdate {
		return
	}
	settings, err := saveAutomaticChecksSetting(settingsPath(), a.defaults, enabled)
	if err != nil {
		log.Printf("persist automatic update checks: %v", err)
		a.settingsErr = fmt.Sprintf("%s: %v", a.tr("err.settingsWrite"), err)
		a.settingsDraft.AutoUpdate = enabled
		return
	}
	a.defaults = settings
	a.settingsDraft.AutoUpdate = enabled
}

func saveAutomaticChecksSetting(path string, settings userSettings, enabled bool) (userSettings, error) {
	settings.AutoUpdate = enabled
	if err := writeSettingsTo(path, settings); err != nil {
		return settings, err
	}
	return settings, nil
}

func (a *app) saveSettingsTo(path string) {
	s := normalizeSettings(a.settingsDraft)
	if err := writeSettingsTo(path, s); err != nil {
		a.settingsErr = fmt.Sprintf("%s: %v", a.tr("err.settingsWrite"), err)
		return
	}
	previous := a.defaults
	taskChanged := taskDefaultsChanged(previous, s)
	modeChanged := previous.DefaultViewMode != s.DefaultViewMode
	a.defaults = s
	a.setMCPNavigationPolicy(s)
	a.lang = s.Lang
	a.langVal.Store(s.Lang)
	a.themeMode = s.Theme
	a.scalePct = s.Scale
	a.appearanceDirty = false
	a.appearanceRetryAt = time.Time{}
	a.mu.Lock()
	idle := a.status == "idle"
	a.mu.Unlock()
	if taskChanged {
		if idle {
			a.applyTaskDefaultsChange(previous, s)
			a.pendingTaskDefaults = false
			a.pendingTaskDefaultsMode = false
		} else {
			a.pendingTaskDefaults = true
			a.pendingTaskDefaultsMode = a.pendingTaskDefaultsMode || modeChanged
		}
	}
	a.settingsOpen = false
	a.settingsErr = ""
	a.setNoticeOKKey("notice.settingsSaved")
	a.invalidate()
}
