package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

const (
	pageDiffMaxText  = 4000
	pageDiffMaxLines = 80
	pageDiffCardW    = 320
)

const pageDiffEvalScript = `(() => {
  let text = '';
  try { text = ((document.body && document.body.innerText) || '').slice(0, 4000); } catch {}
  return JSON.stringify({
    title: (document.title || '').slice(0, 300),
    url: (location.href || '').slice(0, 1000),
    text,
    readyState: document.readyState || '',
  });
})();`

type pageDiffSnapshot struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	URL       string   `json:"url"`
	Title     string   `json:"title"`
	Text      string   `json:"text"`
	Status    string   `json:"status"`
	Error     string   `json:"error,omitempty"`
	ShotError string   `json:"shotError,omitempty"`
	Lines     []string `json:"-"`
}

type pageDiffLine struct {
	Text    string
	Changed bool
}

type pageDiffPage struct {
	Snapshot       pageDiffSnapshot
	TitleDifferent bool
	URLDifferent   bool
	Different      bool
	Lines          []pageDiffLine
	Missing        int
	ChangedCount   int
}

type pageDiffResult struct {
	Pages          []pageDiffPage
	DifferentCount int
	IdenticalCount int
}

type pageDiffView struct {
	open     bool
	onlyDiff bool
	scroll   ui.ScrollState
	imgs     map[string]ui.ImageSource
}

func normalizePageDiffLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func pageDiffTextLines(text string) []string {
	raw := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		norm := normalizePageDiffLine(line)
		if norm == "" {
			continue
		}
		lines = append(lines, norm)
		if len(lines) >= pageDiffMaxLines {
			break
		}
	}
	return lines
}

// computePageDiff compares every page against the first (primary) snapshot.
// Title and normalized body-text lines identify content differences; URLs are
// shown side by side but locale/host variants are expected to differ.
func computePageDiff(snaps []pageDiffSnapshot) pageDiffResult {
	result := pageDiffResult{Pages: make([]pageDiffPage, 0, len(snaps))}
	if len(snaps) == 0 {
		return result
	}
	primary := snaps[0]
	primaryTitle := normalizePageDiffLine(primary.Title)
	primaryLines := pageDiffTextLines(primary.Text)
	primaryCount := make(map[string]int, len(primaryLines))
	for _, line := range primaryLines {
		primaryCount[line]++
	}
	for i, snap := range snaps {
		snap.Lines = pageDiffTextLines(snap.Text)
		page := pageDiffPage{Snapshot: snap}
		if i > 0 {
			page.TitleDifferent = normalizePageDiffLine(snap.Title) != primaryTitle
			page.URLDifferent = strings.TrimSpace(snap.URL) != strings.TrimSpace(primary.URL)
			seen := map[string]int{}
			for _, line := range snap.Lines {
				changed := primaryCount[line] == 0
				if !changed {
					seen[line]++
					if seen[line] > primaryCount[line] {
						changed = true
					}
				}
				if changed {
					page.ChangedCount++
				}
				page.Lines = append(page.Lines, pageDiffLine{Text: line, Changed: changed})
			}
			// Count primary lines absent from this page (multiset-aware).
			pageSeen := map[string]int{}
			for _, line := range snap.Lines {
				pageSeen[line]++
			}
			for line, n := range primaryCount {
				if d := n - pageSeen[line]; d > 0 {
					page.Missing += d
				}
			}
			page.Different = page.TitleDifferent || page.ChangedCount > 0 || page.Missing > 0 || snap.Error != "" || primary.Error != ""
		} else {
			for _, line := range snap.Lines {
				page.Lines = append(page.Lines, pageDiffLine{Text: line})
			}
		}
		if page.Different {
			result.DifferentCount++
		} else {
			result.IdenticalCount++
		}
		result.Pages = append(result.Pages, page)
	}
	return result
}

func (a *app) togglePageDiff() {
	a.diffView.open = !a.diffView.open
	if a.diffView.open {
		a.recView.open = false
		a.verifyView.open = false
		a.flowView.open = false
		a.evidenceView.open = false
		a.refreshPageDiff()
	}
	a.invalidate()
}

func (a *app) refreshPageDiff() {
	a.mu.Lock()
	if a.status != "running" {
		a.diffBusy = false
		a.diffErr = a.tr("err.pagediffNotRunning")
		a.diffSnapshots = nil
		a.diffShots = map[string][]byte{}
		a.mu.Unlock()
		a.diffView.imgs = map[string]ui.ImageSource{}
		a.invalidate()
		return
	}
	taskID := a.taskID
	type pageTarget struct {
		id, name, url, status string
		rec                   *pageRecord
	}
	targets := make([]pageTarget, 0, len(a.order))
	for _, id := range a.order {
		p := a.pages[id]
		if p == nil || p.closed || p.view == nil {
			continue
		}
		targets = append(targets, pageTarget{id: p.id, name: p.name, url: p.url, status: p.status, rec: p})
	}
	a.diffBusy = true
	a.diffErr = ""
	a.diffTaskID = taskID
	a.diffSnapshots = nil
	a.diffShots = map[string][]byte{}
	a.mu.Unlock()
	a.diffView.imgs = map[string]ui.ImageSource{}
	a.invalidate()
	if len(targets) == 0 {
		a.mu.Lock()
		if a.diffTaskID == taskID {
			a.diffBusy = false
			a.diffErr = a.tr("err.noPages")
		}
		a.mu.Unlock()
		a.invalidate()
		return
	}
	go func() {
		snaps := make([]pageDiffSnapshot, len(targets))
		shots := make(map[string][]byte, len(targets))
		var wg sync.WaitGroup
		for i, t := range targets {
			wg.Add(1)
			go func(i int, t pageTarget) {
				defer wg.Done()
				snap := pageDiffSnapshot{ID: t.id, Name: t.name, URL: t.url, Status: t.status}
				a.mu.Lock()
				var view *mygo.WebView
				if a.taskID == taskID && a.status == "running" {
					if p := a.pages[t.id]; p != nil && !p.closed && p.view != nil {
						view = p.view
					}
				}
				a.mu.Unlock()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				if view == nil {
					cancel()
					snap.Error = "page is no longer running"
				} else if raw, err := view.Page().EvalContext(ctx, pageDiffEvalScript); err != nil {
					cancel()
					snap.Error = err.Error()
				} else {
					cancel()
					var got struct {
						Title      string `json:"title"`
						URL        string `json:"url"`
						Text       string `json:"text"`
						ReadyState string `json:"readyState"`
					}
					if err := decodeVerificationEval(raw, &got); err != nil {
						snap.Error = "invalid page response"
					} else {
						snap.Title = got.Title
						snap.Text = got.Text
						if got.URL != "" {
							snap.URL = got.URL
						}
					}
				}
				if _, png, err := a.capturePNGForTask(taskID, t.id, 5*time.Second); err == nil {
					if len(png) > 0 {
						shots[t.id] = png
					}
				} else {
					snap.ShotError = err.Error()
				}
				snaps[i] = snap
			}(i, t)
		}
		wg.Wait()
		a.mu.Lock()
		if a.taskID == taskID && a.diffTaskID == taskID {
			a.diffSnapshots = snaps
			a.diffShots = shots
			a.diffBusy = false
			a.diffErr = ""
		}
		a.mu.Unlock()
		a.invalidate()
	}()
}

func (a *app) pageDiffState() ([]pageDiffSnapshot, map[string][]byte, bool, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	snaps := make([]pageDiffSnapshot, len(a.diffSnapshots))
	copy(snaps, a.diffSnapshots)
	shots := make(map[string][]byte, len(a.diffShots))
	for k, v := range a.diffShots {
		shots[k] = v
	}
	return snaps, shots, a.diffBusy, a.diffErr
}

func (a *app) renderPageDiffButton(c *ui.Context, tk *theme.Tokens) {
	label := a.tr("pagediff.toggle")
	if a.diffView.open {
		label = a.tr("pagediff.close")
	}
	a.toggleIconButton(c, tk, lucide.GitCompareArrows(), label, a.diffView.open, func() { a.togglePageDiff() })
}

// scrollPageDiff moves the horizontal card strip by one card (or back) so
// pages beyond the window edge stay discoverable without a visible scrollbar.
func (a *app) scrollPageDiff(dx float32) {
	x := a.diffView.scroll.X + dx
	if x < 0 {
		x = 0
	}
	if maxX := a.diffView.scroll.MaxX; maxX > 0 && x > maxX {
		x = maxX
	}
	a.diffView.scroll.X = x
	a.invalidate()
}

func (a *app) renderPageDiffOverlay(c *ui.Context, tk *theme.Tokens, barH float32) {
	winW, winH := c.Size()
	ui.Overlay(c, func() {
		panel := ui.Column(c).Absolute().Left(panelWidth).Top(barH + toolbarHeight).
			Width(winW - panelWidth).Height(winH - barH - toolbarHeight).Background(tk.BgLayout)
		panel.TabStop(false).AutoFocus()
		if panel.OverlayShortcut(0, ui.KeyEscape) {
			a.togglePageDiff()
			return
		}
		panel.Children(func() {
			snaps, shots, busy, errText := a.pageDiffState()
			diff := computePageDiff(snaps)
			ui.Column(c).Grow(1).MinHeight(0).Gap(12).Padding(20).AlignItems(ui.Stretch).Children(func() {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, lucide.GitCompareArrows()).FontSize(17).TextColor(tk.Primary)
					ui.Text(c, a.tr("pagediff.title")).FontSize(15).Bold().TextColor(tk.TextHeading)
					summary := a.tr("pagediff.summary", diff.IdenticalCount, len(diff.Pages))
					if diff.DifferentCount > 0 {
						summary = a.tr("pagediff.summaryDiff", diff.DifferentCount, len(diff.Pages))
					}
					ui.Text(c, summary).FontSize(12).TextColor(tk.TextSecondary).Grow(1).MinWidth(0).SingleLine()
					if len(diff.Pages) > 1 {
						a.iconButton(c, tk, lucide.ChevronLeft(), a.tr("pagediff.scrollPrev"), func() {
							a.scrollPageDiff(-(pageDiffCardW + 12))
						})
						a.iconButton(c, tk, lucide.ChevronRight(), a.tr("pagediff.scrollNext"), func() {
							a.scrollPageDiff(pageDiffCardW + 12)
						})
					}
					if action.Button(c, a.tr("pagediff.onlyDiff"), action.ButtonProps{Variant: action.Default, Size: theme.Small}).Clicked() {
						a.diffView.onlyDiff = !a.diffView.onlyDiff
					}
					a.iconButton(c, tk, lucide.RefreshCw(), a.tr("pagediff.refresh"), func() { a.refreshPageDiff() }, busy)
				})
				if errText != "" {
					ui.Text(c, errText).FontSize(12).TextColor(tk.Error).Wrap()
				}
				if busy {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
						ui.Text(c, a.tr("pagediff.running")).FontSize(12).TextColor(tk.TextSecondary)
					})
				}
				if len(diff.Pages) == 0 {
					if !busy {
						ui.Text(c, a.tr("pagediff.empty")).FontSize(13).TextColor(tk.TextTertiary).Wrap()
					}
					return
				}
				show := make([]pageDiffPage, 0, len(diff.Pages))
				for i, page := range diff.Pages {
					if i == 0 || !a.diffView.onlyDiff || page.Different {
						show = append(show, page)
					}
				}
				if len(show) == 0 {
					ui.Text(c, a.tr("pagediff.noDiff")).FontSize(13).TextColor(tk.TextTertiary).Wrap()
					return
				}
				layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Horizontal, Fade: true, State: &a.diffView.scroll}, func() {
					ui.Row(c).Gap(12).AlignItems(ui.Stretch).Children(func() {
						cardH := max(float32(winH)-barH-toolbarHeight-190, 360)
						for _, page := range show {
							page := page
							a.renderPageDiffCard(c, tk, page, shots[page.Snapshot.ID], cardH)
						}
					})
				}).Grow(1)
			})
		})
	})
}

func (a *app) renderPageDiffCard(c *ui.Context, tk *theme.Tokens, page pageDiffPage, png []byte, cardH float32) {
	snap := page.Snapshot
	ck := c.Key("pagediff-" + snap.ID)
	ui.Column(ck).Width(pageDiffCardW).Height(cardH).Gap(8).Padding(12).Radius(tk.BorderRadiusLG).
		AlignItems(ui.Stretch).Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Children(func() {
		ui.Row(ck).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(ck, snap.Name).FontSize(13).Bold().TextColor(tk.TextHeading).Grow(1).MinWidth(0).SingleLine()
			if snap.Status == "ready" {
				display.Tag(ck, a.tr("page.ready"), display.TagProps{Color: display.TagSuccess, Size: theme.Small, Round: true})
			} else {
				display.Tag(ck, a.pageStatusLabel(snap.Status), display.TagProps{Color: pageStatusColor(snap.Status), Size: theme.Small, Round: true})
			}
			if page.Different {
				display.Tag(ck, a.tr("pagediff.diffTag"), display.TagProps{Color: display.TagWarning, Size: theme.Small, Round: true})
			} else {
				display.Tag(ck, a.tr("pagediff.sameTag"), display.TagProps{Color: display.TagSuccess, Size: theme.Small, Round: true})
			}
		})
		if snap.Error != "" {
			ui.Text(ck, snap.Error).FontSize(11).TextColor(tk.Error).Wrap()
		}
		ui.Text(ck, snap.URL).FontSize(10).TextColor(tk.TextTertiary).SingleLine()
		if png != nil {
			if a.diffView.imgs == nil {
				a.diffView.imgs = map[string]ui.ImageSource{}
			}
			src, ok := a.diffView.imgs[snap.ID]
			if !ok {
				src = decodeThumb(png, 360)
				a.diffView.imgs[snap.ID] = src
			}
			if src != nil {
				ui.Box(ck).Height(150).AlignSelf(ui.Stretch).Clip().Radius(6).Background(tk.BgLayout).Children(func() {
					ui.Image(ck, src).Size(pageDiffCardW-24, 150).Fit(ui.Contain)
				})
			}
		} else if snap.ShotError != "" {
			ui.Text(ck, a.tr("pagediff.shotError")+"："+snap.ShotError).FontSize(10).TextColor(tk.Warning).Wrap()
		}
		ui.Text(ck, a.tr("pagediff.titleLabel")).FontSize(11).Bold().TextColor(tk.TextSecondary)
		titleColor := tk.Text
		if page.TitleDifferent {
			titleColor = tk.Warning
		}
		title := snap.Title
		if strings.TrimSpace(title) == "" {
			title = "—"
		}
		ui.Text(ck, title).FontSize(12).TextColor(titleColor).Wrap()
		if page.Missing > 0 {
			ui.Text(ck, a.tr("pagediff.missing", page.Missing)).FontSize(11).TextColor(tk.Warning).Wrap()
		}
		ui.Row(ck).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(ck, a.tr("pagediff.textLabel")).FontSize(11).Bold().TextColor(tk.TextSecondary)
			ui.Text(ck, fmt.Sprintf("%d", len(page.Lines))).FontSize(10).TextColor(tk.TextTertiary)
			if page.ChangedCount > 0 {
				ui.Text(ck, a.tr("pagediff.changedCount", page.ChangedCount)).FontSize(10).TextColor(tk.Warning)
			}
		})
		layout.ScrollArea(ck, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
			ui.Column(ck).Gap(2).AlignItems(ui.Stretch).Children(func() {
				if len(page.Lines) == 0 {
					ui.Text(ck, a.tr("pagediff.noText")).FontSize(11).TextColor(tk.TextTertiary)
				}
				for _, line := range page.Lines {
					text := line.Text
					color := tk.TextSecondary
					if line.Changed {
						text = "+ " + text
						color = tk.Warning
					}
					row := ui.Text(ck, text).FontSize(11).TextColor(color).Wrap()
					if line.Changed {
						row.Padding(3, 5).Radius(tk.BorderRadiusSM).Background(tk.WarningFillTertiary)
					}
				}
			})
		}).Grow(1)
	})
}
