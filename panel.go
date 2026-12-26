package main

import (
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/motion"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

const (
	panelWidth     = 400
	toolbarHeight  = 56
	stagePadding   = 12
	titleBarHeight = 48
	canvasMinWidth = 180
	canvasMaxWidth = 1920
	canvasStep     = 40
	canvasLabelH   = 28
	canvasGap      = 24
	mobileLabelH   = 24
	mobileSlotGap  = 4
)

var (
	// sidebarResize matches the cabinet easing Lobe's own side panels use, so
	// tucking the config panel away feels like part of the same system.
	sidebarResize = ui.Animation{Duration: 280 * time.Millisecond, Ease: ui.CubicBezier(0.22, 1, 0.36, 1)}
	noticeEnter   = ui.ElementTransition{
		Duration: 200 * time.Millisecond, Ease: motion.EaseOut,
		Enter: &ui.Motion{Y: 10, Opacity: 0},
		Exit:  &ui.Motion{Y: 10, Opacity: 0},
	}
)

// logoSrc decodes the embedded app icon once, for the panel header mark.
var logoSrc = sync.OnceValue(func() ui.ImageSource {
	s, err := ui.DecodeImage(iconSmallPNG)
	if err != nil {
		return nil
	}
	return s
})

// view is the whole window: a native Lobe UI panel beside the stage that shows
// the guest pages at their configured resolutions. It runs on the main thread
// whenever the window needs a frame.
func (a *app) view(c *ui.Context) {
	// Appearance choices preview live on the settings page; apply the draft
	// before the theme, zoom and tokens are resolved for this frame.
	a.previewSettingsAppearance()
	switch a.themeMode {
	case "light":
		c.SetTheme(theme.Default().Theme(false))
	case "dark":
		c.SetTheme(theme.Default().Theme(true))
	default:
		theme.Apply(c)
	}
	a.syncCaptionTheme()
	c.SetZoom(float32(a.uiZoom()))
	tk := theme.TokensOf(c)

	// Picking a view mode restores that mode's remembered resolution and seeds
	// it into every page; the user can still edit each page's resolution after.
	a.reseedViewMode()

	st := a.snapshot()
	// A recording summary was just written: reload an open recordings browser
	// so the session stops reading as live and picks up its final counts.
	a.mu.Lock()
	refreshRec := a.recRefreshPending
	a.recRefreshPending = false
	a.mu.Unlock()
	if refreshRec && a.recView.open {
		a.refreshRecList()
	}
	// A status change resets the setup form's scroll to the top so the user is
	// never left scrolled mid-form after idle→starting→running→idle.
	if st.Status != a.lastStatus {
		a.configScroll.X, a.configScroll.Y = 0, 0
		// A launch (panel or MCP) supersedes any pending form validation and any
		// open confirm, so none can scroll, save or stop mid-countdown — and a
		// confirm left open by an MCP stop must not pop up on the next run.
		a.fieldErr = nil
		a.scrollErrField = ""
		a.lastScrolledErr = ""
		a.revealedFieldErr = ""
		a.profileOverwriteOpen = false
		a.profileDeleteOpen = false
		a.confirmStop = false
		a.replayConfirmOpen = false
		a.replayPendingDir = ""
		a.replayEntryURL = ""
		a.syncUI = map[string]*bool{}
		a.urlDrafts = map[string]*urlDraft{}
		a.pageDetails = map[string]bool{}
		a.onTaskStatusChange(a.lastStatus, st.Status)
		if st.Status == "starting" {
			a.mu.Lock()
			a.canvasWidths = map[string]float64{}
			a.canvasPos = map[string][2]float64{}
			a.canvasStack = nil
			a.canvasScroll = ui.ScrollState{}
			a.flowSteps = nil
			a.flowSeq = 0
			a.mu.Unlock()
			a.flowView = flowTimelineView{}
		}
		switch st.Status {
		case "starting", "running":
			a.stageStopped = false
		case "stopping":
			// Only a run that actually had pages counts as stopped; cancelling
			// the countdown never created a session to clear.
			if a.lastStatus == "running" {
				a.stageStopped = true
			}
		}
		if st.Status == "idle" || st.Status == "cleanup-error" {
			a.flowView.open = false
			a.diffView.open = false
		}
		if st.Status == "idle" {
			a.applyPendingTaskDefaults()
		}
		a.lastStatus = st.Status
	}
	a.applySyncToggles()
	if st.Status == "running" {
		a.mu.Lock()
		pending := a.pendingRecent
		a.pendingRecent = nil
		a.mu.Unlock()
		if pending != nil {
			a.rememberRecentTask(*pending)
		}
	}

	// The root owns the sidebar width animation. panelW is the animated value:
	// every layer that sits beside the panel (stage, native WebViews, capture
	// anchors and stage overlays) reads it for this frame, so the stage opens up
	// smoothly as the panel slides away.
	root := ui.Column(c).Fill().Background(tk.BgLayout)
	panelTarget := float32(panelWidth)
	if a.sidebarCollapsed {
		panelTarget = 0
	}
	panelW := root.AnimateTo("sidebarWidth", panelTarget, sidebarResize)
	a.panelW = panelW

	root.Children(func() {
		bar := c.TitleBar()
		padL, padR := float32(8), bar.Right+8
		if bar.Left > 0 {
			padL = bar.Left + 8
		}
		if bar.Right <= 0 {
			padR = 12
		}
		ui.Row(c).Height(bar.Height).Padding(0, padR, 0, padL).Gap(4).AlignItems(ui.Center).
			Background(tk.BgContainer).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).DragWindow().Children(func() {
			if a.settingsOpen {
				a.titleBarSettings(c, tk)
			} else {
				a.titleBarWorkspace(c, tk)
			}
		})
		// Keep the settings page over the workspace while the workspace stays
		// built (so running pages and captures are undisturbed), but make the
		// covered workspace inert and hidden from assistive technology. Tab,
		// clicks and screen readers then reach only the title bar and Settings.
		ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).
			IgnoreInput(a.settingsOpen).AccessHidden(a.settingsOpen).Children(func() {
			// Native pages stay placed even while the panel is tucked away, so
			// batch captures and recording keep working in the collapsed layout.
			a.renderCaptureAnchors(c, st)
			if panelW > 0.5 {
				// The panel keeps its full 400 DIP layout and is clipped as the
				// outer row narrows, so labels never reflow mid-animation.
				ui.Row(c).Width(panelW).Shrink(0).AlignSelf(ui.Stretch).AlignItems(ui.Stretch).Clip().Children(func() {
					a.renderPanel(c, tk, st)
				})
			}
			a.renderStage(c, tk, st)
		})
	})

	// Settings is a first-class in-window page rather than a modal: it covers
	// the workspace below the shared title bar while the stage stays built
	// underneath, so a running task keeps its pages alive.
	a.renderSettings(c, tk)
	a.renderNoticeToast(c, tk, st)
	// Only offer the reveal handle once the panel has actually finished
	// sliding away; showing it at Left(0) mid-animation would paint it over the
	// closing panel itself. Stage overlays have their own layout flush to the
	// edge, so the handle steps aside there instead of covering their content.
	if a.sidebarCollapsed && !a.settingsOpen && !a.stageOverlayOpen() && a.panelW < 0.5 {
		a.renderSidebarReveal(c, tk)
	}

	a.renderStopConfirm(c, tk)
	a.renderReplayConfirm(c, tk)
	a.renderProfileOverwrite(c, tk)
	a.renderProfileDelete(c, tk)
	a.renderRecLightbox(c, tk)

	// The recordings overlay's Esc lives on its panel subtree; when focus sits
	// outside it (toolbar, or a guest page before the overlay grabbed focus)
	// this window-level fallback still closes it. Dialogs built with Modal()
	// suspend window shortcuts while they show, so an open confirm wins.
	c.OnWindowShortcut(0, ui.KeyEscape, func() {
		switch {
		case a.settingsOpen:
			a.cancelSettings()
			a.invalidate()
		case a.recView.open && a.recView.lightbox == nil:
			a.toggleRecordings()
		case a.verifyView.open:
			a.toggleVerification()
		case a.flowView.open:
			a.toggleFlowTimeline()
		case a.evidenceView.open:
			a.toggleEvidence()
		case a.diffView.open:
			a.togglePageDiff()
		case a.snapshot().Status == "starting":
			// Esc cancels the launch countdown, the same escape hatch the
			// footer's Cancel button offers.
			a.cancelStart()
		}
	})

	// Cmd/Ctrl+B tucks the config panel away and back, matching the toggle in
	// the title bar.
	c.OnWindowShortcut(ui.Cmd, ui.KeyB, func() {
		if !a.settingsOpen {
			a.toggleSidebar()
		}
	})

	// Cmd/Ctrl+S saves the open settings page when there is something to save.
	c.OnWindowShortcut(ui.Cmd, ui.KeyS, func() {
		if a.settingsOpen && a.settingsDirty() {
			a.saveSettings()
		}
	})

	// Cmd/Ctrl+Enter drives the footer's primary action, so a run can be
	// started and stopped without reaching for the mouse.
	c.OnWindowShortcut(ui.Cmd, ui.KeyEnter, func() {
		if a.settingsOpen {
			return
		}
		switch a.snapshot().Status {
		case "idle":
			a.startTask()
		case "running":
			a.confirmStop = true
			a.invalidate()
		case "starting":
			a.cancelStart()
		}
	})

	// Publish the language the settings page may have just changed so
	// off-thread readers (MCP, cleanup, screenshots) see it without racing
	// the binding. While settings is open its draft owns appearance, so the
	// workspace must not autosave the preview as if it were a titlebar change.
	a.langVal.Store(a.lang)
	if !a.settingsOpen {
		a.persistAppearanceChanges()
	}
}

// toggleSidebar collapses or expands the configuration panel. A manual toggle
// takes ownership of the state, so finishing a task no longer auto-expands it.
func (a *app) toggleSidebar() {
	a.sidebarCollapsed = !a.sidebarCollapsed
	a.sidebarAutoCollapsed = false
	a.persistSidebarState()
	a.invalidate()
}

// modalOpen reports whether a root confirmation dialog is covering the
// workspace. Floating notices and the collapsed-panel handle step aside so
// the confirmation owns the user's attention and the backdrop can dim cleanly.
func (a *app) modalOpen() bool {
	return a.confirmStop || a.replayConfirmOpen || a.profileOverwriteOpen || a.profileDeleteOpen || a.recView.deleteOpen
}

// stageOverlayOpen reports whether one of the stage's full-region views
// (recordings, verification, flow, evidence, page diff) is covering the stage.
func (a *app) stageOverlayOpen() bool {
	return a.recView.open || a.verifyView.open || a.flowView.open || a.evidenceView.open || a.diffView.open
}

// onTaskStatusChange tucks the configuration panel away when a task starts
// (unless the user turned that off) and brings it back when the task ends, but
// only if the collapse was automatic: a manual collapse is always respected.
func (a *app) onTaskStatusChange(prev, next string) {
	active := func(s string) bool { return s == "starting" || s == "running" || s == "stopping" }
	if !active(prev) && (next == "starting" || next == "running") {
		if a.defaults.AutoCollapseSidebar && !a.sidebarCollapsed {
			a.sidebarCollapsed = true
			a.sidebarAutoCollapsed = true
		}
	}
	if (next == "idle" || next == "cleanup-error") && a.sidebarAutoCollapsed {
		a.sidebarCollapsed = false
		a.sidebarAutoCollapsed = false
	}
}

// titleBarWorkspace builds the left side of the shared title bar on the
// workspace: the side-panel toggle followed by the app mark.
func (a *app) titleBarWorkspace(c *ui.Context, tk *theme.Tokens) {
	icon, label := lucide.PanelLeftClose(), a.tr("ui.sidebar.collapseHint", primaryModifier())
	if a.sidebarCollapsed {
		icon, label = lucide.PanelLeftOpen(), a.tr("ui.sidebar.expandHint", primaryModifier())
	}
	b := ui.ButtonBase(c).Label(label).Tooltip(label).Size(36, 36).Center().
		Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).TextColor(tk.TextSecondary)
	if a.sidebarCollapsed {
		b.Background(tk.PrimaryFillTertiary).TextColor(tk.Primary)
	} else if b.Hovered() {
		b.Background(tk.FillTertiary).TextColor(tk.Text)
	}
	b.Children(func() { ui.Icon(c, icon).FontSize(17) })
	if b.Clicked() {
		a.toggleSidebar()
	}
	a.brandMark(c, tk)
	ui.Row(c).Grow(1)
	a.mcpIndicator(c, tk)
	a.titleBarSettingsButton(c, tk)
}

// titleBarSettings builds the title bar while the settings page is open: a
// clear way back plus the same brand lockup, so settings reads as a view of
// the app rather than a separate dialog.
func (a *app) titleBarSettings(c *ui.Context, tk *theme.Tokens) {
	label := a.tr("ui.settings.back")
	b := ui.ButtonBase(c).Label(label).Tooltip(label).Height(34).PaddingX(8).Gap(6).Center().
		Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).TextColor(tk.TextSecondary)
	if b.Hovered() {
		b.Background(tk.FillTertiary).TextColor(tk.Text)
	}
	b.Children(func() {
		ui.Icon(c, lucide.ArrowLeft()).FontSize(16)
		ui.Text(c, label).FontSize(13).FontWeight(500)
	})
	if b.Clicked() {
		a.cancelSettings()
		a.invalidate()
	}
	a.brandMark(c, tk)
	ui.Box(c).Width(1).Height(18).Background(tk.BorderSecondary).Margin(6, 0, 0, 0)
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, lucide.Settings2()).FontSize(15).TextColor(tk.Primary)
		ui.Text(c, a.tr("ui.settings")).FontSize(13).FontWeight(600).TextColor(tk.TextHeading)
	})
	ui.Row(c).Grow(1)
}

// brandMark is the app icon and wordmark shared by both title-bar states.
func (a *app) brandMark(c *ui.Context, tk *theme.Tokens) {
	if src := logoSrc(); src != nil {
		ui.Image(c, src).Size(18, 18)
	} else {
		ui.Icon(c, lucide.Pyramid()).FontSize(16).TextColor(tk.Primary)
	}
	ui.Text(c, "Peapod").FontSize(13).Bold().TextColor(tk.TextHeading)
}

// titleBarSettingsButton is the calm, labelled entry to the settings page.
func (a *app) titleBarSettingsButton(c *ui.Context, tk *theme.Tokens) {
	label := a.tr("ui.settings")
	b := ui.ButtonBase(c).Label(label).Tooltip(label).Height(34).PaddingX(10).Gap(6).Center().
		Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).TextColor(tk.TextSecondary)
	if b.Hovered() {
		b.Background(tk.FillTertiary).TextColor(tk.Text)
	}
	b.Children(func() {
		ui.Icon(c, lucide.Settings2()).FontSize(15)
		ui.Text(c, label).FontSize(13).FontWeight(500)
	})
	if b.Clicked() {
		a.openSettings()
		a.invalidate()
	}
}

// syncCaptionTheme draws the native minimize, maximize and close buttons for
// the panel's theme. They follow the system appearance otherwise, which in a
// system-dark setup leaves light glyphs over a light title bar (and their
// hover backplates invisible) after switching the panel to light.
func (a *app) syncCaptionTheme() {
	want := mygo.ThemeSystem
	switch a.themeMode {
	case "light":
		want = mygo.ThemeLight
	case "dark":
		want = mygo.ThemeDark
	}
	if a.win == nil || a.captionTheme == string(want) {
		return
	}
	a.captionTheme = string(want)
	a.win.SetWindowButtonsTheme(want)
}

// uiZoom is the whole-interface scale chosen in the panel, 1 for 100%.
func (a *app) uiZoom() float64 {
	if v, err := strconv.ParseFloat(a.scalePct, 64); err == nil && v > 0 {
		return v / 100
	}
	return 1
}

// applySyncToggles copies the panel's Switch bindings into the guarded syncOn
// flag, redrawing only when something actually changed.
func (a *app) applySyncToggles() {
	a.mu.Lock()
	changed := false
	for id, v := range a.syncUI {
		if p := a.pages[id]; p != nil && !p.closed && p.syncOn != *v {
			p.syncOn = *v
			changed = true
		}
	}
	a.mu.Unlock()
	if changed {
		a.invalidate()
	}
}

func (a *app) syncUIFor(ps pageState) *bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if v, ok := a.syncUI[ps.ID]; ok {
		return v
	}
	v := ps.SyncOn
	a.syncUI[ps.ID] = &v
	return &v
}

func (a *app) renderPanel(c *ui.Context, tk *theme.Tokens, st appState) {
	// Seed free-canvas widths before the page cards read them, using the same
	// viewport the stage will render into.
	if st.Status == "running" && st.ViewMode == "free" {
		a.syncCanvasViewport(c)
		a.ensureCanvasLayout(a.liveCanvasPages())
	}
	ui.Column(c).Width(panelWidth).AlignSelf(ui.Stretch).Background(tk.BgContainer).
		BorderWidth(0, 1, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
		// Context header: names the panel and gives the collapse control a
		// second, local home beside the global title-bar toggle.
		ui.Row(c).Height(42).Padding(4, 12, 2, 18).Gap(8).AlignItems(ui.Center).Children(func() {
			icon, label := lucide.SlidersHorizontal(), a.tr("ui.panel.config")
			if st.Status == "running" || st.Status == "stopping" || st.Status == "starting" {
				icon, label = lucide.Gauge(), a.tr("ui.panel.runtime")
			}
			ui.Icon(c, icon).FontSize(14).TextColor(tk.TextTertiary).Shrink(0)
			ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(tk.TextSecondary).Grow(1).SingleLine()
			btn := ui.ButtonBase(c).Label(a.tr("ui.sidebar.collapseHint", primaryModifier())).
				Tooltip(a.tr("ui.sidebar.collapseHint", primaryModifier())).
				Size(28, 28).Center().Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).TextColor(tk.TextTertiary)
			if btn.Hovered() {
				btn.Background(tk.FillTertiary).TextColor(tk.Text)
			}
			btn.Children(func() { ui.Icon(c, lucide.PanelLeftClose()).FontSize(15) })
			if btn.Clicked() {
				a.toggleSidebar()
			}
		})
		// A sync failure stays pinned above the scrolling content: the recovery
		// actions must stay reachable no matter how far the page list is scrolled.
		if (st.Status == "running" || st.Status == "stopping") && len(st.Errors) > 0 {
			ui.Column(c).Padding(10, 20, 0, 20).Children(func() {
				a.renderSyncErrorBar(c, tk, st)
			})
		}
		// Divergence is pinned for the same reason: the page that fell off the
		// flow can be scrolled out of view, but the repair action must not be.
		// Only a running task can repair its pages; during stopping the pinned
		// warning would offer an action realignPage refuses anyway.
		if st.Status == "running" && divergedCount(st) > 0 {
			ui.Column(c).Padding(10, 20, 6, 20).Children(func() {
				a.renderConsistencyWarn(c, tk, st)
			})
		}
		layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true, State: &a.configScroll}, func() {
			ui.Column(c).Padding(10, 20, 20, 20).Gap(18).AlignItems(ui.Stretch).AlignSelf(ui.Stretch).Children(func() {
				if st.Status == "running" || st.Status == "stopping" {
					a.runtimeBody(c, tk, st)
					return
				}
				if st.Status == "starting" {
					a.startingBody(c, tk)
				}
				// While the countdown runs the whole form is disabled (and
				// dimmed) so edits cannot race the launch; the countdown above
				// and the footer's Cancel stay live.
				form := ui.Column(c).Gap(18).AlignItems(ui.Stretch).AlignSelf(ui.Stretch)
				if st.Status == "starting" {
					form.Disabled(true)
				}
				form.Children(func() {
					a.setupBody(c, tk, st)
				})
			})
		}).Grow(1)

		ui.Column(c).Padding(14, 20, 18, 20).Gap(10).AlignItems(ui.Stretch).Children(func() {
			if st.Message != "" {
				ui.Text(c, st.Message).FontSize(12).TextColor(tk.Error).Wrap()
			}
			a.panelAction(c, tk, st)
		})
	})
}

// renderSyncErrorBar is the single recovery surface for failed replays: one
// entry per page with the reason and the three recovery choices (reload, skip
// this step, back to the variant home), so the user does not have to hunt for
// scattered buttons on the card, the stage mask and the sidebar.
func (a *app) renderSyncErrorBar(c *ui.Context, tk *theme.Tokens, st appState) {
	names := map[string]string{}
	for _, ps := range st.Pages {
		names[ps.ID] = ps.Name
	}
	ui.Column(c).Gap(6).Padding(10, 12).Radius(tk.BorderRadiusLG).AlignItems(ui.Stretch).
		Background(tk.ErrorFillTertiary).Border(1, tk.Error).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.TriangleAlert()).FontSize(15).TextColor(tk.Error).Shrink(0)
			label := a.tr("ui.syncErrorsCount", len(st.Errors))
			if len(st.Errors) == 1 {
				label = a.tr("ui.syncErrorsCountOne")
			}
			ui.Text(c, label).FontSize(13).Bold().TextColor(tk.Error).Grow(1).MinWidth(0)
		})
		for _, e := range st.Errors {
			e := e
			name := names[e.TargetID]
			if name == "" {
				name = e.TargetID
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, name).FontSize(12).Bold().TextColor(tk.Text).SingleLine()
					ui.Text(c, syncErrorReason(e.Code, a.currentLang())).FontSize(12).TextColor(tk.TextSecondary).Wrap()
				})
				a.iconButton(c, tk, lucide.RefreshCw(), a.tr("ui.reload"), func() { a.reloadPage(e.TargetID) })
				a.iconButton(c, tk, lucide.Play(), a.tr("ui.skipStep"), func() { a.resumePage(e.TargetID) })
				a.iconButton(c, tk, lucide.House(), a.tr("ui.gotoHome"), func() { a.gotoPageHome(e.TargetID) })
			})
		}
	})
}

// renderNoticeToast floats transient results at the bottom-left of the stage,
// independent of the side panel, tiered by severity (error/warning/success/info)
// so a validation failure, a partial result and a success never share one gray
// line. Notices stay visible when the panel is tucked away, never push the
// primary action off-screen, and fade away when dismissed. Keyed notices are
// re-localized here, so switching language retranslates a notice that is still
// showing instead of leaving the old text frozen.
func (a *app) renderNoticeToast(c *ui.Context, tk *theme.Tokens, st appState) {
	if a.settingsOpen || a.modalOpen() {
		return
	}
	ui.Overlay(c, func() {
		frame := ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).PassThrough().
			Justify(ui.End).AlignItems(ui.Start).Padding(0, 16, 16, a.panelW+16)
		frame.Children(func() {
			text := st.Notice
			if st.NoticeKey != "" {
				text = a.tr(st.NoticeKey, st.NoticeArgs...)
			}
			if text == "" {
				return
			}
			accent, icon, role := tk.Info, lucide.Info(), ui.RoleStatus
			switch st.NoticeKind {
			case "error":
				accent, icon, role = tk.Error, lucide.CircleX(), ui.RoleAlert
			case "warning":
				accent, icon, role = tk.Warning, lucide.TriangleAlert(), ui.RoleAlert
			case "success":
				accent, icon = tk.Success, lucide.CircleCheck()
			}
			// Keep long artifact paths in the tooltip and the toast compact: the
			// Open button already carries the full path.
			shown := text
			if st.NoticePath != "" {
				if base := filepath.Base(st.NoticePath); base != "" && base != "." && base != string(filepath.Separator) {
					if shortened := strings.ReplaceAll(text, st.NoticePath, base); shortened != text {
						shown = shortened
					}
				}
			}
			winW, _ := c.Size()
			// Clamp to the actual room beside the panel so the card can never
			// poke past the window edge at high UI zoom and the minimum size.
			maxW := min(float32(560), max(float32(0), winW-a.panelW-32))
			card := ui.Row(c).Key("notice-toast").Transition(noticeEnter).Role(role).Gap(10).AlignItems(ui.Center).
				Padding(10, 12).Radius(tk.BorderRadiusLG).MaxWidth(maxW).
				Background(tk.BgElevated).Border(1, tk.BorderSecondary)
			tk.Elevate(card, theme.BoxShadowSecondary)
			card.Children(func() {
				ui.Box(c).Size(28, 28).Shrink(0).Center().Radius(14).
					Background(theme.Mix(tk.BgContainer, accent, 0.14)).Children(func() {
					ui.Icon(c, icon).FontSize(15).TextColor(accent)
				})
				body := ui.Text(c, shown).FontSize(13).TextColor(tk.Text).Wrap().Grow(1).MinWidth(0)
				if shown != text {
					body.Tooltip(text)
				}
				if st.NoticePath != "" {
					label := a.tr("ui.openReport")
					if st.NoticePathIsDir {
						label = a.tr("ui.openFolder")
					}
					if action.Button(c, label, action.ButtonProps{Variant: action.Default, Size: theme.Small}).Clicked() {
						c.OpenURL(fileURL(st.NoticePath))
					}
				}
				close := ui.ButtonBase(c).Label(a.tr("ui.dismiss")).Tooltip(a.tr("ui.dismiss")).Size(24, 24).Center().
					Shrink(0).Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).TextColor(tk.TextTertiary)
				if close.Hovered() {
					close.TextColor(tk.Text).Background(tk.FillTertiary)
				}
				close.Children(func() { ui.Icon(c, lucide.X()).FontSize(13) })
				if close.Clicked() {
					a.dismissNotice()
				}
			})
		})
	})
}

// renderSidebarReveal hangs a slim handle on the left edge of the stage while
// the side panel is collapsed, so the hidden panel is always one obvious click
// away even when the pointer never travels up to the title bar.
func (a *app) renderSidebarReveal(c *ui.Context, tk *theme.Tokens) {
	if a.modalOpen() {
		return
	}
	ui.Overlay(c, func() {
		label := a.tr("ui.sidebar.expandHint", primaryModifier())
		// A wider, elevated tab with a 16 DIP glyph reads as an intentional
		// handle on the black stage instead of a stray edge fragment.
		b := ui.ButtonBase(c).Label(label).Tooltip(label).Absolute().Left(0).TopPercent(50).
			TranslatePercent(0, -50).Width(24).Height(72).ZIndex(40).Center().
			Radius(0, tk.BorderRadiusLG, tk.BorderRadiusLG, 0).Background(tk.BgElevated).
			BorderWidth(1, 1, 1, 0).BorderColor(tk.Border).Cursor(ui.CursorPointer).TextColor(tk.TextSecondary)
		tk.Elevate(b, theme.BoxShadowSecondary)
		if b.Hovered() {
			b.Background(tk.BgElevated).TextColor(tk.Primary).BorderColor(tk.Primary)
		}
		b.Children(func() { ui.Icon(c, lucide.PanelLeftOpen()).FontSize(16) })
		if b.Clicked() {
			a.toggleSidebar()
		}
	})
}

// consistencyCounts returns how many synced followers sit on the page the
// primary's flow maps onto them, out of all synced followers.
func consistencyCounts(st appState) (ok, total int) {
	for _, ps := range st.Pages {
		if ps.IsPrimary {
			// The primary is the flow's anchor: it counts in the total so a
			// two-page task reads "2/2" rather than "1/1", and it is ok once its
			// own page is ready.
			total++
			if ps.Status == "ready" {
				ok++
			}
			continue
		}
		if !ps.SyncOn {
			continue
		}
		// A follower mid-replay is not settled yet; leaving it out of both
		// numbers avoids a green count flickering while it catches up.
		if ps.Syncing || ps.Pending > 0 {
			continue
		}
		total++
		// A paused or failed follower is not "in sync" in any sense the user
		// cares about; counting it as ok made the panel show "1/1 一致" next to
		// a red sync-failure bar.
		if !ps.Diverged && ps.Status == "ready" {
			ok++
		}
	}
	return ok, total
}

// divergedCount is how many pages are currently off the primary's flow.
func divergedCount(st appState) int {
	n := 0
	for _, ps := range st.Pages {
		if ps.Diverged {
			n++
		}
	}
	return n
}

// renderConsistency is the calm, in-flow half of the signal: when every page is
// on the same step it states the count once, in the scrolling content. The
// alarmed half lives pinned above the list (renderConsistencyWarn).
func (a *app) renderConsistency(c *ui.Context, tk *theme.Tokens, st appState) {
	ok, total := consistencyCounts(st)
	if total == 0 || ok < total {
		return
	}
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, lucide.CircleCheck()).FontSize(13).TextColor(tk.Success).Shrink(0)
		ui.Text(c, a.tr("ui.consistency.ok", ok, total)).FontSize(12).TextColor(tk.TextTertiary).Grow(1).SingleLine()
	})
}

// renderConsistencyWarn pins the split-flow warning and its one-click repair
// above the page list, so it cannot scroll out of view.
func (a *app) renderConsistencyWarn(c *ui.Context, tk *theme.Tokens, st appState) {
	// Count diverged followers and total followers separately: paused or failed
	// pages are not "diverged" and "全部回到对应页" cannot repair them, so the
	// warning must not inflate its number with them.
	diverged := divergedCount(st)
	total := 0
	for _, ps := range st.Pages {
		if !ps.IsPrimary && ps.SyncOn {
			total++
		}
	}
	if diverged <= 0 {
		return
	}
	ui.Column(c).Gap(8).Padding(10, 12).Radius(tk.BorderRadiusLG).AlignItems(ui.Stretch).
		Background(tk.WarningFillTertiary).Border(1, tk.Warning).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.TriangleAlert()).FontSize(15).TextColor(tk.Warning).Shrink(0)
			ui.Text(c, a.tr("ui.consistency.diverged", diverged, total)).FontSize(13).Bold().
				TextColor(tk.Text).Grow(1).MinWidth(0).Wrap()
		})
		if action.Button(c, a.tr("ui.consistency.realignAll"), action.ButtonProps{Variant: action.Default, Size: theme.Small}).
			AlignSelf(ui.Stretch).Clicked() {
			a.realignAllDiverged()
		}
	})
}

// realignAllDiverged reloads every diverged follower onto the primary's mapped page.
func (a *app) realignAllDiverged() {
	for _, ps := range a.snapshot().Pages {
		if ps.Diverged {
			a.realignPage(ps.ID)
		}
	}
}

// renderReplay shows an in-flight replay's progress with a Cancel button, and
// keeps the final result (completed / cancelled / failed) visible afterwards so
// the user can see how far it got and why it ended.
func (a *app) renderReplay(c *ui.Context, tk *theme.Tokens, rp *replayState) {
	pct := float32(0)
	if rp.Total > 0 {
		pct = float32(rp.Done) / float32(rp.Total) * 100
	}
	ui.Column(c).Gap(8).Padding(12).Radius(tk.BorderRadiusLG).AlignItems(ui.Stretch).
		Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Children(func() {
		if rp.Active {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.History()).FontSize(15).TextColor(tk.Primary).Shrink(0)
				ui.Text(c, a.tr("ui.replay.running", rp.Done, rp.Total)).FontSize(13).Bold().
					TextColor(tk.TextHeading).Grow(1).MinWidth(0).SingleLine()
				if action.Button(c, a.tr("ui.replay.cancel"), action.ButtonProps{Variant: action.Default, Size: theme.Small}).Clicked() {
					a.cancelReplay()
				}
			})
			feedback.Progress(c, pct, feedback.ProgressProps{Status: feedback.ProgressActive, Size: theme.Small, ShowInfo: true})
		} else {
			status, color := feedback.ProgressSuccess, tk.Success
			msg := a.tr("ui.replay.done", rp.Done, rp.Total)
			if rp.Error != "" {
				status, color = feedback.ProgressException, tk.Error
				reason := rp.Error
				switch rp.Error {
				case "cancelled":
					reason = a.tr("ui.replay.cancelled")
				case "task stopped":
					reason = a.tr("ui.replay.taskStopped")
				}
				msg = a.tr("ui.replay.stopped", rp.Done, rp.Total, reason)
			} else if rp.Failed > 0 {
				status, color = feedback.ProgressException, tk.Warning
			}
			ui.Text(c, msg).FontSize(13).Bold().TextColor(color).Wrap()
			if rp.Failed > 0 {
				failMsg := a.tr("ui.replay.failedMany", rp.Failed)
				if rp.Failed == 1 {
					failMsg = a.tr("ui.replay.failedOne")
				}
				ui.Text(c, failMsg).FontSize(12).TextColor(tk.Warning).Wrap()
			}
			feedback.Progress(c, pct, feedback.ProgressProps{Status: status, Size: theme.Small, ShowInfo: true})
		}
		if rp.Skipped > 0 {
			ui.Text(c, a.tr("ui.replay.skipped", rp.Skipped)).FontSize(12).TextColor(tk.Warning).Wrap()
		}
	})
}

// renderStopConfirm is the stop confirmation modal. It is painted at the root
// layer after the panel and stage: a Modal rendered inside the panel is
// committed before a stage overlay (recordings, verify, flow, evidence, diff),
// which then wins hit-testing and swallows clicks on the confirm buttons.
func (a *app) renderStopConfirm(c *ui.Context, tk *theme.Tokens) {
	if !a.confirmStop {
		return
	}
	if feedback.Modal(c, &a.confirmStop, feedback.ModalProps{
		Title:      a.tr("ui.stop.confirm.title"),
		OkText:     a.tr("ui.stop.confirm.ok"),
		CancelText: a.tr("ui.cancel"),
		Width:      420,
	}, func() {
		ui.Text(c, a.tr("ui.stop.confirm.body")).FontSize(13).TextColor(tk.TextSecondary).Wrap()
	}) {
		a.confirmStop = false
		if err := a.stopTask(); err != nil {
			a.setNoticeErr(err.Error())
		}
	}
}

// renderReplayConfirm gates a replay whose primary has drifted from the recorded
// entry URL: return to the entry (then replay once loaded), replay anyway, or
// cancel. Esc, the backdrop and the close button dismiss it via feedback.Modal.
func (a *app) renderReplayConfirm(c *ui.Context, tk *theme.Tokens) {
	if !a.replayConfirmOpen {
		return
	}
	feedback.Modal(c, &a.replayConfirmOpen, feedback.ModalProps{
		Title:    a.tr("ui.replay.entry.title"),
		Width:    460,
		NoFooter: true,
	}, func() {
		ui.Column(c).Gap(12).Children(func() {
			ui.Text(c, a.tr("ui.replay.entry.body")).FontSize(13).TextColor(tk.TextSecondary).Wrap()
			ui.Column(c).Gap(4).Padding(10, 12).Radius(tk.BorderRadius).Background(tk.FillTertiary).Children(func() {
				ui.Text(c, a.tr("ui.replay.entry.recorded", a.replayEntryURL)).FontSize(12).TextColor(tk.Text).Wrap()
				ui.Text(c, a.tr("ui.replay.entry.current", a.primaryURL())).FontSize(12).TextColor(tk.Text).Wrap()
			})
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if action.Button(c, a.tr("ui.cancel"), action.ButtonProps{}).Clicked() {
					a.replayConfirmOpen = false
				}
				if action.Button(c, a.tr("ui.replay.entry.anyway"), action.ButtonProps{}).Clicked() {
					dir := a.replayPendingDir
					a.replayConfirmOpen = false
					a.beginReplay(dir)
				}
				if action.Button(c, a.tr("ui.replay.entry.return"), action.ButtonProps{Variant: action.Primary}).Clicked() {
					entry := a.replayEntryURL
					a.replayConfirmOpen = false
					if err := a.navigatePage("", entry); err != nil {
						a.setNoticeErr(err.Error())
					} else {
						a.setNoticeKey("info", "notice.replayReturned")
					}
				}
			})
		})
	})
}

// renderProfileOverwrite confirms before a save replaces an existing profile
// of the same name; a brand-new name never opens it (profiles.go).
func (a *app) renderProfileOverwrite(c *ui.Context, tk *theme.Tokens) {
	if !a.profileOverwriteOpen {
		return
	}
	if feedback.Modal(c, &a.profileOverwriteOpen, feedback.ModalProps{
		Title:      a.tr("ui.profiles.overwrite.title"),
		OkText:     a.tr("ui.profiles.overwrite.ok"),
		CancelText: a.tr("ui.cancel"),
		Width:      420,
	}, func() {
		ui.Text(c, a.tr("ui.profiles.overwrite.body", a.profileOverwriteName)).FontSize(13).TextColor(tk.TextSecondary).Wrap()
	}) {
		a.profileOverwriteOpen = false
		a.saveProfile(a.profileOverwriteName)
	}
}

// renderProfileDelete confirms before removing a saved profile; the JSON file
// cannot be recovered once deleted.
func (a *app) renderProfileDelete(c *ui.Context, tk *theme.Tokens) {
	if !a.profileDeleteOpen {
		return
	}
	if feedback.Modal(c, &a.profileDeleteOpen, feedback.ModalProps{
		Title:      a.tr("ui.profiles.delete.title"),
		OkText:     a.tr("ui.profiles.delete.ok"),
		CancelText: a.tr("ui.cancel"),
		Width:      420,
	}, func() {
		ui.Text(c, a.tr("ui.profiles.delete.body", a.profileDeleteName)).FontSize(13).TextColor(tk.TextSecondary).Wrap()
	}) {
		a.profileDeleteOpen = false
		a.profileSel = a.profileDeleteName
		a.deleteProfile()
	}
}

func (a *app) panelAction(c *ui.Context, tk *theme.Tokens, st appState) {
	switch st.Status {
	case "running":
		// Stop sits where Start was, so it must not look like Start: an outlined
		// danger button reads as the destructive action even before the confirm.
		// The confirm modal itself is rendered at the root in view() after the
		// stage, so an open stage overlay cannot sit on top of its buttons.
		a.dangerButton(c, tk, a.tr("ui.stop"), func() { a.confirmStop = true })
	case "stopping":
		action.Button(c, a.tr("ui.stopping"), action.ButtonProps{Variant: action.Primary, Size: theme.Large}).
			AlignSelf(ui.Stretch).Disabled(true)
	case "starting":
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.LoaderCircle()).FontSize(16).TextColor(tk.Primary)
			ui.Text(c, a.tr("ui.starting")).FontSize(14).TextColor(tk.TextSecondary).Grow(1)
			if action.Button(c, a.tr("ui.cancel"), action.ButtonProps{Variant: action.Default, Size: theme.Small}).Clicked() {
				a.cancelStart()
			}
		})
	default:
		if action.Button(c, a.tr("ui.start"), action.ButtonProps{Variant: action.Primary, Size: theme.Large}).
			AlignSelf(ui.Stretch).Clicked() {
			a.startTask()
		}
	}
}

func (a *app) setupBody(c *ui.Context, tk *theme.Tokens, st appState) {
	a.renderRecentTasks(c, tk)
	profilesHelp := false
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		a.fieldLabel(c, tk, a.tr("ui.profiles"))
		profilesHelp = a.helpButton(c, tk, "profiles", "ui.profiles.help")
	})
	if profilesHelp {
		a.helpText(c, tk, "profiles", "ui.profiles.help")
	}
	ui.Column(c).Gap(6).AlignItems(ui.Stretch).Children(func() {
		// Profile picking/loading only appears once something is saved. With no
		// profiles yet, the block stays one compact “name it and save” row so
		// the page URL fields stay in view above the fold.
		if len(a.profiles) > 0 {
			a.profileSelect(c, tk)
			if a.profileSel != a.profileShownSel {
				a.profileShownSel = a.profileSel
				if !a.profileNameDirty {
					a.profileName = a.profileSel
					a.profileNameAuto = a.profileSel
				}
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				load := action.Button(c, a.tr("ui.profiles.load"), action.ButtonProps{Variant: action.Default, Size: theme.Small}).
					Grow(1).Disabled(a.profileSel == "")
				if load.Clicked() {
					a.loadProfileIntoForm()
				}
				a.iconButton(c, tk, lucide.Trash2(), a.tr("ui.profiles.remove"), func() {
					if a.profileSel == "" {
						return
					}
					a.profileDeleteName = a.profileSel
					a.profileDeleteOpen = true
				}, a.profileSel == "")
			})
		} else if a.profileSel != "" {
			a.profileSel, a.profileShownSel = "", ""
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
				field.Input(c, &a.profileName, field.InputProps{Placeholder: a.tr("ui.profiles.placeholder"), Variant: field.InputFilled}).Label(a.tr("ui.profiles"))
			})
			if action.Button(c, a.tr("ui.profiles.save"), action.ButtonProps{Variant: action.Default, Size: theme.Small}).Clicked() {
				a.requestSaveProfile(a.profileName)
			}
		})
		if !a.profileNameDirty && a.profileName != a.profileNameAuto {
			a.profileNameDirty = true
		}
	})

	modeHelp := false
	if a.professionalMode {
		a.setupModeSeg = 1
	} else {
		a.setupModeSeg = 0
	}
	ui.Column(c).Gap(6).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			a.fieldLabel(c, tk, a.tr("ui.mode"))
			modeHelp = a.helpButton(c, tk, "setup.mode", "ui.mode.help")
			ui.Row(c).Grow(1)
			action.Segmented(c, &a.setupModeSeg, []string{a.tr("ui.mode.simple"), a.tr("ui.mode.professional")},
				action.SegmentedProps{Variant: action.SegmentedFilled, Size: theme.Small}).Label(a.tr("ui.mode"))
		})
		if modeHelp {
			a.helpText(c, tk, "setup.mode", "ui.mode.help")
		}
	})
	a.professionalMode = a.setupModeSeg == 1

	viewHelp := false
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		a.fieldLabel(c, tk, a.tr("ui.viewMode"))
		viewHelp = a.helpButton(c, tk, "view.mode", "ui.viewMode.hint")
	})
	field.Select(c, &a.viewMode, field.SelectProps{
		Options: []field.SelectOption{
			{Value: "desktop", Label: a.tr("ui.viewMode.desktop"), Icon: lucide.Monitor()},
			{Value: "mobile", Label: a.tr("ui.viewMode.mobile"), Icon: lucide.Smartphone()},
			{Value: "free", Label: a.tr("ui.viewMode.free"), Icon: lucide.LayoutGrid()},
		},
		Variant: field.InputOutlined,
	}).AlignSelf(ui.Stretch)
	if viewHelp {
		a.helpText(c, tk, "view.mode", "ui.viewMode.hint")
	}

	// Add/bulk sit on the section header so they stay visible no matter how far
	// the row list grows.
	pagesHelp := false
	ui.Column(c).Gap(2).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			a.fieldLabel(c, tk, a.tr("ui.pages", len(a.configs)))
			pagesHelp = a.helpButton(c, tk, "pages", "ui.pages.help")
			ui.Row(c).Grow(1)
			if a.professionalMode && len(a.configs) > 1 {
				anyExpanded := a.anySetupExpanded()
				label := a.tr("ui.page.collapseAll")
				if !anyExpanded {
					label = a.tr("ui.page.expandAll")
				}
				if action.Button(c, label, action.ButtonProps{Variant: action.Default, Size: theme.Small}).Clicked() {
					a.setAllSetupCollapsed(anyExpanded)
				}
			}
			if len(a.configs) < 10 {
				a.iconButton(c, tk, lucide.Plus(), a.tr("ui.addPage"), func() { a.pendingAdd = true })
			}
			if !a.templateMode() && len(a.configs) < 10 {
				// A labelled Bulk add button matches the onboarding copy that
				// tells people to click 「批量添加」; the plain plus stays compact
				// for adding a single extra page.
				bulkLabel := a.tr("ui.bulk")
				bulkBg := ui.Transparent
				if a.bulkOpen {
					bulkBg = tk.PrimaryFillTertiary
				}
				bulk := ui.ButtonBase(c).Label(bulkLabel).Tooltip(bulkLabel).Height(28).PaddingX(8).Gap(5).
					Center().Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).TextColor(tk.TextSecondary).
					Background(bulkBg)
				if a.bulkOpen {
					bulk.TextColor(tk.Primary)
				} else if bulk.Hovered() {
					bulk.Background(tk.FillTertiary).TextColor(tk.Text)
				}
				bulk.Children(func() {
					ui.Icon(c, lucide.ListPlus()).FontSize(14)
					ui.Text(c, bulkLabel).FontSize(12).FontWeight(500).SingleLine()
				})
				if bulk.Clicked() {
					a.bulkOpen = !a.bulkOpen
				}
			}
		})
		if pagesHelp {
			a.helpText(c, tk, "pages", "ui.pages.help")
		}
		if !a.templateMode() && !a.bulkOpen && a.configsAreBlankDefaults() {
			ui.Text(c, a.tr("ui.pages.bulkHint")).FontSize(11).TextColor(tk.TextTertiary).Wrap()
		}
	})

	// The bulk editor opens right under the header that toggled it; rendering it
	// after the rows would put the result of the click off-screen.
	if a.bulkOpen && len(a.configs) < 10 && !a.templateMode() {
		a.bulkBody(c, tk)
	}

	if a.professionalMode || a.templateMode() {
		templateHelp := false
		ui.Column(c).Gap(6).AlignItems(ui.Stretch).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				a.fieldLabel(c, tk, a.tr("ui.template"))
				templateHelp = a.helpButton(c, tk, "url.template", "ui.template.hint")
			})
			field.Input(c, &a.template, field.InputProps{Placeholder: a.tr("ui.template.placeholder"), Variant: field.InputFilled}).Label(a.tr("ui.template"))
		})
		if templateHelp {
			a.helpText(c, tk, "url.template", "ui.template.hint")
		}
	}
	if a.templateMode() && a.migrateConfigsIntoTemplate() {
		a.setNoticeOKKey("notice.templateMigrated")
	}
	// Re-validate while any field is flagged so a corrected value clears its own
	// outline and the scroll target advances to the next failing field. If the
	// next failure sits in a collapsed row, open it (and refresh the notice)
	// just as Start would; the once-per-field guard leaves a manual collapse
	// alone while the same error remains.
	if len(a.fieldErr) > 0 {
		_, revalErr := a.buildRequest()
		if len(a.fieldErr) > 0 && a.scrollErrField != a.revealedFieldErr {
			a.revealSetupErrorFields()
			if revalErr != nil {
				a.setNoticeErrTag("form", revalErr.Error())
			}
		}
		if len(a.fieldErr) == 0 {
			a.lastScrolledErr = ""
		}
	}
	if len(a.fieldErr) == 0 {
		a.revealedFieldErr = ""
		// The submit-time validation notice goes stale once every field is
		// corrected; waiting for the next submit would keep the red banner up.
		a.clearNoticeTag("form")
	}
	for i, cfg := range a.configs {
		a.setupRow(c, tk, cfg, i)
	}
	// Apply row mutations clicked during the loop only now: mutating configs
	// mid-iteration shifts the backing array the range loop still reads.
	if a.pendingAdd {
		a.pendingAdd = false
		a.addPage()
	}
	if a.pendingRemove != "" {
		a.removePage(a.pendingRemove)
		a.pendingRemove = ""
	}
	if a.pendingDup != "" {
		a.duplicatePage(a.pendingDup)
		a.pendingDup = ""
	}

	if a.professionalMode {
		a.advancedBody(c, tk)
	}
}

// profileSelect keeps long profile lists usable; field.Select only clips its popup.
func (a *app) profileSelect(c *ui.Context, tk *theme.Tokens) {
	opts := []field.SelectOption{{Value: "", Label: a.tr("ui.profiles.none")}}
	for _, n := range a.profiles {
		opts = append(opts, field.SelectOption{Value: n, Label: n, Icon: lucide.Bookmark()})
	}
	sel := ui.SelectBase(c, &a.profileSel)
	trigger := sel.Trigger.MinHeight(36).Padding(6, 11).Gap(8).Radius(tk.BorderRadius).
		AlignItems(ui.Center).TextColor(tk.Text).Cursor(ui.CursorPointer).Unselectable().
		Background(tk.BgContainer).Border(1, tk.BorderSecondary)
	if trigger.Hovered() {
		trigger.Border(1, tk.Primary)
	}
	label := a.tr("ui.profiles.none")
	for _, o := range opts {
		if o.Value == a.profileSel {
			label = o.Label
			break
		}
	}
	trigger.Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.Bookmark()).FontSize(15).TextColor(tk.TextSecondary)
			ui.Text(c, label).Grow(1).MinWidth(0).SingleLine()
		})
		ui.Icon(c, lucide.ChevronDown()).FontSize(16).TextColor(tk.TextSecondary).Shrink(0)
	})
	width := trigger.Bounds().W
	height := min(float32(len(opts))*36+8, 280)
	sel.Popup(func(panel ui.Element) {
		panel.Margin(4, 0, 0, 0).Padding(4).Width(width).Height(height).Radius(tk.BorderRadius).
			Background(tk.BgElevated)
		tk.Elevate(panel, theme.BoxShadowSecondary)
		layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
			ui.Column(c).Gap(2).AlignItems(ui.Stretch).Children(func() {
				for _, o := range opts {
					chosen := o.Value == a.profileSel
					item := sel.Item(o.Value).Padding(7, 10).MinHeight(34).Gap(8).AlignItems(ui.Center).
						Radius(tk.BorderRadiusSM).AlignSelf(ui.Stretch).TextColor(tk.Text).Cursor(ui.CursorPointer)
					if chosen {
						item.Background(tk.PrimaryFillTertiary)
					} else if item.Highlighted() {
						item.Background(tk.FillTertiary)
					}
					item.Children(func() {
						if o.Icon != nil {
							ui.Icon(c, o.Icon).FontSize(14).TextColor(tk.TextSecondary)
						}
						ui.Text(c, o.Label).Grow(1).MinWidth(0).SingleLine()
						if chosen {
							ui.Icon(c, lucide.Check()).FontSize(14).TextColor(tk.Primary)
						}
					})
				}
			})
		}).Fill()
	})
}

func (a *app) renderNetworkTune(c *ui.Context, tk *theme.Tokens, cfg *pageConfig) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, a.tr("ui.network.offline")).FontSize(13).TextColor(tk.TextSecondary)
		choice.Switch(c, &cfg.networkOffline, choice.SwitchProps{Size: theme.Small})
		ui.Row(c).Grow(1)
	})
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
			field.InputNumber(c, &cfg.networkLatencyMs, field.InputNumberProps{Min: 0, Max: maxNetworkLatencyMs, Step: 100, Variant: field.InputFilled}).Label(a.tr("ui.network.latency"))
		})
		ui.Column(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
			field.InputNumber(c, &cfg.networkDownloadKbps, field.InputNumberProps{Min: 0, Max: maxNetworkKbps, Step: 100, Variant: field.InputFilled}).Label(a.tr("ui.network.download"))
		})
		ui.Column(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
			field.InputNumber(c, &cfg.networkUploadKbps, field.InputNumberProps{Min: 0, Max: maxNetworkKbps, Step: 100, Variant: field.InputFilled}).Label(a.tr("ui.network.upload"))
		})
	})
}

// advancedBody groups the secondary knobs — User-Agent, sync pace, shared
// storage and operation recording — behind a chevron header, collapsed by
// default so the primary pages+start workflow stays above the fold.
func (a *app) advancedBody(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Gap(10).AlignItems(ui.Stretch).Children(func() {
		chev := lucide.ChevronRight()
		if a.advancedOpen {
			chev = lucide.ChevronDown()
		}
		hdr := ui.ButtonBase(c).Label(a.tr("ui.advanced")).Tooltip(a.tr("ui.advanced")).
			AlignSelf(ui.Stretch).Height(32).PaddingX(8).Gap(6).AlignItems(ui.Center).
			Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).TextColor(tk.TextSecondary)
		if hdr.Hovered() {
			hdr.TextColor(tk.Primary).Background(tk.FillTertiary)
		}
		hdr.Children(func() {
			ui.Icon(c, chev).FontSize(15)
			ui.Text(c, a.tr("ui.advanced")).FontSize(13).FontWeight(500)
		})
		if hdr.Clicked() {
			a.advancedOpen = !a.advancedOpen
		}
		if !a.advancedOpen {
			return
		}
		ui.Column(c).Gap(14).Padding(12).Radius(tk.BorderRadiusLG).AlignItems(ui.Stretch).
			Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Children(func() {
			ui.Column(c).Gap(6).AlignItems(ui.Stretch).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					a.fieldLabel(c, tk, a.tr("ui.ua"))
					a.helpButton(c, tk, "ua", "ui.ua.hint")
				})
				opts := make([]field.SelectOption, 0, len(uaPresets))
				for _, p := range uaPresets {
					opts = append(opts, field.SelectOption{Value: p.key, Label: a.tr("ui.ua." + p.key), Icon: uaIcon(p.key)})
				}
				field.Select(c, &a.uaPreset, field.SelectProps{
					Options: opts,
					Variant: field.InputOutlined,
				}).AlignSelf(ui.Stretch)
				if a.uaPreset == uaCustom {
					field.Input(c, &a.uaCustom, field.InputProps{Placeholder: a.tr("ui.ua.custom.placeholder"), Variant: field.InputFilled})
				}
				a.helpText(c, tk, "ua", "ui.ua.hint")
			})

			ui.Column(c).Gap(6).AlignItems(ui.Stretch).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					a.fieldLabel(c, tk, a.tr("ui.syncDelay"))
					a.helpButton(c, tk, "sync.delay", "ui.syncDelay.hint")
				})
				opts := make([]field.SelectOption, 0, len(syncDelayOptions))
				for _, v := range syncDelayOptions {
					opts = append(opts, field.SelectOption{Value: v, Label: a.tr("ui.syncDelay." + v)})
				}
				field.Select(c, &a.syncDelay, field.SelectProps{
					Options: opts,
					Variant: field.InputOutlined,
				}).AlignSelf(ui.Stretch)
				a.helpText(c, tk, "sync.delay", "ui.syncDelay.hint")
			})

			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, a.tr("ui.shareStorage")).FontSize(14).TextColor(tk.Text)
						a.helpButton(c, tk, "share.storage", "ui.shareStorage.hint")
					})
					a.helpText(c, tk, "share.storage", "ui.shareStorage.hint")
				})
				choice.Switch(c, &a.shareStorage, choice.SwitchProps{})
			})

			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, a.tr("ui.primaryOnly")).FontSize(14).TextColor(tk.Text)
						a.helpButton(c, tk, "primary.only", "ui.primaryOnly.hint")
					})
					a.helpText(c, tk, "primary.only", "ui.primaryOnly.hint")
				})
				choice.Switch(c, &a.primaryOnly, choice.SwitchProps{})
			})

			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, a.tr("ui.record")).FontSize(14).TextColor(tk.Text)
						a.helpButton(c, tk, "record", "ui.record.hint")
					})
					a.helpText(c, tk, "record", "ui.record.hint")
				})
				choice.Switch(c, &a.record, choice.SwitchProps{})
			})

			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, a.tr("ui.diagnostics")).FontSize(14).TextColor(tk.Text)
						a.helpButton(c, tk, "diagnostics", "ui.diagnostics.hint")
					})
					a.helpText(c, tk, "diagnostics", "ui.diagnostics.hint")
				})
				choice.Switch(c, &a.diagnostics, choice.SwitchProps{})
			})
		})
	})
}

// startingBody shows the launch countdown while status is "starting": a big
// remaining-seconds digit inside a progress ring fed by the grace period, so
// the wait reads as deliberate feedback instead of a frozen form.
func (a *app) startingBody(c *ui.Context, tk *theme.Tokens) {
	sec, pct := a.countdownProgress()
	ui.Row(c).Gap(12).AlignItems(ui.Center).Padding(12).Radius(tk.BorderRadiusLG).
		Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Children(func() {
		ui.Box(c).Size(56, 56).Shrink(0).Children(func() {
			feedback.Spin(c, feedback.SpinProps{Percent: &pct, CustomSize: 56}, nil)
			ui.Column(c).Absolute().Fill().Center().Children(func() {
				ui.Text(c, strconv.Itoa(sec)).FontSize(22).Bold().TextColor(tk.Primary)
			})
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, a.tr("ui.starting")).FontSize(14).Bold().TextColor(tk.TextHeading)
			ui.Text(c, a.tr("ui.starting.hint")).FontSize(12).TextColor(tk.TextTertiary).Wrap()
		})
	})
}

// bulkBody is the expanded URL-list area: paste one URL per line, watch the
// resulting page count against the cap live, then append every row at once.
func (a *app) bulkBody(c *ui.Context, tk *theme.Tokens) {
	lines := parseURLLines(a.bulkText)
	existing := len(a.configs)
	if a.configsAreBlankDefaults() {
		existing = 0
	}
	over := existing+len(lines) > 10
	ui.Column(c).Gap(8).Padding(12).Radius(tk.BorderRadiusLG).AlignItems(ui.Stretch).
		Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Children(func() {
		field.TextArea(c, &a.bulkText, field.TextAreaProps{
			Placeholder: a.tr("ui.bulk.placeholder"),
			MinRows:     3,
			MaxRows:     8,
			Variant:     field.InputFilled,
		}).AlignSelf(ui.Stretch)
		preview, color := a.tr("ui.bulk.preview", len(lines), existing), tk.TextTertiary
		if over {
			preview, color = a.tr("err.bulkTooMany", len(lines), existing), tk.Error
		}
		ui.Text(c, preview).FontSize(12).TextColor(color).Wrap()
		if hint, ok := detectBulkVariants(lines); ok {
			msg := a.tr("ui.bulk.detected." + string(hint.Kind))
			if hint.Kind == variantsQuery {
				msg = a.tr("ui.bulk.detected.query", hint.Key)
			}
			names := a.bulkPageNames(lines, a.configsAreBlankDefaults())
			if len(names) > 10 {
				names = names[:10]
			}
			ui.Column(c).Gap(3).Padding(8, 10).Radius(tk.BorderRadiusSM).AlignItems(ui.Stretch).
				Background(tk.PrimaryFillTertiary).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, lucide.Globe()).FontSize(14).TextColor(tk.Primary).Shrink(0)
					ui.Text(c, msg).FontSize(11).TextColor(tk.Text).Grow(1).MinWidth(0).Wrap()
				})
				ui.Text(c, a.tr("ui.bulk.names", strings.Join(names, " · "))).FontSize(11).TextColor(tk.TextSecondary).Wrap()
			})
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Grow(1)
			if action.Button(c, a.tr("ui.cancel"), action.ButtonProps{Variant: action.Default, Size: theme.Small}).Clicked() {
				a.bulkOpen = false
			}
			if action.Button(c, a.tr("ui.bulk.generate"), action.ButtonProps{Variant: action.Primary, Size: theme.Small}).
				Disabled(len(lines) == 0 || over).Clicked() {
				if n, err := a.bulkAddURLs(a.bulkText); err != nil {
					a.setNoticeErr(err.Error())
				} else {
					a.bulkText = ""
					a.bulkOpen = false
					a.setNoticeOKKey("notice.bulkDone", n)
				}
			}
		})
	})
}

func (a *app) setupRow(c *ui.Context, tk *theme.Tokens, cfg *pageConfig, i int) {
	if a.fieldErr["network:"+cfg.id] != "" || a.fieldErr["inject:"+cfg.id] != "" {
		a.professionalMode = true
	}
	expanded := a.setupRowExpanded(cfg)
	c = c.Key(cfg.id)
	row := ui.Column(c).Gap(8).Padding(12).Radius(tk.BorderRadiusLG).AlignItems(ui.Stretch).
		Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary)
	if !expanded {
		row.Gap(4).Padding(9, 12)
	}
	row.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if i == 0 {
				display.Tag(c, a.tr("ui.page.primary"), display.TagProps{Color: display.TagProcessing, Size: theme.Small, Round: true})
			} else {
				display.Tag(c, a.tr("ui.page.n", i+1), display.TagProps{Size: theme.Small, Round: true})
			}
			if !expanded {
				if name := strings.TrimSpace(cfg.name); name != "" {
					ui.Text(c, name).FontSize(14).Bold().TextColor(tk.TextHeading).Grow(1).MinWidth(0).SingleLine().Tooltip(name)
				} else {
					ui.Row(c).Grow(1)
				}
			} else {
				ui.Row(c).Grow(1)
			}
			if len(a.configs) < 10 {
				cp := ui.ButtonBase(c).Label(a.tr("ui.page.copy")).Tooltip(a.tr("ui.page.copy")).Size(32, 32).Center().
					Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).TextColor(tk.TextTertiary)
				if cp.Hovered() {
					cp.TextColor(tk.Primary).Background(tk.FillTertiary)
				}
				cp.Children(func() { ui.Icon(c, lucide.Copy()).FontSize(16) })
				if cp.Clicked() {
					a.pendingDup = cfg.id
				}
			}
			if i > 0 && len(a.configs) > 1 {
				rm := ui.ButtonBase(c).Label(a.tr("ui.page.remove")).Tooltip(a.tr("ui.page.remove")).Size(32, 32).Center().
					Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).TextColor(tk.TextTertiary)
				if rm.Hovered() {
					rm.TextColor(tk.Error).Background(tk.ErrorFillTertiary)
				}
				rm.Children(func() { ui.Icon(c, lucide.Trash2()).FontSize(16) })
				if rm.Clicked() {
					a.pendingRemove = cfg.id
				}
			}
			if a.professionalMode {
				a.detailsToggleButton(c, tk, expanded, func() { a.toggleSetupDetails(cfg.id) })
			}
		})
		if !expanded {
			summary := strings.TrimSpace(cfg.url)
			muted := false
			if a.templateMode() {
				if preview := a.templatePreview(cfg); preview != "" {
					summary = preview
				}
			} else if summary == "" {
				summary = a.urlPlaceholder(i)
				muted = true
			}
			color := tk.TextSecondary
			if muted {
				color = tk.TextTertiary
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, summary).FontSize(12).TextColor(color).Grow(1).MinWidth(0).SingleLine().Tooltip(summary)
				w, h := clampRes(cfg.resW, a.resW), clampRes(cfg.resH, a.resH)
				ui.Text(c, fmt.Sprintf("%.0f×%.0f", w, h)).FontSize(11).TextColor(tk.TextTertiary).Shrink(0)
			})
			return
		}
		field.Input(c, &cfg.name, field.InputProps{Placeholder: a.tr("ui.page.name"), Variant: field.InputFilled}).
			Label(a.tr("ui.page.name"))
		if a.templateMode() {
			field.Input(c, &cfg.vars, field.InputProps{Placeholder: a.tr("ui.vars.placeholder"), Variant: field.InputFilled,
				Invalid: a.fieldErr["vars:"+cfg.id] != ""}).Label(a.tr("ui.vars"))
			a.fieldErrorText(c, tk, "vars:"+cfg.id)
		}
		urlLabel := a.tr("ui.page.urlLabel")
		if a.templateMode() {
			// In template mode this input holds a path, not a URL. Say so with a
			// persistent label: the placeholder is gone as soon as a value lands.
			a.fieldLabel(c, tk, a.tr("ui.page.path"))
			urlLabel = a.tr("ui.page.path")
		}
		field.Input(c, &cfg.url, field.InputProps{Placeholder: a.urlPlaceholder(i), Variant: field.InputFilled,
			Invalid: a.fieldErr["page:"+cfg.id] != ""}).Label(urlLabel)
		a.fieldErrorText(c, tk, "page:"+cfg.id)
		if a.templateMode() {
			a.fieldLabel(c, tk, a.tr("ui.template.preview"))
			ui.Text(c, a.templatePreview(cfg)).FontSize(12).TextColor(tk.Text).Wrap().
				Padding(6, 8).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary)
		}
		if !a.professionalMode {
			return
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			a.fieldLabel(c, tk, a.tr("ui.res"))
			a.helpButton(c, tk, "resolution:"+cfg.id, "ui.res.help")
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
				field.InputNumber(c, &cfg.resW, field.InputNumberProps{Min: 200, Max: 3840, Step: 10, Placeholder: a.tr("ui.res.w"), Variant: field.InputFilled}).
					Label(a.tr("ui.res.w"))
			})
			ui.Text(c, "×").TextColor(tk.TextTertiary)
			ui.Column(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
				field.InputNumber(c, &cfg.resH, field.InputNumberProps{Min: 200, Max: 3840, Step: 10, Placeholder: a.tr("ui.res.h"), Variant: field.InputFilled}).
					Label(a.tr("ui.res.h"))
			})
		})
		ui.Column(c).Gap(4).AlignItems(ui.Stretch).Children(func() {
			a.helpText(c, tk, "resolution:"+cfg.id, "ui.res.help")
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, a.tr("ui.network")).FontSize(12).TextColor(tk.TextTertiary)
				a.helpButton(c, tk, "network:"+cfg.id, "ui.network.hint")
			})
			preset := networkPreset(cfg)
			field.Select(c, &preset, field.SelectProps{Options: []field.SelectOption{
				{Value: networkPresetNormal, Label: a.tr("ui.network.preset.normal")},
				{Value: networkPresetWeak, Label: a.tr("ui.network.preset.weak")},
				{Value: networkPresetOffline, Label: a.tr("ui.network.preset.offline")},
				{Value: networkPresetCustom, Label: a.tr("ui.network.preset.custom")},
			}, Variant: field.InputOutlined}).AlignSelf(ui.Stretch)
			setNetworkPreset(cfg, preset)
			if preset == networkPresetCustom {
				a.renderNetworkTune(c, tk, cfg)
			}
			a.helpText(c, tk, "network:"+cfg.id, "ui.network.hint")
			a.fieldErrorText(c, tk, "network:"+cfg.id)
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, a.tr("ui.inject.js")).FontSize(12).TextColor(tk.TextTertiary)
				a.helpButton(c, tk, "inject:"+cfg.id, "ui.inject.js.hint")
			})
			field.TextArea(c, &cfg.injectJS, field.TextAreaProps{
				Placeholder: a.tr("ui.inject.js.placeholder"),
				MinRows:     2,
				MaxRows:     4,
				Variant:     field.InputFilled,
			}).AlignSelf(ui.Stretch).Label(a.tr("ui.inject.js"))
			a.helpText(c, tk, "inject:"+cfg.id, "ui.inject.js.hint")
			a.fieldErrorText(c, tk, "inject:"+cfg.id)
		})
	})
	if a.scrollErrField != "" && a.scrollErrField != a.lastScrolledErr &&
		(a.scrollErrField == "page:"+cfg.id || a.scrollErrField == "vars:"+cfg.id || a.scrollErrField == "inject:"+cfg.id || a.scrollErrField == "network:"+cfg.id) {
		row.ScrollIntoView()
		a.lastScrolledErr = a.scrollErrField
	}
}

// setupRowCollapsed reports whether a professional setup row is folded.
// Simple mode has no foldable fields, so rows always stay full.
func (a *app) setupRowCollapsed(cfg *pageConfig) bool {
	return a.professionalMode && a.setupCollapsed[cfg.id]
}

// setupRowExpanded reports whether a setup row renders its full fields.
func (a *app) setupRowExpanded(cfg *pageConfig) bool {
	return !a.setupRowCollapsed(cfg)
}

// anySetupExpanded reports whether any setup row is currently unfolded; the
// all-pages toggle collapses when true and expands otherwise.
func (a *app) anySetupExpanded() bool {
	for _, cfg := range a.configs {
		if !a.setupRowCollapsed(cfg) {
			return true
		}
	}
	return false
}

// setAllSetupCollapsed folds or unfolds every setup row at once.
func (a *app) setAllSetupCollapsed(collapsed bool) {
	if a.setupCollapsed == nil {
		a.setupCollapsed = map[string]bool{}
	}
	for _, cfg := range a.configs {
		if collapsed {
			a.setupCollapsed[cfg.id] = true
		} else {
			delete(a.setupCollapsed, cfg.id)
		}
	}
	a.invalidate()
}

func (a *app) toggleSetupDetails(id string) {
	if a.setupCollapsed == nil {
		a.setupCollapsed = map[string]bool{}
	}
	a.setupCollapsed[id] = !a.setupCollapsed[id]
	a.invalidate()
}

// fieldErrorText renders a field's validation error inline under the input.
func (a *app) fieldErrorText(c *ui.Context, tk *theme.Tokens, id string) {
	if msg := a.fieldErr[id]; msg != "" {
		ui.Text(c, msg).FontSize(12).TextColor(tk.Error).Wrap()
	}
}

func (a *app) templateMode() bool { return strings.TrimSpace(a.template) != "" }

// uaIcon maps a UA preset key (ua.go) to its select icon.
func uaIcon(key string) *ui.SVG {
	switch key {
	case "iphone", "android":
		return lucide.Smartphone()
	case "ipad", "androidTablet":
		return lucide.Tablet()
	case "chrome", "edge", "firefox":
		return lucide.Monitor()
	case "safari":
		return lucide.Laptop()
	case uaCustom:
		return lucide.Pencil()
	default:
		return lucide.Globe()
	}
}

// templatePreview renders a setup row's generated URL so the effect of the
// template and vars is visible while typing.
func (a *app) templatePreview(cfg *pageConfig) string {
	vars, bad := parseVars(cfg.vars)
	if bad != "" {
		return a.tr("err.varsShort", bad)
	}
	base, missing := renderTemplate(strings.TrimSpace(a.template), vars)
	if len(missing) > 0 {
		return a.tr("err.templateShort", strings.Join(missing, ", "))
	}
	clean, ok := cleanTemplateBase(base)
	if !ok {
		return a.tr("err.templateBaseShort")
	}
	preview, err := appendTemplatePath(clean, cfg.url)
	if err != nil {
		return a.tr("err.urlInvalid")
	}
	return preview
}

func (a *app) urlPlaceholder(i int) string {
	if a.templateMode() {
		return a.tr("ui.page.pathPlaceholder")
	}
	if i == 0 {
		return a.tr("ui.page.urlPrimary")
	}
	return a.tr("ui.page.urlInherit")
}

func (a *app) runtimeBody(c *ui.Context, tk *theme.Tokens, st appState) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		display.Tag(c, a.statusLabel(st.Status), display.TagProps{Color: statusColor(st.Status), Size: theme.Small, Round: true})
		hint := a.tr("ui.runtime.hint", len(st.Pages))
		if len(st.Pages) == 1 {
			hint = a.tr("ui.runtime.hint.single")
		}
		ui.Text(c, hint).FontSize(12).TextColor(tk.TextTertiary).Grow(1).SingleLine()
	})
	if st.Recording {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			display.Tag(c, a.tr("ui.record.tag", st.RecordSteps), display.TagProps{Color: display.TagError, Size: theme.Small, Round: true})
			ui.Text(c, st.RecordDir).FontSize(12).TextColor(tk.TextTertiary).Grow(1).MinWidth(0).SingleLine()
		})
	}
	a.renderConsistency(c, tk, st)
	if st.Replay != nil {
		a.renderReplay(c, tk, st.Replay)
	}
	a.renderMCPLog(c, tk)

	// The page cards are the run's object; the batch screenshot is one compact
	// row so it stays reachable without spending a third of the first screen on
	// a filename field. Where files land is in the label's tooltip, and the
	// result notice names the folder after a capture.
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, a.tr("ui.shot")).FontSize(12).TextColor(tk.TextTertiary).Tooltip(a.tr("ui.shot.hint")).Shrink(0)
		field.Input(c, &a.shotName, field.InputProps{Placeholder: a.tr("ui.shot.placeholder"), Variant: field.InputFilled}).
			Label(a.tr("ui.shot")).Grow(1).MinWidth(0)
		btn := action.Button(c, a.tr("ui.shotAll"), action.ButtonProps{Variant: action.Default, Size: theme.Small}).
			Shrink(0).Disabled(st.ShotBusy)
		if btn.Clicked() {
			a.screenshotAll()
		}
		if st.ShotBusy {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
		}
	})
	if st.ViewMode == "free" {
		if action.Button(c, a.tr("ui.canvas.shot"), action.ButtonProps{Variant: action.Default, Size: theme.Small}).
			AlignSelf(ui.Stretch).Disabled(st.ShotBusy).Clicked() {
			a.screenshotCanvas()
		}
	}

	for _, ps := range st.Pages {
		a.pageCard(c, tk, ps, st.ActiveID, st.ViewMode, st.PrimaryOnly, st.Status == "running")
	}
}

func (a *app) pageCard(c *ui.Context, tk *theme.Tokens, ps pageState, activeID, viewMode string, primaryOnly, canRepair bool) {
	locked := primaryOnly && !ps.IsPrimary
	expanded := a.pageDetails[ps.ID]
	c = c.Key(ps.ID)
	card := clickableCard(c, tk, ps.Name, ps.ID == activeID, func() { a.setActive(ps.ID) })
	if expanded {
		card.AlignSelf(ui.Stretch).Padding(14).Gap(10)
	} else {
		card.AlignSelf(ui.Stretch).Padding(12).Gap(6)
	}
	card.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, ps.Name).FontSize(15).Bold().TextColor(tk.TextHeading).Grow(1).MinWidth(0).SingleLine()
			if ps.IsPrimary {
				display.Tag(c, a.tr("ui.primaryTag"), display.TagProps{Color: display.TagProcessing, Size: theme.Small, Round: true})
			}
			if ps.Syncing {
				label := a.tr("ui.syncing")
				if ps.Pending > 1 {
					label = a.tr("ui.syncing.pending", ps.Pending)
				}
				display.Tag(c, label, display.TagProps{Color: display.TagProcessing, Size: theme.Small, Round: true, Icon: lucide.RefreshCw()})
			}
			if ps.Diverged {
				// One state tag, not two: a page that fell off the flow is not
				// "ready" in any useful sense, and the repair action has to stay
				// above the fold even when the card is clipped.
				display.Tag(c, a.tr("ui.page.diverged"), display.TagProps{Color: display.TagWarning, Size: theme.Small, Round: true})
				if canRepair {
					btn := action.Button(c, a.tr("ui.page.realign"), action.ButtonProps{Variant: action.Default, Size: theme.Small})
					if ps.Expected != "" {
						btn.Tooltip(ps.Expected)
					}
					if btn.Clicked() {
						a.realignPage(ps.ID)
					}
				}
			} else {
				display.Tag(c, a.pageStatusLabel(ps.Status), display.TagProps{Color: pageStatusColor(ps.Status), Size: theme.Small, Round: true})
			}
			a.pageDetailsToggle(c, tk, ps.ID, expanded)
		})
		if !expanded {
			// Keep one line of URL context; the editable field and the sync
			// controls sit behind the chevron so ten pages stay scannable.
			shown := ps.URL
			if shown == "" {
				shown = a.tr("ui.page.urlLabel")
			}
			ui.Text(c, shown).FontSize(11).TextColor(tk.TextTertiary).SingleLine()
		}
		// Canvas width is a free-canvas-only control users adjust constantly;
		// it stays on the summary so resizing never needs the card expanded.
		if viewMode == "free" {
			w := a.canvasWidthForID(ps.ID)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, a.tr("ui.canvas.size")).FontSize(12).TextColor(tk.TextSecondary).Grow(1)
				a.iconButton(c, tk, lucide.Minus(), a.tr("ui.canvas.smaller"), func() { a.resizeCanvasPage(ps.ID, -canvasStep) }, w <= canvasMinWidth)
				ui.Text(c, fmt.Sprintf("%.0f px", w)).FontSize(12).TextColor(tk.Text).SingleLine()
				a.iconButton(c, tk, lucide.Plus(), a.tr("ui.canvas.larger"), func() { a.resizeCanvasPage(ps.ID, canvasStep) }, w >= canvasMaxWidth)
			})
		}
		if expanded {
			draft := a.runtimeURLDraft(ps.ID, ps.URL)
			ui.Column(c).Gap(6).AlignItems(ui.Stretch).Children(func() {
				field.Input(c, &draft.value, field.InputProps{Placeholder: a.tr("ui.page.urlLabel"), Variant: field.InputFilled}).
					Label(a.tr("ui.page.urlLabel")).Disabled(locked)
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, a.tr("ui.page.urlHint")).FontSize(11).TextColor(tk.TextTertiary).Grow(1).Wrap()
					open := action.Button(c, a.tr("ui.page.urlOpen"), action.ButtonProps{Variant: action.Default, Size: theme.Small}).Disabled(locked)
					if open.Clicked() {
						if err := a.navigatePage(ps.ID, draft.value); err != nil {
							a.setNoticeErr(err.Error())
						}
					}
				})
			})
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, a.tr("ui.sync")).FontSize(13).TextColor(tk.TextSecondary)
				choice.Switch(c, a.syncUIFor(ps), choice.SwitchProps{Size: theme.Small}).Label(a.tr("ui.sync")).Disabled(locked)
				ui.Row(c).Grow(1)
				a.iconButton(c, tk, lucide.RefreshCw(), a.tr("ui.reload"), func() { a.reloadPage(ps.ID) }, locked)
			})
		}
		if ps.Error != nil {
			ui.Text(c, syncErrorReason(ps.Error.Code, a.currentLang())).FontSize(12).TextColor(tk.Error).Wrap()
		}
		if ps.NavError != nil {
			ui.Text(c, navErrorReason(ps.NavError.Name, a.currentLang(), ps.simulatedOffline)).FontSize(12).TextColor(tk.Error).Wrap()
		}
		if ps.NetworkError != "" {
			ui.Text(c, a.tr("ui.network.error", ps.NetworkError)).FontSize(12).TextColor(tk.Warning).Wrap()
		}
	})
}

// pageDetailsToggle renders the chevron that opens a runtime page card's URL
// and sync controls; the summary line stays the default so long page lists
// scan fast.
func (a *app) pageDetailsToggle(c *ui.Context, tk *theme.Tokens, id string, expanded bool) {
	a.detailsToggleButton(c, tk, expanded, func() { a.togglePageDetails(id) })
}

// detailsToggleButton is the shared chevron button used by runtime page cards
// and professional setup rows to fold their detail block.
func (a *app) detailsToggleButton(c *ui.Context, tk *theme.Tokens, expanded bool, onClick func()) {
	label := a.tr("ui.page.expand")
	icon := lucide.ChevronDown()
	if expanded {
		label = a.tr("ui.page.collapse")
		icon = lucide.ChevronUp()
	}
	b := ui.ButtonBase(c).Label(label).Tooltip(label).Size(28, 28).Center().
		Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).TextColor(tk.TextTertiary).Shrink(0).Expanded(expanded)
	if b.Hovered() {
		b.TextColor(tk.Text).Background(tk.FillTertiary)
	}
	b.Children(func() { ui.Icon(c, icon).FontSize(15) })
	if b.Clicked() {
		onClick()
	}
}

func (a *app) togglePageDetails(id string) {
	if a.pageDetails == nil {
		a.pageDetails = map[string]bool{}
	}
	a.pageDetails[id] = !a.pageDetails[id]
	a.invalidate()
}

func (a *app) canvasWidthForID(id string) float32 {
	if a.canvasWidths == nil {
		a.canvasWidths = map[string]float64{}
	}
	w := a.canvasWidths[id]
	if w <= 0 {
		w = 320
	}
	return float32(min(max(w, canvasMinWidth), canvasMaxWidth))
}

func (a *app) canvasWidth(p *pageRecord) float32 {
	return a.canvasWidthForID(p.id)
}

func canvasPageHeight(p *pageRecord, w float32) float32 {
	return w * float32(p.resH) / float32(p.resW)
}

func canvasResizeDelta(dx, dy float32, resW, resH float64) float64 {
	delta := float64(dx)
	vertical := float64(dy) * resW / resH
	if math.Abs(vertical) > math.Abs(delta) {
		delta = vertical
	}
	return delta
}

func (a *app) resizeCanvasPage(id string, delta float64) {
	a.mu.Lock()
	w := a.canvasWidths[id]
	if w <= 0 {
		w = 320
	}
	a.canvasWidths[id] = min(max(w+delta, canvasMinWidth), canvasMaxWidth)
	pages := make([]*pageRecord, 0, len(a.order))
	for _, pageID := range a.order {
		if p := a.pages[pageID]; p != nil && !p.closed {
			pages = append(pages, p)
		}
	}
	a.ensureCanvasLayoutLocked(pages)
	a.resolveCanvasCollisionsLocked(pages, id)
	a.mu.Unlock()
	a.invalidate()
}

func (a *app) liveCanvasPages() []*pageRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.liveCanvasPagesLocked()
}

func (a *app) liveCanvasPagesLocked() []*pageRecord {
	pages := make([]*pageRecord, 0, len(a.order))
	for _, pageID := range a.order {
		if p := a.pages[pageID]; p != nil && !p.closed {
			pages = append(pages, p)
		}
	}
	return pages
}

func (a *app) syncCanvasViewport(c *ui.Context) {
	winW, winH := c.Size()
	barH := c.TitleBar().Height
	a.canvasViewW = float64(max(winW-a.panelW-2*stagePadding, 1))
	a.canvasViewH = float64(max(winH-barH-toolbarHeight-2*stagePadding, 1))
}

// canvasColumns matches the initial arrangement to page shape: landscape pages
// wrap at three columns, while portrait/mobile pages can sit five across.
func canvasColumns(pages []*pageRecord) int {
	n := len(pages)
	if n == 0 {
		return 1
	}
	portrait := 0
	for _, p := range pages {
		if p.resH > p.resW {
			portrait++
		}
	}
	maxCols := 3
	if portrait*2 >= n {
		maxCols = 5
	}
	return min(n, maxCols)
}

// canvasDefaultWidth picks an initial display width that fits the current
// stage viewport without shrinking every page to the old fixed 320 px default.
// It never scales mobile pages above their configured CSS width, and clamps to
// the same bounds as manual resizing.
func (a *app) canvasDefaultWidth(p *pageRecord, cols, rows int) float64 {
	resW, resH := p.resW, p.resH
	if resW < 1 {
		resW = 1280
	}
	if resH < 1 {
		resH = 800
	}
	w := resW
	if a.canvasViewW > 0 && a.canvasViewH > 0 && cols > 0 && rows > 0 {
		slotW := (a.canvasViewW - canvasGap*float64(cols-1)) / float64(cols)
		slotH := (a.canvasViewH-canvasGap*float64(rows-1))/float64(rows) - canvasLabelH
		if slotW > 0 && slotH > 0 {
			w = min(w, slotW, slotH*resW/resH)
		}
	} else if resW > 640 {
		w = 640
	}
	return min(max(w, canvasMinWidth), canvasMaxWidth)
}

func (a *app) ensureCanvasLayout(pages []*pageRecord) {
	a.mu.Lock()
	a.ensureCanvasLayoutLocked(pages)
	a.mu.Unlock()
}

// ensureCanvasStackLocked keeps the paint order in sync with live pages, with
// newly created pages appended on top. Existing order is preserved.
func (a *app) ensureCanvasStackLocked(pages []*pageRecord) {
	live := make(map[string]bool, len(pages))
	for _, p := range pages {
		live[p.id] = true
	}
	stack := make([]string, 0, len(pages))
	seen := make(map[string]bool, len(pages))
	for _, id := range a.canvasStack {
		if live[id] && !seen[id] {
			stack = append(stack, id)
			seen[id] = true
		}
	}
	for _, p := range pages {
		if !seen[p.id] {
			stack = append(stack, p.id)
			seen[p.id] = true
		}
	}
	a.canvasStack = stack
}

// bringCanvasPageToFrontLocked moves id to the top of the canvas paint order.
func (a *app) bringCanvasPageToFrontLocked(id string) bool {
	for i, existing := range a.canvasStack {
		if existing != id {
			continue
		}
		if i == len(a.canvasStack)-1 {
			return false
		}
		copy(a.canvasStack[i:], a.canvasStack[i+1:])
		a.canvasStack[len(a.canvasStack)-1] = id
		return true
	}
	return false
}

// canvasPaintOrderLocked returns live page IDs bottom to top, preferring the
// explicit stacking order and falling back to creation order for older state.
func (a *app) canvasPaintOrderLocked() []string {
	order := make([]string, 0, len(a.order))
	seen := make(map[string]bool, len(a.order))
	add := func(id string) {
		p := a.pages[id]
		if p == nil || p.closed || seen[id] {
			return
		}
		order = append(order, id)
		seen[id] = true
	}
	for _, id := range a.canvasStack {
		add(id)
	}
	for _, id := range a.order {
		add(id)
	}
	return order
}

func (a *app) ensureCanvasLayoutLocked(pages []*pageRecord) {
	if a.canvasWidths == nil {
		a.canvasWidths = map[string]float64{}
	}
	if a.canvasPos == nil {
		a.canvasPos = map[string][2]float64{}
	}
	if len(a.pendingCanvasLayout) > 0 {
		allPlaced := len(a.pendingCanvasLayout) == len(pages) && len(pages) > 0
		if allPlaced {
			for _, layout := range a.pendingCanvasLayout {
				if layout.Width <= 0 {
					allPlaced = false
					break
				}
			}
		}
		if allPlaced {
			for i, p := range pages {
				layout := a.pendingCanvasLayout[i]
				a.canvasWidths[p.id] = min(max(layout.Width, canvasMinWidth), canvasMaxWidth)
				a.canvasPos[p.id] = [2]float64{max(0, layout.X), max(0, layout.Y)}
			}
		}
		a.pendingCanvasLayout = nil
	}
	a.ensureCanvasStackLocked(pages)
	cols := canvasColumns(pages)
	rows := 1
	if len(pages) > 0 {
		rows = (len(pages) + cols - 1) / cols
	}
	for _, p := range pages {
		if w := a.canvasWidths[p.id]; w <= 0 {
			a.canvasWidths[p.id] = a.canvasDefaultWidth(p, cols, rows)
		}
	}
	x, y, rowH, col := 0.0, 0.0, 0.0, 0
	for _, p := range pages {
		if _, ok := a.canvasPos[p.id]; !ok {
			if col == cols {
				x, y, rowH, col = 0, y+rowH+canvasGap, 0, 0
			}
			a.canvasPos[p.id] = [2]float64{x, y}
			w := a.canvasWidth(p)
			h := float64(canvasPageHeight(p, w))
			rowH = max(rowH, h+canvasLabelH)
			x += float64(w) + canvasGap
			col++
		}
	}
}

func canvasRectsOverlap(a [2]float64, aw, ah float64, b [2]float64, bw, bh float64) bool {
	return a[0] < b[0]+bw+canvasGap && a[0]+aw+canvasGap > b[0] &&
		a[1] < b[1]+bh+canvasLabelH+canvasGap && a[1]+ah+canvasLabelH+canvasGap > b[1]
}

func (a *app) resolveCanvasCollisionsLocked(pages []*pageRecord, resizedID string) {
	for pass := 0; pass < max(1, len(pages)*len(pages)); pass++ {
		changed := false
		for _, p := range pages {
			if p.id == resizedID {
				continue
			}
			pos := a.canvasPos[p.id]
			w := a.canvasWidth(p)
			h := float64(canvasPageHeight(p, w))
			for _, blocker := range pages {
				if blocker.id == p.id {
					continue
				}
				bpos := a.canvasPos[blocker.id]
				bw := a.canvasWidth(blocker)
				bh := float64(canvasPageHeight(blocker, bw))
				if canvasRectsOverlap(pos, float64(w), h, bpos, float64(bw), bh) {
					pos[1] = bpos[1] + bh + canvasLabelH + canvasGap
					changed = true
				}
			}
			a.canvasPos[p.id] = pos
		}
		if !changed {
			return
		}
	}
}

func (a *app) resetCanvasLayout(pages []*pageRecord) {
	a.mu.Lock()
	a.canvasWidths = map[string]float64{}
	a.canvasPos = map[string][2]float64{}
	a.canvasStack = nil
	a.pendingCanvasLayout = nil
	a.canvasScroll = ui.ScrollState{}
	a.ensureCanvasLayoutLocked(pages)
	a.mu.Unlock()
	a.invalidate()
}

// fitCanvasLayout scales the current arrangement proportionally so the whole
// canvas becomes visible in one screen, preserving relative positions.
func (a *app) fitCanvasLayout(pages []*pageRecord) {
	a.mu.Lock()
	if len(pages) == 0 || a.canvasViewW <= 0 || a.canvasViewH <= 0 {
		a.mu.Unlock()
		return
	}
	a.ensureCanvasLayoutLocked(pages)
	maxX, maxY := 0.0, 0.0
	for _, p := range pages {
		pos := a.canvasPos[p.id]
		w := float64(a.canvasWidth(p))
		h := float64(canvasPageHeight(p, float32(w)))
		maxX = max(maxX, pos[0]+w)
		maxY = max(maxY, pos[1]+h+canvasLabelH)
	}
	if maxX <= 0 || maxY <= 0 {
		a.mu.Unlock()
		return
	}
	scale := min(a.canvasViewW/maxX, a.canvasViewH/maxY)
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale <= 0 {
		a.mu.Unlock()
		return
	}
	scale = min(scale, 4)
	for _, p := range pages {
		pos := a.canvasPos[p.id]
		w := float64(a.canvasWidth(p))
		a.canvasWidths[p.id] = min(max(w*scale, canvasMinWidth), canvasMaxWidth)
		a.canvasPos[p.id] = [2]float64{pos[0] * scale, pos[1] * scale}
	}
	a.canvasScroll = ui.ScrollState{}
	a.mu.Unlock()
	a.invalidate()
}

func (a *app) renderStage(c *ui.Context, tk *theme.Tokens, st appState) {
	a.mu.Lock()
	mobile := a.taskViewMode == "mobile"
	free := a.taskViewMode == "free"
	var activeView *mygo.WebView
	var activeRec *pageRecord
	activeName := ""
	if p := a.pages[st.ActiveID]; p != nil && !p.closed {
		activeView = p.view
		activeRec = p
		activeName = p.name
	}
	var all []*pageRecord
	for _, id := range a.order {
		if p := a.pages[id]; p != nil && !p.closed {
			all = append(all, p)
		}
	}
	a.mu.Unlock()

	zoom := float64(c.Zoom())
	barH := c.TitleBar().Height

	ui.Column(c).Grow(1).MinWidth(0).Background(tk.BgLayout).Children(func() {
		ui.Row(c).Height(toolbarHeight).Padding(0, 16).Gap(10).AlignItems(ui.Center).
			Background(tk.BgContainer).Children(func() {
			if a.verifyView.open {
				ui.Text(c, a.tr("ui.verify")).FontSize(15).Bold().TextColor(tk.TextHeading).Grow(1).MinWidth(0).SingleLine()
			} else if a.recView.open {
				ui.Text(c, a.tr("rec.title")).FontSize(15).Bold().TextColor(tk.TextHeading).Grow(1).MinWidth(0).SingleLine()
			} else if mobile && len(all) > 0 {
				ui.Text(c, a.tr("ui.mobile.title", len(all))).FontSize(15).Bold().TextColor(tk.TextHeading).Grow(1).MinWidth(0).SingleLine()
			} else if free && len(all) > 0 {
				ui.Text(c, a.tr("ui.canvas.title", len(all))).FontSize(15).Bold().TextColor(tk.TextHeading).Grow(1).MinWidth(0).SingleLine()
			} else {
				label := activeName
				if label == "" {
					label = a.tr("ui.noSelection")
				}
				ui.Text(c, label).FontSize(15).Bold().TextColor(tk.TextHeading).Grow(1).MinWidth(0).SingleLine()
				if activeRec != nil {
					ui.Text(c, fmt.Sprintf("%.0f × %.0f", activeRec.resW, activeRec.resH)).FontSize(13).TextColor(tk.TextTertiary)
				}
			}
			if (st.Status == "running" || st.Status == "stopping") && !a.verifyView.open && !a.recView.open {
				// Show the count only when it means something: all settled, or a
				// real divergence. A paused/failed follower already has the red
				// error bar, and a neutral count there only contradicts it.
				ok, total := consistencyCounts(st)
				switch {
				case total > 0 && ok == total:
					display.Tag(c, a.tr("ui.consistency.tag", ok, total), display.TagProps{Color: display.TagSuccess, Size: theme.Small, Round: true})
				case divergedCount(st) > 0:
					display.Tag(c, a.tr("ui.consistency.tag", ok, total), display.TagProps{Color: display.TagWarning, Size: theme.Small, Round: true})
				}
			}
			// Keep the toolbar's button count and order stable while an overlay is
			// open: toggles stay in place (active state highlights the open view)
			// and clicking the active one closes it, so buttons never jump under
			// the pointer and a tooltip always names the button beneath it.
			a.recToggleButton(c, tk)
			verifyLabel := a.tr("ui.verify")
			if a.verifyView.open {
				verifyLabel = a.tr("ui.verify.close")
			}
			a.toggleIconButton(c, tk, lucide.ShieldCheck(), verifyLabel, a.verifyView.open, func() { a.toggleVerification() })
			if st.Status == "running" {
				a.renderFlowToggleButton(c, tk)
			}
			a.renderEvidenceButton(c, tk)
			if st.Status == "running" {
				a.renderPageDiffButton(c, tk)
			}
			if activeView != nil {
				overlayOpen := a.recView.open || a.verifyView.open || a.flowView.open || a.evidenceView.open || a.diffView.open
				if free {
					a.iconButton(c, tk, lucide.Maximize2(), a.tr("ui.canvas.fit"), func() { a.fitCanvasLayout(all) }, overlayOpen)
					a.iconButton(c, tk, lucide.Scan(), a.tr("ui.canvas.reset"), func() { a.resetCanvasLayout(all) }, overlayOpen)
					a.iconButton(c, tk, lucide.Image(), a.tr("ui.canvas.shot"), func() { a.screenshotCanvas() }, st.ShotBusy || overlayOpen)
				}
				a.iconButton(c, tk, lucide.Camera(), a.tr("ui.shotAll"), func() { a.screenshotAll() }, st.ShotBusy || overlayOpen)
				a.iconButton(c, tk, lucide.RefreshCw(), a.tr("ui.reload"), func() { a.reloadPage(st.ActiveID) },
					overlayOpen || (st.PrimaryOnly && activeRec != nil && !activeRec.isPrimary))
			}
			// With the side panel tucked away the footer's primary action is
			// hidden, so the toolbar carries a compact Stop / Cancel control.
			// Switch halfway through the slide so neither state briefly shows a
			// duplicate or leaves the user without either control.
			if a.panelW < panelWidth*0.35 {
				switch st.Status {
				case "running":
					a.toolbarDangerButton(c, tk, a.tr("ui.stop"), func() {
						a.confirmStop = true
						a.invalidate()
					})
				case "starting":
					if action.Button(c, a.tr("ui.cancel"), action.ButtonProps{Variant: action.Default, Size: theme.Small}).Clicked() {
						a.cancelStart()
					}
				}
			}
		})

		if st.Status == "starting" {
			a.renderStartingStage(c, tk)
		} else if mobile && len(all) > 0 {
			a.renderMobileStage(c, tk, all, zoom, barH, st)
		} else if free && len(all) > 0 {
			a.renderFreeStage(c, tk, all, zoom, barH, st)
		} else {
			a.renderDesktopStage(c, tk, st, all, zoom, barH, activeView, activeRec)
		}
		if a.recView.open {
			a.renderRecordingsOverlay(c, tk, barH)
		} else if a.verifyView.open {
			a.renderVerificationOverlay(c, tk, st, barH)
		} else if a.flowView.open {
			a.renderFlowOverlay(c, tk, barH, st.Recording)
		} else if a.evidenceView.open {
			a.renderEvidenceOverlay(c, tk, barH)
		} else if a.diffView.open {
			a.renderPageDiffOverlay(c, tk, barH)
		}
	})
}

// renderCaptureAnchors keeps every page natively placed even when its normal
// slot is scrolled outside the window. The invisible parent makes the native
// placement inert; visible stage placements built later replace it.
//
// The anchors stay inside a zero-size in-flow box so they commit before the
// stage's visible pages: MyGo layers web views in commit order, and an inert
// anchor left above a visible page would show its unscaled page through that
// page's hole once the page itself is dragged out of the canvas viewport.
func (a *app) renderCaptureAnchors(c *ui.Context, st appState) {
	if st.Status != "starting" && st.Status != "running" {
		return
	}
	a.mu.Lock()
	pages := make([]*pageRecord, 0, len(a.order))
	for _, id := range a.order {
		if p := a.pages[id]; p != nil && !p.closed {
			pages = append(pages, p)
		}
	}
	a.mu.Unlock()
	zoom := float64(c.Zoom())
	ui.Box(c).Width(0).Height(0).Shrink(0).Children(func() {
		for _, p := range pages {
			if p.view == nil {
				continue
			}
			nativeW, nativeH, _, _ := pageViewTransform(p, 1, 1)
			ui.Box(c).Absolute().Left(a.panelW + stagePadding).Top(toolbarHeight + stagePadding).
				Width(nativeW).Height(nativeH).Invisible().Children(func() {
				ui.WebView(c, p.view).Absolute().Left(0).Top(0).Width(nativeW).Height(nativeH)
			})
			a.applyPageZoom(p.view, p, zoom)
		}
	})
}

// renderStartingStage fills the stage with a dimmed skeleton at the configured
// resolution while the countdown runs, so the wait shows a preparing page
// instead of an empty black region.
func (a *app) renderStartingStage(c *ui.Context, tk *theme.Tokens) {
	_, pct := a.countdownProgress()
	winW, winH := c.Size()
	barH := c.TitleBar().Height
	regionW := max(winW-a.panelW-2*stagePadding, 1)
	regionH := max(winH-barH-toolbarHeight-2*stagePadding, 1)
	tw, th := float32(a.resW), float32(a.resH)
	if tw < 1 {
		tw = 1280
	}
	if th < 1 {
		th = 800
	}
	fit := min(regionW/tw, regionH/th, 1)
	if fit <= 0 {
		fit = 0.05
	}
	ui.Column(c).Grow(1).MinHeight(0).Center().Padding(stagePadding).Children(func() {
		feedback.Spin(c, feedback.SpinProps{Percent: &pct, Size: theme.Large, Tip: a.tr("ui.starting")}, func() {
			ui.Column(c).Width(tw*fit).Height(th*fit).Gap(12).Padding(24).Radius(8).
				Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Children(func() {
				ui.Box(c).Height(20).Width(tw * fit * 0.4).Radius(4).Background(tk.FillSecondary)
				ui.Box(c).Height(12).AlignSelf(ui.Stretch).Radius(4).Background(tk.FillTertiary)
				ui.Box(c).Height(12).AlignSelf(ui.Stretch).Radius(4).Background(tk.FillTertiary)
				ui.Box(c).Height(12).Width(tw * fit * 0.6).Radius(4).Background(tk.FillTertiary)
			})
		})
	})
}

// renderStageGuide is the idle first-run screen: it explains the three-step
// workflow instead of leaving a single dim line in an otherwise empty stage.
func (a *app) renderStageGuide(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Center().Gap(18).MaxWidth(560).Padding(24).Children(func() {
		ui.Box(c).Size(64, 64).Center().Radius(20).Background(tk.PrimaryFillTertiary).Children(func() {
			ui.Icon(c, lucide.Layers()).FontSize(30).TextColor(tk.Primary)
		})
		ui.Column(c).Gap(7).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.tr("ui.onboarding.title")).FontSize(24).Bold().TextColor(tk.TextHeading).TextAlign(ui.Center).Wrap()
			ui.Text(c, a.tr("ui.onboarding.subtitle")).FontSize(13).TextColor(tk.TextTertiary).TextAlign(ui.Center).MaxWidth(460).Wrap()
			if a.stageStopped {
				ui.Text(c, a.tr("ui.stage.stopped")).FontSize(12).TextColor(tk.Warning).TextAlign(ui.Center).Wrap()
			}
			if a.sidebarCollapsed {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(5, 10).Radius(tk.BorderRadius).Margin(4, 0, 0, 0).
					Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Children(func() {
					ui.Icon(c, lucide.PanelLeftOpen()).FontSize(13).TextColor(tk.TextTertiary).Shrink(0)
					ui.Text(c, a.tr("ui.stage.sidebarHidden")).FontSize(12).TextColor(tk.TextTertiary).Wrap()
				})
			}
		})
		ui.Column(c).Gap(9).AlignSelf(ui.Stretch).Children(func() {
			steps := []struct {
				title, body string
			}{
				{a.tr("ui.onboarding.step1.title"), a.tr("ui.onboarding.step1.body")},
				{a.tr("ui.onboarding.step2.title"), a.tr("ui.onboarding.step2.body")},
				{a.tr("ui.onboarding.step3.title"), a.tr("ui.onboarding.step3.body")},
			}
			for i, step := range steps {
				ui.Row(c).Gap(12).AlignItems(ui.Start).Padding(12, 14).Radius(tk.BorderRadiusLG).
					Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Children(func() {
					ui.Box(c).Size(26, 26).Center().Radius(13).Background(tk.PrimaryFillTertiary).Shrink(0).Children(func() {
						ui.Text(c, strconv.Itoa(i+1)).FontSize(12).Bold().TextColor(tk.Primary)
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
						ui.Text(c, step.title).FontSize(13).Bold().TextColor(tk.TextHeading)
						ui.Text(c, step.body).FontSize(12).TextColor(tk.TextTertiary).Wrap()
					})
				})
			}
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Icon(c, lucide.Zap()).FontSize(13).TextColor(tk.TextTertiary)
			ui.Text(c, a.tr("ui.onboarding.shortcut", primaryModifier())).FontSize(12).TextColor(tk.TextTertiary)
		})
	})
}

// renderDesktopStage fits the active page into the stage region.
func (a *app) renderDesktopStage(c *ui.Context, tk *theme.Tokens, st appState, all []*pageRecord, zoom float64, barH float32, activeView *mygo.WebView, activeRec *pageRecord) {
	ui.Column(c).Grow(1).MinHeight(0).Center().Padding(stagePadding).Children(func() {
		if activeView == nil {
			a.renderStageGuide(c, tk)
			return
		}
		winW, winH := c.Size()
		regionW := winW - a.panelW - 2*stagePadding
		regionH := winH - barH - toolbarHeight - 2*stagePadding
		if regionW < 1 {
			regionW = 1
		}
		if regionH < 1 {
			regionH = 1
		}
		tw, th := float32(activeRec.resW), float32(activeRec.resH)
		if tw < 1 {
			tw = 1280
		}
		if th < 1 {
			th = 800
		}
		// Fit the target resolution into the region; the page zooms by the
		// same factor times the UI zoom so its CSS viewport stays tw × th.
		fit := min(regionW/tw, regionH/th, 1)
		if fit <= 0 {
			fit = 0.05
		}
		// Every page stays placed, overlapped at the box origin and clipped to
		// it: WebView2 only renders placed views, and CapturePage never returns
		// for a hidden one, so batch screenshots must not depend on which page
		// is active. Absolute, because column flow would push every page after
		// the first below the clip box, leaving it unplaced and uncaptureable.
		ui.Column(c).Width(tw*fit).Height(th*fit).Center().Radius(8).Border(1, tk.Border).Clip().Children(func() {
			for _, p := range all {
				if p.id == st.ActiveID {
					continue
				}
				pw, ph := float32(p.resW), float32(p.resH)
				if pw < 1 {
					pw = 1280
				}
				if ph < 1 {
					ph = 800
				}
				pfit := min(regionW/pw, regionH/ph, 1)
				if pfit <= 0 {
					pfit = 0.05
				}
				a.placePageView(c, p, pw*pfit, ph*pfit, zoom, st.PrimaryOnly && !p.isPrimary)
				if st.PrimaryOnly && !p.isPrimary {
					a.primaryOnlyMask(c, tk)
				}
			}
			a.placePageView(c, activeRec, tw*fit, th*fit, zoom, st.PrimaryOnly && !activeRec.isPrimary)
			if st.PrimaryOnly && !activeRec.isPrimary {
				a.primaryOnlyMask(c, tk)
			}
			if ps, ok := pageStateByID(st.Pages, st.ActiveID); ok && ps.Status == "paused" {
				a.pausedMask(c, tk, ps, false)
			}
		})
	})
}

// renderRecordingsOverlay paints the browser above the stage region while the
// page stack stays built and placed underneath: removing the stage would hide
// every WebView, and CapturePage never returns for an unplaced view, so live
// recording and batch screenshots would stall while browsing.
func (a *app) renderRecordingsOverlay(c *ui.Context, tk *theme.Tokens, barH float32) {
	// The lightbox owns the screen while open; painting the opaque browser
	// panel here would cover it, so yield until the lightbox closes.
	if a.recView.lightbox != nil {
		return
	}
	winW, winH := c.Size()
	ui.Overlay(c, func() {
		panel := ui.Column(c).Absolute().Left(a.panelW).Top(barH + toolbarHeight).
			Width(winW - a.panelW).Height(winH - barH - toolbarHeight).
			Background(tk.BgLayout)
		// Reclaim native focus on open so Esc works even if a guest page held it.
		panel.TabStop(false).AutoFocus()
		if panel.OverlayShortcut(0, ui.KeyEscape) {
			a.toggleRecordings()
			return
		}
		panel.Children(func() {
			a.renderRecordings(c, tk)
		})
	})
}

func (a *app) renderFreeStage(c *ui.Context, tk *theme.Tokens, pages []*pageRecord, zoom float64, barH float32, st appState) {
	a.syncCanvasViewport(c)
	a.ensureCanvasLayout(pages)
	winW, winH := c.Size()
	regionW := max(winW-a.panelW-2*stagePadding, 1)
	regionH := max(winH-barH-toolbarHeight-2*stagePadding, 1)
	type placedPage struct {
		p          *pageRecord
		x, y, w, h float32
		z          int
	}
	placed := make([]placedPage, 0, len(pages))
	contentW, contentH := float32(regionW), float32(regionH)
	a.mu.Lock()
	stackZ := make(map[string]int, len(a.canvasStack))
	for z, id := range a.canvasStack {
		stackZ[id] = z
	}
	for _, p := range pages {
		pos := a.canvasPos[p.id]
		w := a.canvasWidth(p)
		h := w * float32(p.resH) / float32(p.resW)
		x, y := float32(pos[0]), float32(pos[1])
		placed = append(placed, placedPage{p: p, x: x, y: y, w: w, h: h, z: stackZ[p.id]})
		contentW = max(contentW, x+w+stagePadding)
		contentH = max(contentH, y+h+canvasLabelH+stagePadding)
	}
	a.mu.Unlock()
	var guides []canvasGuide
	ui.Column(c).Grow(1).MinHeight(0).Padding(stagePadding).Children(func() {
		ui.ScrollBoth(c).Fill().TrackScroll(&a.canvasScroll).Children(func() {
			ui.Box(c).Width(contentW).Height(contentH).Children(func() {
				for i := range placed {
					item := &placed[i]
					p := item.p
					ui.Box(c.Key(p.id)).Absolute().Left(item.x).Top(item.y).Width(item.w).ZIndex(item.z).Children(func() {
						header := ui.Row(c).Height(canvasLabelH).Padding(0, 8).Gap(6).AlignItems(ui.Center).
							Background(tk.BgContainer).Border(1, tk.BorderSecondary).BorderWidth(1, 1, 0, 0).
							Radius(7).Cursor(ui.CursorMove)
						dx, dy, held := header.Dragged()
						if held {
							a.mu.Lock()
							a.bringCanvasPageToFrontLocked(p.id)
							pos := a.canvasPos[p.id]
							pos[0] = max(0, pos[0]+float64(dx))
							pos[1] = max(0, pos[1]+float64(dy))
							others := make([]canvasSnapRect, 0, len(placed)-1)
							for j := range placed {
								other := &placed[j]
								if other.p.id == p.id {
									continue
								}
								others = append(others, canvasSnapRect{x: float64(other.x), y: float64(other.y), w: float64(other.w), h: float64(other.h) + canvasLabelH})
							}
							var snapped []canvasGuide
							pos, snapped = snapCanvasPosition(pos, float64(item.w), float64(item.h)+canvasLabelH, others, canvasSnapThreshold)
							guides = snapped
							a.canvasPos[p.id] = pos
							a.activeID = p.id
							item.z = len(a.canvasStack) - 1
							a.mu.Unlock()
							item.x, item.y = float32(pos[0]), float32(pos[1])
							contentW = max(contentW, item.x+item.w+stagePadding)
							contentH = max(contentH, item.y+item.h+canvasLabelH+stagePadding)
							a.invalidate()
						}
						header.Children(func() {
							ui.Icon(c, lucide.GripVertical()).FontSize(13).TextColor(tk.TextTertiary)
							ui.Text(c, p.name).FontSize(12).Bold().TextColor(tk.TextHeading).Grow(1).MinWidth(0).SingleLine()
							ui.Text(c, fmt.Sprintf("%.0f px", item.w)).FontSize(10).TextColor(tk.TextTertiary).SingleLine().
								Tooltip(fmt.Sprintf("%.0f×%.0f", p.resW, p.resH))
						})
						border := tk.BorderSecondary
						if p.id == st.ActiveID {
							border = tk.Primary
						}
						ui.Box(c).Width(item.w).Height(item.h).Clip().Radius(7).Border(1, border).Children(func() {
							a.placePageView(c, p, item.w, item.h, zoom, st.PrimaryOnly && !p.isPrimary)
							if st.PrimaryOnly && !p.isPrimary {
								a.primaryOnlyMask(c, tk)
							}
							if ps, ok := pageStateByID(st.Pages, p.id); ok && ps.Status == "paused" {
								a.pausedMask(c, tk, ps, item.w < 200)
							}
						})
						handle := ui.Box(c).Label(a.tr("ui.canvas.resizeHint")).Tooltip(a.tr("ui.canvas.resizeHint")).
							Size(28, 28).Absolute().Right(3).Bottom(3).Center().Radius(6).
							Cursor(ui.CursorResizeNWSE).Background(tk.BgElevated.Alpha(0.94)).Border(1, border)
						hx, hy, resizing := handle.Dragged()
						if resizing {
							delta := canvasResizeDelta(hx, hy, p.resW, p.resH)
							a.resizeCanvasPage(p.id, delta)
							item.w = a.canvasWidthForID(p.id)
							item.h = canvasPageHeight(p, item.w)
							contentW = max(contentW, item.x+item.w+stagePadding)
							contentH = max(contentH, item.y+item.h+canvasLabelH+stagePadding)
						}
						if handle.Hovered() {
							handle.BorderColor(tk.Primary).TextColor(tk.Primary)
						}
						handle.Children(func() { ui.Icon(c, lucide.Scaling()).FontSize(14) })
					})
				}
				for _, guide := range guides {
					color := tk.Primary.Alpha(0.75)
					if guide.vertical {
						ui.Box(c).Absolute().Left(guide.pos).Top(0).Width(1).Height(contentH).Background(color)
					} else {
						ui.Box(c).Absolute().Left(0).Top(guide.pos).Width(contentW).Height(1).Background(color)
					}
				}
			})
		})
	})
}

// renderMobileStage shows every page side by side, each fitted to an equal slot
// at its own resolution, so mobile layouts can be compared at a glance. Beyond
// five pages the grid wraps into rows instead of squeezing every column thin.
func (a *app) renderMobileStage(c *ui.Context, tk *theme.Tokens, pages []*pageRecord, zoom float64, barH float32, st appState) {
	n := len(pages)
	cols := min(n, 5)
	rows := (n + cols - 1) / cols
	winW, winH := c.Size()
	const hintH = 18
	hintText := a.tr("ui.mobile.hint")
	showHint := n > 1
	hintSpace := float32(0)
	if showHint {
		hintSpace = hintH + stagePadding
	}
	regionW := winW - a.panelW - 2*stagePadding
	regionH := winH - barH - toolbarHeight - 2*stagePadding - hintSpace
	if regionW < 1 {
		regionW = 1
	}
	if regionH < 1 {
		regionH = 1
	}
	gap := float32(stagePadding)
	slotW := (regionW - gap*float32(cols-1)) / float32(cols)
	if slotW < 1 {
		slotW = 1
	}
	slotH := (regionH-gap*float32(rows-1))/float32(rows) - (mobileLabelH + mobileSlotGap)
	if slotH < 1 {
		slotH = 1
	}

	ui.Column(c).Grow(1).MinHeight(0).Gap(stagePadding).Padding(stagePadding).AlignItems(ui.Stretch).Children(func() {
		if showHint {
			ui.Row(c).Height(hintH).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.Info()).FontSize(12).TextColor(tk.TextTertiary).Shrink(0)
				ui.Text(c, hintText).FontSize(11).TextColor(tk.TextTertiary).Grow(1).MinWidth(0).SingleLine().Tooltip(hintText)
			})
		}
		for start := 0; start < n; start += cols {
			rowPages := pages[start:min(start+cols, n)]
			ui.Row(c).Grow(1).MinHeight(0).Gap(stagePadding).Justify(ui.Center).Children(func() {
				for _, p := range rowPages {
					a.mobileSlot(c, tk, p, slotW, slotH, zoom, st)
				}
			})
		}
	})
}

// mobileSlot renders one page in a fixed-width mobile grid cell. The primary
// carries a badge and accent border, and a stage-level hint explains that only
// operations on the primary drive the followers.
func (a *app) mobileSlot(c *ui.Context, tk *theme.Tokens, p *pageRecord, slotW, slotH float32, zoom float64, st appState) {
	ui.Column(c).Width(slotW).Gap(mobileSlotGap).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Width(slotW).Height(mobileLabelH).Gap(5).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			if p.isPrimary {
				display.Tag(c, a.tr("ui.page.primary"), display.TagProps{Color: display.TagProcessing, Size: theme.Small, Round: true}).Shrink(0)
			}
			ui.Text(c, p.name).FontSize(12).Bold().TextColor(tk.TextHeading).SingleLine().MinWidth(0).Tooltip(p.name)
		})
		tw, th := float32(p.resW), float32(p.resH)
		if tw < 1 {
			tw = 390
		}
		if th < 1 {
			th = 844
		}
		fit := min(slotW/tw, slotH/th, 1)
		if fit <= 0 {
			fit = 0.05
		}
		boxBorder := tk.Border
		borderW := float32(1)
		if p.isPrimary {
			boxBorder = tk.Primary
			borderW = 2
		}
		ui.Box(c).Width(tw*fit).Height(th*fit).Clip().Radius(8).Border(borderW, boxBorder).Children(func() {
			a.placePageView(c, p, tw*fit, th*fit, zoom, st.PrimaryOnly && !p.isPrimary)
			if st.PrimaryOnly && !p.isPrimary {
				a.primaryOnlyMask(c, tk)
			}
			if ps, ok := pageStateByID(st.Pages, p.id); ok && ps.Status == "paused" {
				a.pausedMask(c, tk, ps, slotW < 160)
			}
		})
	})
}

func (a *app) primaryOnlyMask(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Absolute().Fill().Center().AlignItems(ui.Center).Padding(12).
		Background(tk.BgLayout.Alpha(0.08)).Cursor(ui.CursorNotAllowed).Children(func() {
		display.Tag(c, a.tr("ui.primaryOnly"), display.TagProps{Color: display.TagGray, Size: theme.Small, Round: true, Icon: lucide.Lock()})
	})
}

// pausedMask overlays a paused page's stage slot with a translucent scrim, the
// pause reason and a Resume action, so a desynced variant is obvious at a glance
// instead of looking like a live page. WebView2 is composited (windowless), so a
// native scrim paints above it.
func (a *app) pausedMask(c *ui.Context, tk *theme.Tokens, ps pageState, compact bool) {
	ui.Column(c).Absolute().Fill().Center().AlignItems(ui.Center).Gap(8).Padding(16).
		Background(tk.BgLayout.Alpha(0.72)).Children(func() {
		if compact {
			// Narrow mobile slots can't fit the reason text; an icon-only Resume
			// keeps the recovery clickable inside the clip.
			b := ui.ButtonBase(c).Label(a.tr("ui.resume")).Tooltip(a.tr("ui.resume")).Size(32, 32).Center().
				Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).Background(tk.Primary).TextColor(tk.PrimaryText)
			b.Children(func() { ui.Icon(c, lucide.Play()).FontSize(16) })
			if b.Clicked() {
				a.resumePage(ps.ID)
			}
			return
		}
		display.Tag(c, a.tr("page.paused"), display.TagProps{Color: display.TagWarning, Size: theme.Small, Round: true})
		reason := ""
		if ps.Error != nil {
			reason = syncErrorReason(ps.Error.Code, a.currentLang())
		} else if ps.NavError != nil {
			reason = navErrorReason(ps.NavError.Name, a.currentLang(), ps.simulatedOffline)
		}
		if reason != "" {
			ui.Text(c, reason).FontSize(12).TextColor(tk.Text).Wrap()
		}
		if action.Button(c, a.tr("ui.resume"), action.ButtonProps{Variant: action.Primary, Size: theme.Small}).Clicked() {
			a.resumePage(ps.ID)
		}
	})
}

func pageStateByID(pages []pageState, id string) (pageState, bool) {
	for _, ps := range pages {
		if ps.ID == id {
			return ps, true
		}
	}
	return pageState{}, false
}

// placePageView keeps the native page at its configured resolution and scales
// only its visual frame, so screenshots never require a layout transition.
func (a *app) placePageView(c *ui.Context, rec *pageRecord, displayW, displayH float32, zoom float64, disabled bool) {
	nativeW, nativeH, scaleX, scaleY := pageViewTransform(rec, displayW, displayH)
	ui.WebView(c, rec.view).Absolute().Left(0).Top(0).Width(nativeW).Height(nativeH).Shrink(0).
		TransformOrigin(0, 0).Scale(scaleX, scaleY).Radius(8).Disabled(disabled)
	a.applyPageZoom(rec.view, rec, zoom)
}

func pageViewTransform(rec *pageRecord, displayW, displayH float32) (nativeW, nativeH, scaleX, scaleY float32) {
	nativeW, nativeH = float32(rec.resW), float32(rec.resH)
	if nativeW < 1 {
		nativeW = 1280
	}
	if nativeH < 1 {
		nativeH = 800
	}
	return nativeW, nativeH, displayW / nativeW, displayH / nativeH
}

func (a *app) applyPageZoom(view *mygo.WebView, rec *pageRecord, zoom float64) {
	if rec == nil {
		return
	}
	if zoom <= 0 {
		zoom = 1
	}
	if math.Abs(zoom-rec.appliedZoom) > 0.001 {
		view.Page().SetZoomFactor(zoom)
		rec.appliedZoom = zoom
	}
}

// dangerButton is a full-width, error-colored action (used for stopping a run),
// deliberately distinct from the filled primary "start" button it replaces.
func (a *app) dangerButton(c *ui.Context, tk *theme.Tokens, label string, onClick func()) {
	b := ui.ButtonBase(c).Label(label).Tooltip(label).Height(40).Center().Radius(tk.BorderRadius).
		AlignSelf(ui.Stretch).Background(tk.ErrorFillTertiary).Border(1, tk.Error).
		TextColor(tk.Error).Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(theme.Mix(tk.ErrorFillTertiary, tk.Error, 0.18))
	}
	b.Children(func() { ui.Text(c, label).FontSize(14).Bold().TextColor(tk.Error) })
	if b.Clicked() {
		onClick()
	}
}

// toolbarDangerButton is the compact destructive action shown in the stage
// toolbar while the side panel is collapsed during a run.
func (a *app) toolbarDangerButton(c *ui.Context, tk *theme.Tokens, label string, onClick func()) {
	b := ui.ButtonBase(c).Label(label).Tooltip(label).Height(32).PaddingX(10).Gap(6).AlignItems(ui.Center).
		Radius(tk.BorderRadiusSM).Background(tk.ErrorFillTertiary).Border(1, tk.Error).
		TextColor(tk.Error).Cursor(ui.CursorPointer).Shrink(0)
	if b.Hovered() {
		b.Background(theme.Mix(tk.ErrorFillTertiary, tk.Error, 0.18))
	}
	b.Children(func() {
		ui.Icon(c, lucide.Square()).FontSize(12).TextColor(tk.Error)
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(tk.Error).SingleLine()
	})
	if b.Clicked() {
		onClick()
	}
}

// iconButton renders a fixed-size icon-only button with a tooltip and an
// accessible name (the label is never drawn; see the help text for the same
// rule). It reports disabled state by dimming and refusing the press.
func (a *app) iconButton(c *ui.Context, tk *theme.Tokens, svg *ui.SVG, label string, onClick func(), disabled ...bool) {
	off := len(disabled) > 0 && disabled[0]
	b := ui.ButtonBase(c).Label(label).Tooltip(label).Size(40, 40).Center().
		Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).TextColor(tk.TextSecondary).Disabled(off)
	if off {
		b.TextColor(tk.TextQuaternary).Cursor(ui.CursorDefault)
	} else if b.Hovered() {
		b.TextColor(tk.Primary).Background(tk.FillTertiary)
	}
	b.Children(func() { ui.Icon(c, svg).FontSize(16) })
	if !off && b.Clicked() {
		onClick()
	}
}

// toggleIconButton is a toolbar icon that both opens and closes its overlay;
// the active state stays visibly highlighted at a fixed position.
func (a *app) toggleIconButton(c *ui.Context, tk *theme.Tokens, svg *ui.SVG, label string, active bool, onClick func()) {
	b := ui.ButtonBase(c).Label(label).Tooltip(label).Size(40, 40).Center().
		Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).TextColor(tk.TextSecondary)
	if active {
		b.TextColor(tk.Primary).Background(tk.PrimaryFillTertiary)
	} else if b.Hovered() {
		b.TextColor(tk.Primary).Background(tk.FillTertiary)
	}
	b.Children(func() { ui.Icon(c, svg).FontSize(16) })
	if b.Clicked() {
		onClick()
	}
}

// mcpIndicator shows whether the loopback MCP server is live and offers its
// current address for copying. It reads the in-process server, never the
// discovery file, so a stale mcp.json from an earlier launch can't mislead.
func (a *app) mcpIndicator(c *ui.Context, tk *theme.Tokens) {
	on := a.mcp != nil
	label := a.tr("ui.mcp.off")
	color := tk.TextQuaternary
	if on {
		label = a.tr("ui.mcp.on", a.mcp.url)
		color = tk.Success
	}
	ui.Row(c).Height(32).Padding(0, 4, 0, 10).Gap(6).AlignItems(ui.Center).
		Radius(tk.BorderRadiusSM).Children(func() {
		ui.Box(c).Size(8, 8).Radius(4).Background(color).Label(label).Tooltip(label).Shrink(0)
		ui.Text(c, "MCP").FontSize(12).FontWeight(500).TextColor(tk.TextSecondary).Tooltip(label).SingleLine()
		copyLabel := a.tr("ui.mcp.copy")
		cp := ui.ButtonBase(c).Label(copyLabel).Tooltip(copyLabel).Size(26, 26).Center().Shrink(0).
			Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).TextColor(tk.TextTertiary)
		if !on {
			cp.TextColor(tk.TextQuaternary).Cursor(ui.CursorDefault).Disabled(true)
		} else if cp.Hovered() {
			cp.Background(tk.FillTertiary).TextColor(tk.Text)
		}
		cp.Children(func() { ui.Icon(c, lucide.Copy()).FontSize(13) })
		if on && cp.Clicked() {
			if err := mygo.Clipboard.Write(transfer.TextData(a.mcp.url)); err != nil {
				a.setNoticeErr(err.Error())
				return
			}
			a.setNoticeOKKey("notice.mcpCopied")
		}
	})
}

// clickableCard is a selection card that still exposes its inner controls to
// assistive technology. A plain button is a leaf in the UIA tree and would hide
// the Switch / reload / rename buttons inside it, so the card is a labelled,
// focusable group that also takes presses (pointer, Enter/Space and UIA Press).
func clickableCard(c *ui.Context, tk *theme.Tokens, label string, active bool, onClick func()) ui.Element {
	card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined})
	card.Role(ui.RoleGroup).Label(label).Focusable().Cursor(ui.CursorPointer).OnClick(onClick)
	if active {
		// A thick left accent reads as "selected"; the previous flat tint read as
		// "disabled" in the light theme.
		card.BorderWidth(1, 1, 1, 3).BorderColor(tk.Primary).Background(tk.PrimaryFillTertiary)
	} else if card.Hovered() {
		card.Border(1, tk.Border)
	}
	return card
}

func (a *app) helpButton(c *ui.Context, tk *theme.Tokens, id, key string) bool {
	if a.helpOpen == nil {
		a.helpOpen = map[string]bool{}
	}
	button := ui.ButtonBase(c).Label(a.tr("ui.help")).Tooltip(a.tr("ui.help")).Size(28, 28).Center().
		Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer).TextColor(tk.TextTertiary)
	if button.Hovered() {
		button.TextColor(tk.Primary).Background(tk.FillTertiary)
	}
	button.Children(func() { ui.Icon(c, lucide.CircleHelp()).FontSize(15) })
	if button.Clicked() {
		a.helpOpen[id] = !a.helpOpen[id]
	}
	return a.helpOpen[id]
}

func (a *app) helpText(c *ui.Context, tk *theme.Tokens, id, key string) {
	if a.helpOpen[id] {
		ui.Text(c, a.tr(key)).FontSize(11).TextColor(tk.TextTertiary).Wrap()
	}
}

func (a *app) fieldLabel(c *ui.Context, tk *theme.Tokens, s string) {
	ui.Text(c, s).FontSize(13).FontWeight(500).TextColor(tk.TextSecondary)
}

func (a *app) statusLabel(s string) string {
	switch s {
	case "starting":
		return a.tr("status.starting")
	case "running":
		return a.tr("status.running")
	case "stopping":
		return a.tr("status.stopping")
	case "cleanup-error":
		return a.tr("status.cleanupError")
	default:
		return a.tr("status.idle")
	}
}

func statusColor(s string) display.TagColor {
	switch s {
	case "running":
		return display.TagSuccess
	case "starting":
		return display.TagProcessing
	case "stopping":
		return display.TagWarning
	case "cleanup-error":
		return display.TagError
	default:
		return ""
	}
}

func (a *app) pageStatusLabel(s string) string {
	switch s {
	case "loading":
		return a.tr("page.loading")
	case "ready":
		return a.tr("page.ready")
	case "error":
		return a.tr("page.error")
	case "closed":
		return a.tr("page.closed")
	case "paused":
		return a.tr("page.paused")
	default:
		return s
	}
}

func pageStatusColor(s string) display.TagColor {
	switch s {
	case "ready":
		return display.TagSuccess
	case "loading":
		return display.TagProcessing
	case "paused":
		return display.TagWarning
	case "error":
		return display.TagError
	case "closed":
		return display.TagGray
	default:
		return ""
	}
}

// syncErrorReason renders a replay failure code as a human sentence; the raw
// code stays visible alongside it for diagnosis.
func syncErrorReason(code, lang string) string {
	key := "syncerr." + code
	if s := trLang(lang, key); s != key {
		return s
	}
	return trLang(lang, "syncerr.REPLAY_FAILED")
}

// navErrorReason renders a page load-failure label as a human sentence. A page
// whose offline simulation is active always gets the simulation explanation
// instead of telling the user to check a network that is intentionally off.
// Unknown labels fall back to a generic message that still names the failure.
func navErrorReason(name, lang string, simulatedOffline bool) string {
	if simulatedOffline {
		return trLang(lang, "naverr.simulatedOffline")
	}
	key := "naverr." + name
	if s := trLang(lang, key); s != key {
		return s
	}
	return trLang(lang, "naverr.generic", name)
}
