package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

const (
	maxRecentTasks   = 3
	recentMaxBytes   = 256 << 10
	recentTitleRunes = 80
)

// recentTask is a lightweight snapshot of a launched task, kept separately
// from settings.json so the comparable settings struct stays small and stable.
type recentTask struct {
	Title   string      `json:"title"`
	SavedAt string      `json:"savedAt"`
	Profile profileData `json:"profile"`
}

func recentTasksPath() string { return filepath.Join(userArtifactRoot(), "recent-tasks.json") }

func sanitizeRecentTasks(in []recentTask) []recentTask {
	out := make([]recentTask, 0, maxRecentTasks)
	for _, rt := range in {
		if len(rt.Profile.Pages) < 1 || len(rt.Profile.Pages) > 10 {
			continue
		}
		rt.Title = truncateRunes(strings.TrimSpace(rt.Title), recentTitleRunes)
		if rt.Title == "" {
			if n := strings.TrimSpace(rt.Profile.Pages[0].Name); n != "" {
				rt.Title = n
			} else {
				rt.Title = defaultPageName(rt.Profile.Pages[0].URL)
			}
		}
		// Keep recents compact: injected scripts are not page-group setup and
		// can be large, so strip them from the persisted snapshot.
		for i := range rt.Profile.Pages {
			rt.Profile.Pages[i].InjectJS = ""
		}
		out = append(out, rt)
		if len(out) >= maxRecentTasks {
			break
		}
	}
	return out
}

func loadRecentTasks() []recentTask {
	data, err := readBoundedFile(recentTasksPath(), recentMaxBytes)
	if err != nil {
		return nil
	}
	var list []recentTask
	if json.Unmarshal(data, &list) != nil {
		return nil
	}
	return sanitizeRecentTasks(list)
}

func writeRecentTasks(list []recentTask) error {
	path := recentTasksPath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(sanitizeRecentTasks(list), "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "recent-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func recentTaskFromRequest(req startRequest) recentTask {
	pages := make([]profilePage, 0, len(req.pages))
	for _, rp := range req.pages {
		cfg := &pageConfig{
			networkOffline:      rp.network.Offline,
			networkLatencyMs:    float64(rp.network.Latency) / float64(time.Millisecond),
			networkDownloadKbps: float64(rp.network.DownloadThroughput) / 125,
			networkUploadKbps:   float64(rp.network.UploadThroughput) / 125,
		}
		pages = append(pages, profilePage{
			Name: rp.name, URL: rp.url, ResW: rp.resW, ResH: rp.resH,
			NetworkOffline: cfg.networkOffline, NetworkLatencyMs: cfg.networkLatencyMs,
			NetworkDownloadKbps: cfg.networkDownloadKbps, NetworkUploadKbps: cfg.networkUploadKbps,
			NetworkPreset: networkPreset(cfg),
		})
	}
	title := ""
	if len(req.pages) > 0 {
		title = strings.TrimSpace(req.pages[0].name)
		if title == "" {
			title = defaultPageName(req.pages[0].url)
		}
	}
	syncDelay := fmt.Sprintf("%d", req.syncDelay.Milliseconds())
	validDelay := false
	for _, v := range syncDelayOptions {
		if v == syncDelay {
			validDelay = true
			break
		}
	}
	if !validDelay {
		syncDelay = "100"
	}
	uaPreset, uaCustom := uaDefault, ""
	if strings.TrimSpace(req.userAgent) != "" {
		uaPreset, uaCustom = uaCustom, req.userAgent
	}
	viewMode := req.viewMode
	if viewMode != "mobile" && viewMode != "free" {
		viewMode = "desktop"
	}
	return recentTask{
		Title:   title,
		SavedAt: time.Now().Format(time.RFC3339),
		Profile: profileData{
			ViewMode:     viewMode,
			UAPreset:     uaPreset,
			UACustom:     uaCustom,
			ShareStorage: req.shareStorage,
			PrimaryOnly:  req.primaryOnly,
			Record:       req.record,
			Diagnostics:  req.diagnostics,
			SyncDelay:    syncDelay,
			Pages:        pages,
		},
	}
}

func recentTaskKey(rt recentTask) string {
	var b strings.Builder
	b.WriteString(rt.Profile.Template)
	for _, p := range rt.Profile.Pages {
		b.WriteString("|")
		b.WriteString(p.URL)
		b.WriteString("|")
		b.WriteString(p.Vars)
	}
	return b.String()
}

// rememberRecentTask prepends a task, deduplicating the same page group and
// keeping at most three entries.
func (a *app) rememberRecentTask(rt recentTask) {
	key := recentTaskKey(rt)
	next := []recentTask{rt}
	for _, old := range a.recents {
		if len(next) >= maxRecentTasks {
			break
		}
		if recentTaskKey(old) != key {
			next = append(next, old)
		}
	}
	next = sanitizeRecentTasks(next)
	if err := writeRecentTasks(next); err != nil {
		return
	}
	a.recents = next
}

func (a *app) applyRecentTask(rt recentTask) {
	if err := a.applyProfile(rt.Profile); err != nil {
		a.setNoticeErr(err.Error())
		return
	}
	a.setNoticeOKKey("notice.recentLoaded", rt.Title)
}

func (a *app) renderRecentTasks(c *ui.Context, tk *theme.Tokens) {
	if len(a.recents) == 0 {
		return
	}
	ui.Column(c).Gap(6).AlignItems(ui.Stretch).Children(func() {
		a.fieldLabel(c, tk, a.tr("ui.recent"))
		for i, rt := range a.recents {
			rt := rt
			mode := a.tr("ui.viewMode.desktop")
			switch rt.Profile.ViewMode {
			case "mobile":
				mode = a.tr("ui.viewMode.mobile")
			case "free":
				mode = a.tr("ui.viewMode.free")
			}
			meta := a.tr("ui.recent.meta", len(rt.Profile.Pages), mode)
			if len(rt.Profile.Pages) == 1 {
				meta = a.tr("ui.recent.metaOne", len(rt.Profile.Pages), mode)
			}
			// Recent tasks are one compact scan-line each: title, then mode and
			// page count. The tooltip keeps the full title and first URL so a
			// truncated long title stays readable on hover.
			tip := rt.Title
			if meta != "" {
				tip += " · " + meta
			}
			if len(rt.Profile.Pages) > 0 && rt.Profile.Pages[0].URL != "" {
				tip += " · " + rt.Profile.Pages[0].URL
			}
			card := ui.ButtonBase(c).Key(fmt.Sprintf("recent-%d", i)).Label(rt.Title).
				AlignSelf(ui.Stretch).MinHeight(34).Padding(7, 10).Gap(8).AlignItems(ui.Center).
				Radius(tk.BorderRadius).Background(tk.BgContainerSecondary).
				Border(1, tk.BorderSecondary).Cursor(ui.CursorPointer).Tooltip(tip)
			if card.Hovered() {
				card.Border(1, tk.Primary).Background(tk.PrimaryFillTertiary)
			}
			card.Children(func() {
				ui.Icon(c, lucide.History()).FontSize(14).TextColor(tk.TextSecondary).Shrink(0)
				ui.Text(c, rt.Title).FontSize(13).Bold().TextColor(tk.TextHeading).Shrink(0).MaxWidth(140).SingleLine()
				ui.Text(c, "· "+meta).FontSize(11).TextColor(tk.TextTertiary).Grow(1).MinWidth(0).SingleLine()
				ui.Icon(c, lucide.ChevronRight()).FontSize(14).TextColor(tk.TextTertiary).Shrink(0)
			})
			if card.Clicked() {
				a.applyRecentTask(rt)
			}
		}
	})
}
