package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

type evidenceItem struct {
	Kind  string // screenshot | recording | verification
	Title string
	Path  string
	IsDir bool
	At    time.Time
	Meta  string
}

type evidenceView struct {
	open   bool
	items  []evidenceItem
	scroll ui.ScrollState
}

func evidenceRoot() string { return filepath.Dir(profilesRoot()) }

func parseArtifactTime(name string, fallback time.Time) time.Time {
	for _, layout := range []string{"20060102-150405", "20060102-150405.000000000"} {
		if i := strings.LastIndex(name, "_"); i >= 0 && i+1 < len(name) {
			if t, err := time.ParseInLocation(layout, name[i+1:], time.Local); err == nil {
				return t
			}
		}
	}
	return fallback
}

// scanEvidence merges the three artifact roots into one newest-first timeline.
// It reads only small metadata files, never page screenshots, so opening the
// panel stays cheap regardless of how many captures exist.
func scanEvidence(lang string) []evidenceItem {
	root := evidenceRoot()
	var out []evidenceItem

	if entries, err := os.ReadDir(filepath.Join(root, "screenshots")); err == nil {
		if len(entries) > 80 {
			entries = entries[len(entries)-80:]
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			dir := filepath.Join(root, "screenshots", e.Name())
			info, err := e.Info()
			at := time.Time{}
			if err == nil {
				at = info.ModTime()
			}
			at = parseArtifactTime(e.Name(), at)
			meta := ""
			if files, err := os.ReadDir(dir); err == nil {
				n := 0
				for _, f := range files {
					if !f.IsDir() && strings.EqualFold(filepath.Ext(f.Name()), ".png") {
						n++
					}
				}
				meta = trLang(lang, "evidence.pngCount", n)
			}
			out = append(out, evidenceItem{Kind: "screenshot", Title: e.Name(), Path: dir, IsDir: true, At: at, Meta: meta})
		}
	}

	for _, m := range scanRecordings(recordingsRoot()) {
		out = append(out, evidenceItem{
			Kind: "recording", Title: m.title(), Path: m.dir, IsDir: true,
			At: m.startedAt, Meta: recMetaLine(m, lang),
		})
	}

	if entries, err := os.ReadDir(verificationRoot()); err == nil {
		if len(entries) > 80 {
			entries = entries[len(entries)-80:]
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			dir := filepath.Join(verificationRoot(), e.Name())
			info, err := e.Info()
			at := time.Time{}
			if err == nil {
				at = info.ModTime()
			}
			at = parseArtifactTime(e.Name(), at)
			path := dir
			isDir := true
			meta := ""
			if data, err := readBoundedFile(filepath.Join(dir, "verification.json"), 1<<20); err == nil {
				var rep verificationReport
				if json.Unmarshal(data, &rep) == nil {
					if t := parseRecTime(rep.EndedAt); !t.IsZero() {
						at = t.Local()
					}
					status := rep.Status
					switch rep.Status {
					case "pass":
						status = trLang(lang, "ui.verify.pass")
					case "fail":
						status = trLang(lang, "ui.verify.fail")
					}
					meta = trLang(lang, "evidence.verifyMeta", status, len(rep.Pages))
				}
			}
			if _, err := os.Stat(filepath.Join(dir, verificationHTMLName)); err == nil {
				path = filepath.Join(dir, verificationHTMLName)
				isDir = false
			}
			out = append(out, evidenceItem{Kind: "verification", Title: e.Name(), Path: path, IsDir: isDir, At: at, Meta: meta})
		}
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	if len(out) > 80 {
		out = out[:80]
	}
	return out
}

func (a *app) refreshEvidence() {
	a.evidenceView.items = scanEvidence(a.currentLang())
}

func (a *app) toggleEvidence() {
	a.evidenceView.open = !a.evidenceView.open
	if a.evidenceView.open {
		a.recView.open = false
		a.verifyView.open = false
		a.flowView.open = false
		a.diffView.open = false
		a.refreshEvidence()
	}
	a.invalidate()
}

func evidenceKindLabel(item evidenceItem, lang string) string {
	switch item.Kind {
	case "screenshot":
		return trLang(lang, "evidence.kind.screenshot")
	case "recording":
		return trLang(lang, "evidence.kind.recording")
	case "verification":
		return trLang(lang, "evidence.kind.verification")
	default:
		return item.Kind
	}
}

func evidenceKindIcon(kind string) *ui.SVG {
	switch kind {
	case "screenshot":
		return lucide.Image()
	case "recording":
		return lucide.Clock()
	case "verification":
		return lucide.ShieldCheck()
	default:
		return lucide.Files()
	}
}

func (a *app) renderEvidenceOverlay(c *ui.Context, tk *theme.Tokens, barH float32) {
	winW, winH := c.Size()
	ui.Overlay(c, func() {
		panel := ui.Column(c).Absolute().Left(panelWidth).Top(barH + toolbarHeight).
			Width(winW - panelWidth).Height(winH - barH - toolbarHeight).Background(tk.BgLayout)
		panel.TabStop(false).AutoFocus()
		if panel.OverlayShortcut(0, ui.KeyEscape) {
			a.toggleEvidence()
			return
		}
		panel.Children(func() {
			ui.Column(c).Grow(1).Gap(12).Padding(20).AlignItems(ui.Stretch).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, lucide.Files()).FontSize(17).TextColor(tk.Primary)
					ui.Text(c, a.tr("evidence.title")).FontSize(15).Bold().TextColor(tk.TextHeading).Grow(1)
					a.iconButton(c, tk, lucide.RefreshCw(), a.tr("evidence.refresh"), func() {
						a.refreshEvidence()
						a.invalidate()
					})
				})
				if len(a.evidenceView.items) == 0 {
					ui.Text(c, a.tr("evidence.empty")).FontSize(13).TextColor(tk.TextTertiary).Wrap()
					return
				}
				layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true, State: &a.evidenceView.scroll}, func() {
					ui.Column(c).Gap(8).AlignItems(ui.Stretch).Children(func() {
						for i, item := range a.evidenceView.items {
							item := item
							ck := c.Key(fmt.Sprintf("evidence-%d", i))
							ui.Row(ck).Gap(10).AlignItems(ui.Center).Padding(10, 12).Radius(tk.BorderRadiusLG).
								Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Children(func() {
								ui.Icon(ck, evidenceKindIcon(item.Kind)).FontSize(16).TextColor(tk.Primary).Shrink(0)
								ui.Column(ck).Grow(1).MinWidth(0).Gap(2).Children(func() {
									ui.Row(ck).Gap(6).AlignItems(ui.Center).Children(func() {
										ui.Text(ck, evidenceKindLabel(item, a.currentLang())).FontSize(11).Bold().TextColor(tk.TextSecondary)
										if !item.At.IsZero() {
											ui.Text(ck, item.At.Local().Format("2006-01-02 15:04:05")).FontSize(11).TextColor(tk.TextTertiary)
										}
									})
									ui.Text(ck, item.Title).FontSize(13).Bold().TextColor(tk.TextHeading).SingleLine()
									meta := item.Meta
									if meta != "" {
										meta += " · "
									}
									meta += item.Path
									ui.Text(ck, meta).FontSize(11).TextColor(tk.TextTertiary).SingleLine()
								})
								label := a.tr("ui.openReport")
								if item.IsDir {
									label = a.tr("ui.openFolder")
								}
								if action.Button(ck, label, action.ButtonProps{Variant: action.Default, Size: theme.Small}).Clicked() {
									c.OpenURL(fileURL(item.Path))
								}
							})
						}
					})
				}).Grow(1)
			})
		})
	})
}

func (a *app) renderEvidenceButton(c *ui.Context, tk *theme.Tokens) {
	label := a.tr("evidence.toggle")
	if a.evidenceView.open {
		label = a.tr("evidence.close")
	}
	a.toggleIconButton(c, tk, lucide.Files(), label, a.evidenceView.open, func() { a.toggleEvidence() })
}
