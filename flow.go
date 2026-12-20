package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

const maxFlowSteps = 60

type flowPageSnapshot struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Status    string `json:"status"`
	IsPrimary bool   `json:"isPrimary"`
	SyncOn    bool   `json:"syncOn"`
	Syncing   bool   `json:"syncing"`
	Pending   int    `json:"pending"`
	Diverged  bool   `json:"diverged"`
}

type flowStep struct {
	Seq    int                `json:"seq"`
	At     time.Time          `json:"at"`
	Source string             `json:"source"`
	Op     operation          `json:"operation"`
	URL    string             `json:"url"`
	RecSeq int                `json:"recSeq,omitempty"`
	RecDir string             `json:"-"`
	Pages  []flowPageSnapshot `json:"pages"`
}

type flowTimelineView struct {
	open     bool
	selected int
	scroll   ui.ScrollState
}

// recordFlowOpLocked appends one operation to the in-memory runtime timeline.
// It runs even when operation recording is off; recording only adds the linked
// per-step screenshots. The caller holds a.mu.
func (a *app) recordFlowOpLocked(op operation, source string, recSeq int, recDir string) {
	a.flowSeq++
	step := flowStep{
		Seq: a.flowSeq, At: time.Now(), Source: source, Op: op,
		RecSeq: recSeq, RecDir: recDir,
	}
	if p := a.pages[a.primaryID]; p != nil {
		step.URL = p.url
	}
	step.Pages = a.flowSnapshotsLocked()
	a.flowSteps = append(a.flowSteps, step)
	if len(a.flowSteps) > maxFlowSteps {
		a.flowSteps = append([]flowStep(nil), a.flowSteps[len(a.flowSteps)-maxFlowSteps:]...)
	}
}

// recordFlowNavigationLocked records a primary-document navigation in the same
// timeline as clicks/inputs so the flow reads as one sequence.
func (a *app) recordFlowNavigationLocked(url string) {
	a.flowSeq++
	step := flowStep{
		Seq: a.flowSeq, At: time.Now(), Source: "guest",
		Op:  operation{Type: "navigate", Anchor: anchor{Type: "url", Selector: url}},
		URL: url,
	}
	step.Pages = a.flowSnapshotsLocked()
	a.flowSteps = append(a.flowSteps, step)
	if len(a.flowSteps) > maxFlowSteps {
		a.flowSteps = append([]flowStep(nil), a.flowSteps[len(a.flowSteps)-maxFlowSteps:]...)
	}
}

func (a *app) flowSnapshotsLocked() []flowPageSnapshot {
	out := make([]flowPageSnapshot, 0, len(a.order))
	var primary *pageRecord
	if p := a.pages[a.primaryID]; p != nil && !p.closed {
		primary = p
	}
	for _, id := range a.order {
		p := a.pages[id]
		if p == nil || p.closed {
			continue
		}
		pending := 0
		if p.queue != nil {
			pending = p.queue.len()
		}
		if p.replaying {
			pending++
		}
		snap := flowPageSnapshot{
			ID: p.id, Name: p.name, URL: p.url, Status: p.status,
			IsPrimary: p.isPrimary, SyncOn: p.syncOn,
			Syncing: p.status == "ready" && pending > 0, Pending: pending,
		}
		if primary != nil && !p.isPrimary && p.syncOn && p.status == "ready" && p.pendingNav == "" && pending == 0 {
			if want := mapNavigation(primary.base, p.base, primary.url); want != "" && !sameFollowURLNormalized(want, p.url) {
				snap.Diverged = true
			}
		}
		out = append(out, snap)
	}
	return out
}

func (a *app) flowStepsSnapshot() []flowStep {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]flowStep, len(a.flowSteps))
	for i, step := range a.flowSteps {
		out[i] = step
		out[i].Pages = append([]flowPageSnapshot(nil), step.Pages...)
	}
	return out
}

func (a *app) toggleFlowTimeline() {
	a.flowView.open = !a.flowView.open
	if a.flowView.open {
		a.recView.open = false
		a.verifyView.open = false
		a.evidenceView.open = false
		a.diffView.open = false
		a.mu.Lock()
		if n := len(a.flowSteps); n > 0 {
			a.flowView.selected = a.flowSteps[n-1].Seq
		}
		a.mu.Unlock()
	}
	a.invalidate()
}

func flowStepLabel(step flowStep, lang string) string {
	if step.Op.Type == "navigate" {
		return trLang(lang, "flow.navigate", step.Op.Anchor.Selector)
	}
	return describeOp(step.Op, lang)
}

func (a *app) renderFlowOverlay(c *ui.Context, tk *theme.Tokens, barH float32, recording bool) {
	winW, winH := c.Size()
	ui.Overlay(c, func() {
		panel := ui.Column(c).Absolute().Left(panelWidth).Top(barH + toolbarHeight).
			Width(winW - panelWidth).Height(winH - barH - toolbarHeight).Background(tk.BgLayout)
		panel.TabStop(false).AutoFocus()
		if panel.OverlayShortcut(0, ui.KeyEscape) {
			a.toggleFlowTimeline()
			return
		}
		panel.Children(func() {
			steps := a.flowStepsSnapshot()
			ui.Row(c).Grow(1).MinHeight(0).Gap(16).Padding(20).AlignItems(ui.Stretch).Children(func() {
				ui.Column(c).Width(300).MinWidth(220).Gap(8).AlignItems(ui.Stretch).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, lucide.ListTree()).FontSize(16).TextColor(tk.Primary)
						ui.Text(c, a.tr("flow.title")).FontSize(15).Bold().TextColor(tk.TextHeading).Grow(1)
						ui.Text(c, fmt.Sprintf("%d", len(steps))).FontSize(12).TextColor(tk.TextTertiary)
					})
					if len(steps) == 0 {
						ui.Text(c, a.tr("flow.empty")).FontSize(12).TextColor(tk.TextTertiary).Wrap()
						return
					}
					layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true, State: &a.flowView.scroll}, func() {
						ui.Column(c).Gap(4).AlignItems(ui.Stretch).Children(func() {
							for i := len(steps) - 1; i >= 0; i-- {
								step := steps[i]
								selected := step.Seq == a.flowView.selected
								row := ui.ButtonBase(c).Key(fmt.Sprintf("flow-%d", step.Seq)).
									AlignSelf(ui.Stretch).Padding(7, 9).Gap(8).AlignItems(ui.Center).
									Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).
									Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary)
								if selected {
									row.Border(1, tk.Primary).Background(tk.PrimaryFillTertiary)
								} else if row.Hovered() {
									row.Background(tk.FillTertiary)
								}
								row.Children(func() {
									ui.Text(c, fmt.Sprintf("%02d", step.Seq)).FontSize(11).TextColor(tk.TextTertiary).Width(24)
									ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
										ui.Text(c, flowStepLabel(step, a.currentLang())).FontSize(12).TextColor(tk.Text).SingleLine()
										ui.Text(c, step.At.Local().Format("15:04:05")+" · "+recSourceLabel(step.Source, a.currentLang())).
											FontSize(10).TextColor(tk.TextTertiary).SingleLine()
									})
									if step.RecSeq > 0 {
										ui.Icon(c, lucide.Image()).FontSize(12).TextColor(tk.TextTertiary)
									}
								})
								if row.Clicked() {
									a.flowView.selected = step.Seq
									a.invalidate()
								}
							}
						})
					}).Grow(1)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(12).AlignItems(ui.Stretch).Children(func() {
					var selected *flowStep
					for i := range steps {
						if steps[i].Seq == a.flowView.selected {
							selected = &steps[i]
							break
						}
					}
					if selected == nil && len(steps) > 0 {
						selected = &steps[len(steps)-1]
					}
					if selected == nil {
						return
					}
					ui.Column(c).Gap(4).AlignItems(ui.Stretch).Children(func() {
						ui.Text(c, flowStepLabel(*selected, a.currentLang())).FontSize(16).Bold().TextColor(tk.TextHeading).Wrap()
						ui.Text(c, fmt.Sprintf("#%d · %s · %s", selected.Seq, selected.At.Local().Format("15:04:05"), recSourceLabel(selected.Source, a.currentLang()))).
							FontSize(12).TextColor(tk.TextTertiary)
					})
					shots := flowStepShots(*selected)
					layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
						ui.Column(c).Gap(10).AlignItems(ui.Stretch).Children(func() {
							if len(selected.Pages) == 0 {
								ui.Text(c, a.tr("flow.noPages")).FontSize(12).TextColor(tk.TextTertiary)
							}
							for _, pg := range selected.Pages {
								ck := c.Key("flow-page-" + pg.ID)
								ui.Column(ck).Gap(8).Padding(12).Radius(tk.BorderRadiusLG).AlignItems(ui.Stretch).
									Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Children(func() {
									ui.Row(ck).Gap(8).AlignItems(ui.Center).Children(func() {
										ui.Text(ck, pg.Name).FontSize(13).Bold().TextColor(tk.TextHeading).Grow(1).MinWidth(0).SingleLine()
										if pg.IsPrimary {
											display.Tag(ck, a.tr("ui.primaryTag"), display.TagProps{Color: display.TagProcessing, Size: theme.Small, Round: true})
										}
										color := pageStatusColor(pg.Status)
										label := a.pageStatusLabel(pg.Status)
										if pg.Diverged {
											color, label = display.TagWarning, a.tr("ui.page.diverged")
										}
										display.Tag(ck, label, display.TagProps{Color: color, Size: theme.Small, Round: true})
									})
									ui.Text(ck, pg.URL).FontSize(11).TextColor(tk.TextTertiary).Wrap()
									if shotPath := shots[pg.ID]; shotPath != "" {
										if src := a.recImage(shotPath); src != nil {
											ui.Box(ck).Height(180).AlignSelf(ui.Stretch).Clip().Radius(6).
												Background(tk.BgLayout).Children(func() {
												ui.Image(ck, src).Size(260, 180).Fit(ui.Contain)
											})
										}
									}
								})
							}
							if selected.RecSeq > 0 && len(shots) == 0 {
								ui.Text(c, a.tr("flow.shotsPending")).FontSize(11).TextColor(tk.TextTertiary)
							} else if selected.Op.Type == "navigate" {
								ui.Text(c, a.tr("flow.navigateSnapshot")).FontSize(11).TextColor(tk.TextTertiary)
							} else if selected.RecSeq == 0 && !recording {
								ui.Text(c, a.tr("flow.noRecording")).FontSize(11).TextColor(tk.TextTertiary)
							}
						})
					}).Grow(1)
				})
			})
		})
	})
}

// flowStepShots maps page IDs to screenshots captured for the linked recorder
// step. Duplicate page names are matched in directory order (the recorder
// suffixes them _2, _3, …).
func flowStepShots(step flowStep) map[string]string {
	out := map[string]string{}
	if step.RecSeq <= 0 || step.RecDir == "" {
		return out
	}
	dir := filepath.Join(step.RecDir, "steps", fmt.Sprintf("%04d", step.RecSeq))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	byName := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".png") {
			continue
		}
		stem := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		byName[stem] = filepath.Join(dir, e.Name())
	}
	used := map[string]int{}
	for _, pg := range step.Pages {
		stem := sanitizeFileName(pg.Name)
		used[stem]++
		if used[stem] > 1 {
			stem = fmt.Sprintf("%s_%d", stem, used[stem])
		}
		if p := byName[stem]; p != "" {
			out[pg.ID] = p
		} else if p := byName[sanitizeFileName(pg.Name)]; p != "" && used[sanitizeFileName(pg.Name)] == 1 {
			out[pg.ID] = p
		}
	}
	return out
}

// renderFlowToggleButton is a compact toolbar entry shown while a task runs.
func (a *app) renderFlowToggleButton(c *ui.Context, tk *theme.Tokens) {
	label := a.tr("flow.toggle")
	if a.flowView.open {
		label = a.tr("flow.close")
	}
	a.toggleIconButton(c, tk, lucide.ListTree(), label, a.flowView.open, func() { a.toggleFlowTimeline() })
}
