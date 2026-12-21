package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Setup profiles (P1-8): a named snapshot of the variant combination — pages,
// template, view mode, UA, storage and record toggles — persisted under
// Pictures/Peapod/profiles so a whole task setup can be reloaded in one click.

// profileCanvasLayout stores one page's free-canvas display width and position.
type profileCanvasLayout struct {
	Width float64 `json:"width"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
}

// profilePage is one setup row as stored on disk.
type profilePage struct {
	Name                string               `json:"name"`
	URL                 string               `json:"url"`
	Vars                string               `json:"vars"`
	InjectJS            string               `json:"injectJS,omitempty"`
	NetworkOffline      bool                 `json:"networkOffline,omitempty"`
	NetworkLatencyMs    float64              `json:"networkLatencyMs,omitempty"`
	NetworkDownloadKbps float64              `json:"networkDownloadKbps,omitempty"`
	NetworkUploadKbps   float64              `json:"networkUploadKbps,omitempty"`
	NetworkPreset       string               `json:"networkPreset,omitempty"`
	ResW                float64              `json:"resW"`
	ResH                float64              `json:"resH"`
	Canvas              *profileCanvasLayout `json:"canvas,omitempty"`
}

// profileData mirrors the raw setup-form fields (not the resolved start
// request), so loading lands exactly what the user had typed.
type profileData struct {
	Template     string        `json:"template"`
	ViewMode     string        `json:"viewMode"`
	UAPreset     string        `json:"uaPreset"`
	UACustom     string        `json:"uaCustom"`
	ShareStorage bool          `json:"shareStorage"`
	PrimaryOnly  bool          `json:"primaryOnly"`
	Record       bool          `json:"record"`
	Diagnostics  bool          `json:"diagnostics"`
	SyncDelay    string        `json:"syncDelay"`
	Pages        []profilePage `json:"pages"`
}

const profileMaxBytes = 1 << 20

// profilesRoot is where saved profiles live.
func profilesRoot() string { return filepath.Join(userArtifactRoot(), "profiles") }

func profilePath(name string) string {
	return filepath.Join(profilesRoot(), sanitizeFileName(name)+".json")
}

// writeProfileFile writes the profile atomically (temp file + rename) so a
// crash mid-write can never leave a truncated profile behind.
func writeProfileFile(name string, p profileData) error {
	root := profilesRoot()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	// The temp name stays outside the *.json files listProfiles reads, so a
	// crash before the rename can never surface as a ghost profile.
	f, err := os.CreateTemp(root, ".profile-*.tmp")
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
	return os.Rename(tmp, profilePath(name))
}

func readProfileFile(name string) (profileData, error) {
	var p profileData
	data, err := readBoundedFile(profilePath(name), profileMaxBytes)
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return p, err
	}
	return p, nil
}

// listProfiles returns saved profile names (file stems), alphabetically.
// Unreadable directories or non-JSON files are ignored.
func listProfiles() []string {
	entries, err := os.ReadDir(profilesRoot())
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		out = append(out, strings.TrimSuffix(e.Name(), ".json"))
	}
	sort.Strings(out)
	return out
}

// currentProfile snapshots the setup form.
func (a *app) currentProfile() profileData {
	layout := a.profileCanvasLayouts()
	pages := make([]profilePage, 0, len(a.configs))
	for i, cfg := range a.configs {
		pg := profilePage{
			Name: cfg.name, URL: cfg.url, Vars: cfg.vars, InjectJS: cfg.injectJS,
			NetworkOffline: cfg.networkOffline, NetworkLatencyMs: cfg.networkLatencyMs,
			NetworkDownloadKbps: cfg.networkDownloadKbps, NetworkUploadKbps: cfg.networkUploadKbps, NetworkPreset: cfg.networkPreset,
			ResW: cfg.resW, ResH: cfg.resH,
		}
		if i < len(layout) {
			cp := layout[i]
			pg.Canvas = &cp
		}
		pages = append(pages, pg)
	}
	return profileData{
		Template:     a.template,
		ViewMode:     a.viewMode,
		UAPreset:     a.uaPreset,
		UACustom:     a.uaCustom,
		ShareStorage: a.shareStorage,
		PrimaryOnly:  a.primaryOnly,
		Record:       a.record,
		Diagnostics:  a.diagnostics,
		SyncDelay:    a.syncDelay,
		Pages:        pages,
	}
}

// applyProfile loads a profile into the setup form, replacing the rows.
// Values are treated as untrusted (files can be edited by hand): page count,
// view mode, UA preset and resolutions are validated or clamped. Fresh row ids
// keep the UI's per-row keys unique.
func (a *app) applyProfile(p profileData) error {
	if len(p.Pages) < 1 || len(p.Pages) > 10 {
		return fmt.Errorf("%s", a.tr("err.profilesPages"))
	}
	preset := uaDefault
	for _, up := range uaPresets {
		if up.key == p.UAPreset {
			preset = up.key
			break
		}
	}
	viewMode := "desktop"
	if p.ViewMode == "mobile" || p.ViewMode == "free" {
		viewMode = p.ViewMode
	}
	configs := make([]*pageConfig, 0, len(p.Pages))
	pendingCanvas := make([]profileCanvasLayout, 0, len(p.Pages))
	hasCanvas := false
	for _, pg := range p.Pages {
		if len(pg.InjectJS) > maxInjectedJSBytes {
			return fmt.Errorf("%s", a.tr("err.injectTooLong", maxInjectedJSBytes))
		}
		if _, err := makeNetworkConditions(pg.NetworkOffline, pg.NetworkLatencyMs, pg.NetworkDownloadKbps, pg.NetworkUploadKbps); err != nil {
			return fmt.Errorf("%s", a.tr("err.networkConditions"))
		}
		a.configSeq++
		configs = append(configs, &pageConfig{
			id:   fmt.Sprintf("c%d", a.configSeq),
			name: pg.Name, url: pg.URL, vars: pg.Vars, injectJS: pg.InjectJS,
			networkOffline: pg.NetworkOffline, networkLatencyMs: pg.NetworkLatencyMs,
			networkDownloadKbps: pg.NetworkDownloadKbps, networkUploadKbps: pg.NetworkUploadKbps,
			networkPreset: pg.NetworkPreset,
			resW:          clampRes(pg.ResW, a.resW), resH: clampRes(pg.ResH, a.resH),
		})
		cl := profileCanvasLayout{}
		if pg.Canvas != nil && pg.Canvas.Width > 0 {
			hasCanvas = true
			cl = profileCanvasLayout{
				Width: min(max(pg.Canvas.Width, canvasMinWidth), canvasMaxWidth),
				X:     max(pg.Canvas.X, 0), Y: max(pg.Canvas.Y, 0),
			}
		}
		pendingCanvas = append(pendingCanvas, cl)
	}
	a.configs = configs
	// Fresh row ids open expanded; drop fold state from the previous rows so a
	// long session switching profiles does not accumulate stale entries.
	a.setupCollapsed = map[string]bool{}
	a.template = p.Template
	a.professionalMode = p.Template != "" || viewMode != "desktop" || p.UAPreset != "" && p.UAPreset != uaDefault || p.UACustom != "" || p.ShareStorage || p.PrimaryOnly || p.Record || p.Diagnostics || p.SyncDelay != "" && p.SyncDelay != "100"
	// Per-page resolutions only exist in professional mode; a profile whose pages
	// differ from the mode's preset needs that mode back, or the fields stay
	// hidden while their values still apply.
	presetW, presetH := 1280.0, 800.0
	if r, ok := a.resByMode[viewMode]; ok {
		presetW, presetH = r[0], r[1]
	}
	for _, pg := range p.Pages {
		a.professionalMode = a.professionalMode || strings.TrimSpace(pg.InjectJS) != "" || pg.NetworkOffline || pg.NetworkLatencyMs != 0 || pg.NetworkDownloadKbps != 0 || pg.NetworkUploadKbps != 0 ||
			pg.NetworkPreset == networkPresetCustom ||
			(pg.ResW != 0 && (pg.ResW != presetW || pg.ResH != presetH))
	}
	// lastViewMode = viewMode suppresses the mode-change reseed in the panel,
	// so the profile's per-page resolutions survive.
	a.viewMode, a.lastViewMode = viewMode, viewMode
	a.resW, a.resH = configs[0].resW, configs[0].resH
	// The profile's resolution becomes this mode's remembered preset, so a
	// later mode switch restores it instead of the factory default.
	if a.resByMode == nil {
		a.resByMode = map[string][2]float64{}
	}
	a.resByMode[viewMode] = [2]float64{a.resW, a.resH}
	a.uaPreset = preset
	a.uaCustom = p.UACustom
	a.shareStorage = p.ShareStorage
	a.primaryOnly = p.PrimaryOnly
	a.record = p.Record
	a.diagnostics = p.Diagnostics
	syncDelay := "100"
	for _, v := range syncDelayOptions {
		if v == p.SyncDelay {
			syncDelay = v
			break
		}
	}
	a.syncDelay = syncDelay
	a.mu.Lock()
	if hasCanvas {
		a.pendingCanvasLayout = pendingCanvas
	} else {
		a.pendingCanvasLayout = nil
	}
	a.lastCanvasLayout = nil
	a.mu.Unlock()
	a.invalidate()
	return nil
}

// canvasLayoutsLocked snapshots the live free-canvas arrangement in page order.
// The caller holds a.mu.
func (a *app) canvasLayoutsLocked() []profileCanvasLayout {
	out := make([]profileCanvasLayout, 0, len(a.order))
	for _, id := range a.order {
		if p := a.pages[id]; p == nil || p.closed {
			continue
		}
		w := float64(a.canvasWidthForID(id))
		pos := a.canvasPos[id]
		out = append(out, profileCanvasLayout{Width: w, X: pos[0], Y: pos[1]})
	}
	return out
}

// profileCanvasLayouts returns the arrangement to save with a profile: the live
// task's layout when available, otherwise the layout snapshot from the last task.
func (a *app) profileCanvasLayouts() []profileCanvasLayout {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.order) > 0 {
		return a.canvasLayoutsLocked()
	}
	if len(a.lastCanvasLayout) > 0 {
		return append([]profileCanvasLayout(nil), a.lastCanvasLayout...)
	}
	return nil
}

// requestSaveProfile is the panel's save entry point: a new name saves
// directly, while a name that already exists on disk opens the overwrite
// confirm modal first (renderProfileOverwrite in panel.go).
func (a *app) requestSaveProfile(name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		a.setNoticeErrKey("err.profilesName")
		return
	}
	if _, err := os.Stat(profilePath(name)); err == nil {
		a.profileOverwriteName = name
		a.profileOverwriteOpen = true
		return
	}
	a.saveProfile(name)
}

// saveProfile writes the current form under name, overwriting an existing
// profile of that name.
func (a *app) saveProfile(name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		a.setNoticeErrKey("err.profilesName")
		return
	}
	if err := writeProfileFile(name, a.currentProfile()); err != nil {
		a.setNoticeErrKey("err.profilesWrite", err.Error())
		return
	}
	a.profiles = listProfiles()
	a.profileSel = sanitizeFileName(name)
	a.profileName = a.profileSel
	a.profileNameAuto = a.profileSel
	a.profileNameDirty = false
	a.setNoticeOKKey("notice.profilesSaved", name)
}

// loadProfileIntoForm applies the selected profile to the setup form.
func (a *app) loadProfileIntoForm() {
	if a.profileSel == "" {
		a.setNoticeErrKey("err.profilesPick")
		return
	}
	p, err := readProfileFile(a.profileSel)
	if err != nil {
		a.setNoticeErrKey("err.profilesRead", err.Error())
		return
	}
	if err := a.applyProfile(p); err != nil {
		a.setNoticeErr(err.Error())
		return
	}
	a.setNoticeOKKey("notice.profilesLoaded", a.profileSel)
	a.profileName = a.profileSel
	a.profileNameAuto = a.profileSel
	a.profileNameDirty = false
}

// deleteProfile removes the selected profile file.
func (a *app) deleteProfile() {
	if a.profileSel == "" {
		a.setNoticeErrKey("err.profilesPick")
		return
	}
	name := a.profileSel
	if err := os.Remove(profilePath(name)); err != nil {
		a.setNoticeErrKey("err.profilesDelete", err.Error())
		return
	}
	a.profileSel = ""
	a.profileName = ""
	a.profileNameAuto = ""
	a.profileNameDirty = false
	a.profiles = listProfiles()
	a.setNoticeOKKey("notice.profilesDeleted", name)
}
