package main

import (
	"time"

	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

const (
	settingsNavWidth   = 236
	settingsNavCompact = 64
	settingsContentMax = 760
)

// settingsNavWidthFor folds the settings rail into an icon-only rail when the
// effective window is narrow (for example 1000 DIP at 150% UI zoom), giving
// the content column room to breathe instead of squeezing every row.
func settingsNavWidthFor(winW float32) float32 {
	if winW < 860 {
		return settingsNavCompact
	}
	return settingsNavWidth
}

func settingsContentWidth(winW float32) float32 {
	navW := settingsNavWidthFor(winW)
	return min(float32(settingsContentMax), max(float32(300), winW-navW-72))
}

type settingsSectionDef struct {
	icon  *ui.SVG
	title string
	desc  string
}

func (a *app) settingsSections() []settingsSectionDef {
	return []settingsSectionDef{
		{lucide.Palette(), a.tr("ui.settings.appearance"), a.tr("ui.settings.appearanceDesc")},
		{lucide.PanelsTopLeft(), a.tr("ui.settings.workspace"), a.tr("ui.settings.workspaceDesc")},
		{lucide.ListTodo(), a.tr("ui.settings.defaults"), a.tr("ui.settings.defaultsHint")},
		{lucide.ShieldCheck(), a.tr("ui.settings.mcp"), a.tr("ui.settings.mcpDesc")},
		{lucide.RefreshCw(), a.tr("ui.settings.updates"), a.tr("ui.settings.updatesDesc")},
	}
}

// renderSettings paints settings as a full in-window page below the shared
// title bar instead of a modal: a stable navigation rail on the left, one
// focused section at a time on the right, and a pinned action bar. The page
// covers the workspace while leaving it built underneath, so a running task's
// pages and captures are never disturbed. Appearance choices preview live.
func (a *app) renderSettings(c *ui.Context, tk *theme.Tokens) {
	if !a.settingsOpen {
		return
	}
	winW, winH := c.Size()
	barH := c.TitleBar().Height
	sections := a.settingsSections()
	if a.settingsSection < 0 || a.settingsSection >= len(sections) {
		a.settingsSection = 0
	}
	navW := settingsNavWidthFor(winW)
	compact := navW == settingsNavCompact
	ui.Overlay(c, func() {
		page := ui.Row(c).Absolute().Left(0).Top(barH).Width(winW).Height(max(winH-barH, 1)).
			Background(tk.BgLayout).AlignItems(ui.Stretch)
		// Take focus from a guest page and handle Esc locally too, so returning
		// to the workspace works even if the window-level shortcut is bypassed.
		page.TabStop(false).AutoFocus()
		if page.OverlayShortcut(0, ui.KeyEscape) {
			a.cancelSettings()
			a.invalidate()
			return
		}
		page.Children(func() {
			a.settingsNav(c, tk, sections, compact, navW)
			a.settingsPane(c, tk, sections[a.settingsSection], winW)
		})
	})
}

// settingsNav is the quiet left rail: five destinations, a contextual save
// hint and the version, sitting on the same container tone as the workspace
// panel. At narrow widths it collapses to an icon rail with tooltips so the
// content column keeps a comfortable measure.
func (a *app) settingsNav(c *ui.Context, tk *theme.Tokens, sections []settingsSectionDef, compact bool, navW float32) {
	root := ui.Column(c).Width(navW).Shrink(0).AlignSelf(ui.Stretch).
		Background(tk.BgContainer).BorderWidth(0, 1, 0, 0).BorderColor(tk.BorderSecondary)
	if compact {
		root.Children(func() {
			ui.Column(c).Grow(1).Padding(10, 8).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Height(34).Center().Tooltip(a.tr("ui.settings.navTitle")).Children(func() {
					ui.Icon(c, lucide.Settings2()).FontSize(16).TextColor(tk.TextTertiary)
				})
				for i, sec := range sections {
					idx := i
					sec := sec
					active := a.settingsSection == idx
					item := ui.ButtonBase(c).Label(sec.title).Tooltip(sec.title).Role(ui.RoleTab).AccessSelected(active).
						Size(44, 44).Center().Radius(tk.BorderRadius).Cursor(ui.CursorPointer)
					if active {
						item.Background(tk.PrimaryFillTertiary).TextColor(tk.Primary)
					} else if item.Hovered() {
						item.Background(tk.FillTertiary).TextColor(tk.Text)
					} else {
						item.TextColor(tk.TextSecondary)
					}
					item.Children(func() { ui.Icon(c, sec.icon).FontSize(17) })
					if item.Clicked() {
						a.settingsSection = idx
						a.settingsScroll = ui.ScrollState{}
						a.invalidate()
					}
				}
			})
		})
		return
	}
	root.Children(func() {
		ui.Column(c).Grow(1).Padding(22, 12, 12, 12).Gap(4).AlignItems(ui.Stretch).Children(func() {
			ui.Text(c, a.tr("ui.settings.navTitle")).FontSize(11).FontWeight(600).TextColor(tk.TextTertiary).
				Padding(0, 10, 8, 10).LetterSpacing(0.4)
			for i, sec := range sections {
				idx := i
				sec := sec
				active := a.settingsSection == idx
				item := ui.ButtonBase(c).Label(sec.title).Role(ui.RoleTab).AccessSelected(active).
					AlignSelf(ui.Stretch).Height(40).PaddingX(10).Gap(10).AlignItems(ui.Center).
					Radius(tk.BorderRadius).Cursor(ui.CursorPointer)
				if active {
					item.Background(tk.PrimaryFillTertiary).TextColor(tk.Primary)
				} else if item.Hovered() {
					item.Background(tk.FillTertiary).TextColor(tk.Text)
				} else {
					item.TextColor(tk.TextSecondary)
				}
				item.Children(func() {
					iconColor := tk.TextSecondary
					if active {
						iconColor = tk.Primary
					}
					ui.Icon(c, sec.icon).FontSize(16).TextColor(iconColor).Shrink(0)
					weight := 500
					if active {
						weight = 600
					}
					ui.Text(c, sec.title).FontSize(13).FontWeight(weight).
						Grow(1).MinWidth(0).SingleLine()
				})
				if item.Clicked() {
					a.settingsSection = idx
					a.settingsScroll = ui.ScrollState{}
					a.invalidate()
				}
			}
		})
		hint := a.tr("ui.settings.livePreview")
		if a.settingsSection != 0 {
			hint = a.tr("ui.settings.saveHint")
		}
		ui.Column(c).Padding(20, 20, 18, 20).Gap(6).AlignItems(ui.Start).
			BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
			ui.Row(c).Gap(7).AlignItems(ui.Start).Children(func() {
				ui.Row(c).Height(16).AlignItems(ui.Center).Shrink(0).Children(func() {
					ui.Icon(c, lucide.Info()).FontSize(13).TextColor(tk.TextTertiary)
				})
				ui.Text(c, hint).FontSize(11).TextColor(tk.TextTertiary).Wrap().Grow(1).MinWidth(0)
			})
			ui.Text(c, "Peapod v"+appVersion).FontSize(11).TextColor(tk.TextQuaternary)
		})
	})
}

// settingsPane is the right-hand area: section heading, scrolling content and
// a pinned action bar, all aligned on one readable column.
func (a *app) settingsPane(c *ui.Context, tk *theme.Tokens, section settingsSectionDef, winW float32) {
	contentW := settingsContentWidth(winW)
	pane := ui.Column(c).Grow(1).MinWidth(0).AlignSelf(ui.Stretch).Background(tk.BgLayout).
		Role(ui.RoleTabPanel).Label(section.title)
	pane.Children(func() {
		ui.Column(c).AlignItems(ui.Center).Padding(28, 0, 14, 0).Children(func() {
			ui.Column(c).Width(contentW).Gap(6).AlignItems(ui.Stretch).Children(func() {
				ui.Text(c, section.title).FontSize(24).Bold().TextColor(tk.TextHeading).SingleLine()
				ui.Text(c, section.desc).FontSize(13).TextColor(tk.TextTertiary).Wrap()
			})
		})
		layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true, State: &a.settingsScroll}, func() {
			ui.Column(c).AlignItems(ui.Center).Padding(6, 0, 24, 0).Children(func() {
				ui.Column(c).Width(contentW).Gap(14).AlignItems(ui.Stretch).Children(func() {
					switch a.settingsSection {
					case 0:
						a.settingsAppearanceSection(c, tk)
					case 1:
						a.settingsWorkspaceSection(c, tk)
					case 2:
						a.settingsDefaultsSection(c, tk)
					case 3:
						a.settingsMCPSection(c, tk)
					default:
						a.settingsUpdatesSection(c, tk)
					}
				})
			})
		}).Grow(1)
		if a.settingsErr != "" {
			ui.Column(c).AlignItems(ui.Center).Padding(0, 0, 10, 0).Children(func() {
				ui.Column(c).Width(contentW).Children(func() {
					feedback.Alert(c, a.settingsErr, feedback.AlertProps{
						Type:       feedback.Error,
						Variant:    feedback.Outlined,
						Selectable: true,
					})
				})
			})
		}
		a.settingsFooter(c, tk, contentW)
	})
}

// settingsFooter pins Reset, Cancel and Save under the content column so the
// primary action is always in reach, however long the section scrolls.
func (a *app) settingsFooter(c *ui.Context, tk *theme.Tokens, contentW float32) {
	dirty := a.settingsDirty()
	ui.Column(c).AlignSelf(ui.Stretch).AlignItems(ui.Center).Background(tk.BgContainer).
		BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
		ui.Row(c).Width(contentW).Padding(14, 0).Gap(8).AlignItems(ui.Center).Children(func() {
			reset := action.Button(c, a.tr("ui.settings.reset"), action.ButtonProps{Variant: action.Default})
			reset.Disabled(!dirty)
			if reset.Clicked() {
				a.resetSettingsDraft()
				a.invalidate()
			}
			ui.Row(c).Grow(1)
			// Keep the unsaved marker beside the buttons it explains (Cancel /
			// Save), not next to Reset where it read like Reset's helper text.
			if dirty && contentW >= 500 {
				ui.Row(c).Gap(6).AlignItems(ui.Center).PaddingEnd(4).Children(func() {
					ui.Box(c).Size(6, 6).Radius(3).Background(tk.Warning)
					ui.Text(c, a.tr("ui.settings.unsaved")).FontSize(12).TextColor(tk.TextTertiary).SingleLine()
				})
			}
			cancelLabel := a.tr("ui.cancel")
			if !dirty {
				cancelLabel = a.tr("ui.settings.close")
			}
			if action.Button(c, cancelLabel, action.ButtonProps{}).Clicked() {
				a.cancelSettings()
				a.invalidate()
			}
			save := action.Button(c, a.tr("ui.settings.save"), action.ButtonProps{Variant: action.Primary})
			save.Disabled(!dirty)
			if save.Clicked() {
				a.saveSettings()
				a.invalidate()
			}
		})
	})
}

// settingsCard is one grouped surface inside a section.
func settingsCard(c *ui.Context, tk *theme.Tokens, body func()) {
	ui.Column(c).AlignSelf(ui.Stretch).Radius(tk.BorderRadiusLG).Background(tk.BgContainer).
		Border(1, tk.BorderSecondary).Children(body)
}

func settingsDivider(c *ui.Context, tk *theme.Tokens) {
	ui.Box(c).Height(1).AlignSelf(ui.Stretch).Background(tk.BorderSecondary)
}

// settingsRow puts a setting's label and explanation on the left and its
// control on the right, the standard row shape for compact controls.
func settingsRow(c *ui.Context, tk *theme.Tokens, title, desc string, control func()) {
	ui.Row(c).AlignSelf(ui.Stretch).Gap(24).AlignItems(ui.Center).Padding(14, 16).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, title).FontSize(14).FontWeight(500).TextColor(tk.TextHeading).Wrap()
			if desc != "" {
				ui.Text(c, desc).FontSize(12).TextColor(tk.TextTertiary).Wrap()
			}
		})
		if control != nil {
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Children(control)
		}
	})
}

// settingsBlock is a full-width row for controls that need the card's width,
// such as theme tiles or a multi-line allowlist.
func settingsBlock(c *ui.Context, tk *theme.Tokens, title, desc string, body func()) {
	ui.Column(c).AlignSelf(ui.Stretch).Padding(14, 16).Gap(4).Children(func() {
		ui.Text(c, title).FontSize(14).FontWeight(500).TextColor(tk.TextHeading).Wrap()
		if desc != "" {
			ui.Text(c, desc).FontSize(12).TextColor(tk.TextTertiary).Wrap()
		}
		if body != nil {
			ui.Column(c).AlignSelf(ui.Stretch).Padding(10, 0, 0, 0).Children(body)
		}
	})
}

func settingsSwitchRow(c *ui.Context, tk *theme.Tokens, title, desc string, value *bool) {
	settingsRow(c, tk, title, desc, func() {
		choice.Switch(c, value, choice.SwitchProps{}).Label(title).Tooltip(title)
	})
}

// settingsAppearanceSection: language, theme tiles and zoom, all previewed
// live so switching language or theme shows the result across the whole app
// before Save is pressed.
func (a *app) settingsAppearanceSection(c *ui.Context, tk *theme.Tokens) {
	settingsCard(c, tk, func() {
		settingsRow(c, tk, a.tr("ui.language"), a.tr("ui.settings.languageHint"), func() {
			field.Select(c, &a.settingsDraft.Lang, field.SelectProps{
				Options: languageSelectOptions(),
				Variant: field.InputOutlined,
			}).Label(a.tr("ui.language")).Width(200)
		})
		settingsDivider(c, tk)
		settingsBlock(c, tk, a.tr("ui.theme"), a.tr("ui.settings.themeHint"), func() {
			a.settingsThemeTiles(c, tk)
		})
		settingsDivider(c, tk)
		settingsRow(c, tk, a.tr("ui.scale"), a.tr("ui.settings.scaleHint"), func() {
			scale := 0
			switch a.settingsDraft.Scale {
			case "125":
				scale = 1
			case "150":
				scale = 2
			}
			a.settingsScaleSeg = scale
			action.Segmented(c, &a.settingsScaleSeg, []string{"100%", "125%", "150%"}, action.SegmentedProps{
				Variant: action.SegmentedFilled, Size: theme.Middle,
			}).Label(a.tr("ui.scale"))
			switch a.settingsScaleSeg {
			case 0:
				a.settingsDraft.Scale = "100"
			case 1:
				a.settingsDraft.Scale = "125"
			case 2:
				a.settingsDraft.Scale = "150"
			}
		})
	})
}

// settingsThemeTiles are three miniature window previews (light, dark, follow
// system). A picture of the result makes the choice immediate, while the
// primary border and check mark keep the selected state unmistakable. On
// narrow layouts (high zoom at the minimum window size) the tiles share the
// available width and drop the decorative icon and check so labels stay legible.
func (a *app) settingsThemeTiles(c *ui.Context, tk *theme.Tokens) {
	winW, _ := c.Size()
	contentW := settingsContentWidth(winW)
	innerW := contentW - 32
	compact := innerW < 470 // 3×150 plus two 10 DIP gaps need 470 DIP
	tileW := float32(150)
	if compact {
		tileW = (innerW - 20) / 3
	}
	options := []struct {
		value string
		label string
		icon  *ui.SVG
	}{
		{"system", a.tr("ui.theme.system"), lucide.SunMoon()},
		{"light", a.tr("ui.theme.light"), lucide.Sun()},
		{"dark", a.tr("ui.theme.dark"), lucide.Moon()},
	}
	ui.Row(c).Gap(10).AlignItems(ui.Stretch).Role(ui.RoleRadioGroup).Label(a.tr("ui.theme")).Children(func() {
		for _, opt := range options {
			opt := opt
			active := a.settingsDraft.Theme == opt.value
			tile := ui.ButtonBase(c).Column().Label(opt.label).Role(ui.RoleRadio).AccessSelected(active).
				Width(tileW).Height(104).Padding(8).Gap(8).
				AlignItems(ui.Stretch).Justify(ui.Start).Radius(tk.BorderRadiusLG).Cursor(ui.CursorPointer).
				Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).
				Transition(ui.ElementTransition{Duration: 140 * time.Millisecond, Colors: true})
			if active {
				tile.Border(2, tk.Primary).Background(tk.PrimaryFillTertiary)
			} else if tile.Hovered() {
				tile.BorderColor(tk.Border)
			}
			tile.Children(func() {
				preview := ui.Row(c).Height(56).AlignSelf(ui.Stretch).Clip().Radius(6).
					Border(1, tk.BorderSecondary)
				preview.Children(func() {
					switch opt.value {
					case "light":
						themeMiniPreview(c, false)
					case "dark":
						themeMiniPreview(c, true)
					default:
						themeMiniPreview(c, false)
						themeMiniPreview(c, true)
					}
					// Compact tiles hide the label-row check, so the selected one
					// carries a small check badge on its preview instead.
					if compact && active {
						ui.Box(c).Absolute().Top(4).Right(4).Size(16, 16).Center().Radius(8).
							Background(tk.Primary).ZIndex(2).Children(func() {
							ui.Icon(c, lucide.Check()).FontSize(11).TextColor(tk.PrimaryForeground)
						})
					}
				})
				labelRow := ui.Row(c).AlignSelf(ui.Stretch).Gap(6).AlignItems(ui.Center)
				if compact {
					labelRow.Justify(ui.Center)
				}
				labelRow.Children(func() {
					if compact {
						ui.Text(c, opt.label).FontSize(12).FontWeight(500).TextColor(tk.Text).SingleLine()
						return
					}
					iconColor := tk.TextSecondary
					if active {
						iconColor = tk.Primary
					}
					ui.Icon(c, opt.icon).FontSize(13).TextColor(iconColor).Shrink(0)
					weight := 500
					if active {
						weight = 600
					}
					ui.Text(c, opt.label).FontSize(12).FontWeight(weight).
						TextColor(tk.Text).Grow(1).MinWidth(0).SingleLine()
					// Every tile keeps a 16 DIP check slot so labels align; only
					// the selected tile fills it.
					checkBg := ui.Transparent
					if active {
						checkBg = tk.Primary
					}
					ui.Box(c).Size(16, 16).Center().Radius(8).Shrink(0).Background(checkBg).Children(func() {
						if active {
							ui.Icon(c, lucide.Check()).FontSize(11).TextColor(tk.PrimaryForeground)
						}
					})
				})
			})
			if tile.Clicked() {
				a.settingsDraft.Theme = opt.value
				a.invalidate()
			}
		}
	})
}

// themeMiniPreview paints a tiny stylized window in light or dark colors for
// the theme tiles. Two of them side by side read as "follow system".
func themeMiniPreview(c *ui.Context, dark bool) {
	bg := ui.RGBA(244, 245, 247, 1)
	top := ui.RGBA(255, 255, 255, 1)
	side := ui.RGBA(233, 236, 240, 1)
	bar := ui.RGBA(202, 207, 215, 1)
	barSoft := ui.RGBA(222, 225, 231, 1)
	accent := ui.RGBA(44, 154, 72, 1)
	if dark {
		bg = ui.RGBA(21, 22, 25, 1)
		top = ui.RGBA(38, 39, 44, 1)
		side = ui.RGBA(31, 32, 36, 1)
		bar = ui.RGBA(86, 89, 98, 1)
		barSoft = ui.RGBA(62, 64, 72, 1)
		accent = ui.RGBA(84, 196, 112, 1)
	}
	ui.Column(c).Grow(1).Basis(0).Height(56).Background(bg).Children(func() {
		ui.Row(c).Height(13).Background(top).AlignItems(ui.Center).PaddingX(5).Gap(4).Children(func() {
			ui.Box(c).Size(4, 4).Radius(2).Background(accent).Shrink(0)
			ui.Box(c).Width(18).Height(4).Radius(2).Background(bar)
		})
		ui.Row(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).Width(21).Background(side).Padding(6, 5).Gap(4).Children(func() {
				ui.Box(c).Height(3).AlignSelf(ui.Stretch).Radius(2).Background(bar)
				ui.Box(c).Height(3).WidthPercent(55).Radius(2).Background(barSoft)
			})
			ui.Column(c).Grow(1).Basis(0).Padding(8, 7, 6, 7).Gap(4).Children(func() {
				ui.Box(c).Height(5).WidthPercent(68).Radius(2).Background(bar)
				ui.Box(c).Height(4).AlignSelf(ui.Stretch).Radius(2).Background(barSoft)
				ui.Row(c).AlignSelf(ui.Stretch).Gap(4).Children(func() {
					ui.Box(c).WidthPercent(42).Height(9).Radius(3).Background(accent)
					ui.Box(c).WidthPercent(26).Height(9).Radius(3).Background(barSoft)
				})
			})
		})
	})
}

// settingsWorkspaceSection collects the side-panel behavior that shapes how
// the workspace feels during a run.
func (a *app) settingsWorkspaceSection(c *ui.Context, tk *theme.Tokens) {
	settingsCard(c, tk, func() {
		settingsSwitchRow(c, tk, a.tr("ui.settings.autoCollapse"), a.tr("ui.settings.autoCollapseHint"),
			&a.settingsDraft.AutoCollapseSidebar)
		settingsDivider(c, tk)
		settingsRow(c, tk, a.tr("ui.settings.sidebarShortcut"), a.tr("ui.settings.sidebarShortcutHint"), func() {
			settingsKeycaps(c, tk, primaryModifier(), "B")
		})
	})
	ui.Row(c).Gap(8).AlignItems(ui.Start).Padding(2, 4).Children(func() {
		ui.Row(c).Height(18).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Icon(c, lucide.PanelLeft()).FontSize(14).TextColor(tk.TextTertiary)
		})
		ui.Text(c, a.tr("ui.settings.sidebarTip")).FontSize(12).TextColor(tk.TextTertiary).Grow(1).MinWidth(0).Wrap()
	})
}

func settingsKeycaps(c *ui.Context, tk *theme.Tokens, keys ...string) {
	ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
		for _, k := range keys {
			ui.Box(c).Height(26).PaddingX(8).Center().Radius(tk.BorderRadiusSM).
				Background(tk.BgContainer).Border(1, tk.Border).Children(func() {
				ui.Text(c, k).FontSize(11).FontWeight(500).TextColor(tk.TextSecondary).SingleLine()
			})
		}
	})
}

// settingsDefaultsSection holds the defaults seeded into new tasks. The note
// in the section header already explains the idle-vs-running rule.
func (a *app) settingsDefaultsSection(c *ui.Context, tk *theme.Tokens) {
	settingsCard(c, tk, func() {
		settingsRow(c, tk, a.tr("ui.viewMode"), a.tr("ui.settings.defaultViewModeHint"), func() {
			field.Select(c, &a.settingsDraft.DefaultViewMode, field.SelectProps{
				Options: []field.SelectOption{
					{Value: "desktop", Label: a.tr("ui.viewMode.desktop"), Icon: lucide.Monitor()},
					{Value: "mobile", Label: a.tr("ui.viewMode.mobile"), Icon: lucide.Smartphone()},
					{Value: "free", Label: a.tr("ui.viewMode.free"), Icon: lucide.LayoutGrid()},
				},
				Variant: field.InputOutlined,
			}).Label(a.tr("ui.viewMode")).Width(230)
		})
		settingsDivider(c, tk)
		settingsRow(c, tk, a.tr("ui.syncDelay"), a.tr("ui.settings.syncDelayHint"), func() {
			syncOptions := make([]field.SelectOption, 0, len(syncDelayOptions))
			for _, value := range syncDelayOptions {
				syncOptions = append(syncOptions, field.SelectOption{Value: value, Label: a.tr("ui.syncDelay." + value)})
			}
			field.Select(c, &a.settingsDraft.DefaultSyncDelay, field.SelectProps{
				Options: syncOptions,
				Variant: field.InputOutlined,
			}).Label(a.tr("ui.syncDelay")).Width(220)
		})
	})
	settingsCard(c, tk, func() {
		settingsSwitchRow(c, tk, a.tr("ui.shareStorage"), a.tr("ui.shareStorage.hint"), &a.settingsDraft.DefaultShareStorage)
		settingsDivider(c, tk)
		settingsSwitchRow(c, tk, a.tr("ui.primaryOnly"), a.tr("ui.primaryOnly.hint"), &a.settingsDraft.DefaultPrimaryOnly)
		settingsDivider(c, tk)
		settingsSwitchRow(c, tk, a.tr("ui.record"), a.tr("ui.record.hint"), &a.settingsDraft.DefaultRecord)
	})
}

// settingsMCPSection governs how MCP navigation warnings are reported.
func (a *app) settingsMCPSection(c *ui.Context, tk *theme.Tokens) {
	settingsCard(c, tk, func() {
		settingsSwitchRow(c, tk, a.tr("ui.settings.mcpWarnPrivate"), a.tr("ui.settings.mcpWarnPrivateHint"),
			&a.settingsDraft.MCPWarnPrivate)
		settingsDivider(c, tk)
		settingsBlock(c, tk, a.tr("ui.settings.mcpAllowlist"), a.tr("ui.settings.mcpAllowlistHint"), func() {
			field.TextArea(c, &a.settingsDraft.MCPPrivateAllowlist, field.TextAreaProps{
				Placeholder: a.tr("ui.settings.mcpAllowlistPlaceholder"),
				MinRows:     3,
				MaxRows:     6,
				Variant:     field.InputOutlined,
			}).Label(a.tr("ui.settings.mcpAllowlist")).AlignSelf(ui.Stretch)
		})
	})
}

// settingsUpdatesSection shows the installed version and update preferences.
func (a *app) settingsUpdatesSection(c *ui.Context, tk *theme.Tokens) {
	settingsCard(c, tk, func() {
		settingsRow(c, tk, a.tr("ui.update.current", appVersion), a.tr("ui.settings.versionHint"), func() {
			if action.Button(c, a.tr("ui.update.check"), action.ButtonProps{Variant: action.Default}).Clicked() {
				updater.CheckForUpdates()
			}
		})
		settingsDivider(c, tk)
		settingsSwitchRow(c, tk, a.tr("ui.update.auto"), a.tr("ui.update.privacy"), &a.settingsDraft.AutoUpdate)
	})
}
