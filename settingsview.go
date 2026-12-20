package main

import (
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *app) renderSettings(c *ui.Context, tk *theme.Tokens) {
	if !a.settingsOpen {
		return
	}
	_, winH := c.Size()
	// Leave room inside the modal for its title, padding, the pinned error banner and footer.
	bodyMaxH := max(float32(120), winH-260)
	feedback.Modal(c, &a.settingsOpen, feedback.ModalProps{
		Title:    a.tr("ui.settings"),
		Width:    580,
		NoFooter: true,
	}, func() {
		ui.Column(c).Gap(12).AlignItems(ui.Stretch).Children(func() {
			ui.Scroll(c).MaxHeight(bodyMaxH).Shrink(1).Children(func() {
				ui.Column(c).Gap(12).AlignItems(ui.Stretch).Children(func() {
					settingsCard(c, tk, lucide.Settings2(), a.tr("ui.settings.appearance"), func() {
						settingsLabel(c, tk, a.tr("ui.language"))
						field.Select(c, &a.settingsDraft.Lang, field.SelectProps{
							Options: languageSelectOptions(),
							Variant: field.InputOutlined,
						}).AlignSelf(ui.Stretch)
						settingsLabel(c, tk, a.tr("ui.theme"))
						field.Select(c, &a.settingsDraft.Theme, field.SelectProps{
							Options: []field.SelectOption{
								{Value: "system", Label: a.tr("ui.theme.system"), Icon: lucide.SunMoon()},
								{Value: "light", Label: a.tr("ui.theme.light"), Icon: lucide.Sun()},
								{Value: "dark", Label: a.tr("ui.theme.dark"), Icon: lucide.Moon()},
							},
							Variant: field.InputOutlined,
						}).AlignSelf(ui.Stretch)
						settingsLabel(c, tk, a.tr("ui.scale"))
						field.Select(c, &a.settingsDraft.Scale, field.SelectProps{
							Options: []field.SelectOption{
								{Value: "100", Label: "100%"},
								{Value: "125", Label: "125%"},
								{Value: "150", Label: "150%"},
							},
							Variant: field.InputOutlined,
						}).AlignSelf(ui.Stretch)
					})

					settingsCard(c, tk, lucide.PanelsTopLeft(), a.tr("ui.settings.defaults"), func() {
						ui.Text(c, a.tr("ui.settings.defaultsHint")).FontSize(12).TextColor(tk.TextTertiary).Wrap()
						settingsLabel(c, tk, a.tr("ui.viewMode"))
						field.Select(c, &a.settingsDraft.DefaultViewMode, field.SelectProps{
							Options: []field.SelectOption{
								{Value: "desktop", Label: a.tr("ui.viewMode.desktop"), Icon: lucide.Monitor()},
								{Value: "mobile", Label: a.tr("ui.viewMode.mobile"), Icon: lucide.Smartphone()},
								{Value: "free", Label: a.tr("ui.viewMode.free"), Icon: lucide.PanelsTopLeft()},
							},
							Variant: field.InputOutlined,
						}).AlignSelf(ui.Stretch)
						settingsLabel(c, tk, a.tr("ui.syncDelay"))
						syncOptions := make([]field.SelectOption, 0, len(syncDelayOptions))
						for _, value := range syncDelayOptions {
							syncOptions = append(syncOptions, field.SelectOption{Value: value, Label: a.tr("ui.syncDelay." + value)})
						}
						field.Select(c, &a.settingsDraft.DefaultSyncDelay, field.SelectProps{
							Options: syncOptions,
							Variant: field.InputOutlined,
						}).AlignSelf(ui.Stretch)
						settingsToggle(c, tk, a.tr("ui.shareStorage"), &a.settingsDraft.DefaultShareStorage)
						settingsToggle(c, tk, a.tr("ui.primaryOnly"), &a.settingsDraft.DefaultPrimaryOnly)
						settingsToggle(c, tk, a.tr("ui.record"), &a.settingsDraft.DefaultRecord)
					})

					settingsCard(c, tk, lucide.ShieldCheck(), a.tr("ui.settings.mcp"), func() {
						settingsToggle(c, tk, a.tr("ui.settings.mcpWarnPrivate"), &a.settingsDraft.MCPWarnPrivate)
						settingsLabel(c, tk, a.tr("ui.settings.mcpAllowlist"))
						field.TextArea(c, &a.settingsDraft.MCPPrivateAllowlist, field.TextAreaProps{
							Placeholder: a.tr("ui.settings.mcpAllowlistPlaceholder"),
							MinRows:     2,
							MaxRows:     4,
							Variant:     field.InputOutlined,
						}).AlignSelf(ui.Stretch)
						ui.Text(c, a.tr("ui.settings.mcpAllowlistHint")).FontSize(12).TextColor(tk.TextTertiary).Wrap()
					})

					settingsCard(c, tk, lucide.RefreshCw(), a.tr("ui.settings.updates"), func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c, a.tr("ui.update.current", appVersion)).FontSize(13).TextColor(tk.TextSecondary).Grow(1)
							if action.Button(c, a.tr("ui.update.check"), action.ButtonProps{Variant: action.Default, Size: theme.Small}).Clicked() {
								updater.CheckForUpdates()
							}
						})
						settingsToggle(c, tk, a.tr("ui.update.auto"), &a.settingsDraft.AutoUpdate)
						ui.Text(c, a.tr("ui.update.privacy")).FontSize(12).TextColor(tk.TextTertiary).Wrap()
					})
				})
			})

			if a.settingsErr != "" {
				ui.Scroll(c).MaxHeight(72).Shrink(1).Children(func() {
					feedback.Alert(c, a.settingsErr, feedback.AlertProps{
						Type:       feedback.Error,
						Variant:    feedback.Outlined,
						Selectable: true,
					})
				})
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if action.Button(c, a.tr("ui.settings.reset"), action.ButtonProps{Variant: action.Default}).Clicked() {
					a.settingsDraft = defaultUserSettings()
					a.settingsErr = ""
				}
				ui.Row(c).Grow(1)
				if action.Button(c, a.tr("ui.cancel"), action.ButtonProps{}).Clicked() {
					a.settingsOpen = false
				}
				if action.Button(c, a.tr("ui.settings.save"), action.ButtonProps{Variant: action.Primary}).Clicked() {
					a.saveSettings()
				}
			})
		})
	})
}

func settingsCard(c *ui.Context, tk *theme.Tokens, icon *ui.SVG, title string, body func()) {
	ui.Column(c).Gap(10).Padding(12, 14).Radius(tk.BorderRadiusLG).AlignItems(ui.Stretch).
		Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Children(func() {
		settingsSection(c, tk, icon, title)
		body()
	})
}

func settingsSection(c *ui.Context, tk *theme.Tokens, icon *ui.SVG, title string) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icon).FontSize(16).TextColor(tk.Primary)
		ui.Text(c, title).FontSize(14).Bold().TextColor(tk.TextHeading)
	})
}

func settingsLabel(c *ui.Context, tk *theme.Tokens, label string) {
	ui.Text(c, label).FontSize(12).Bold().TextColor(tk.TextSecondary)
}

func settingsToggle(c *ui.Context, tk *theme.Tokens, label string, value *bool) {
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(13).TextColor(tk.TextSecondary).Grow(1).Wrap()
		choice.Switch(c, value, choice.SwitchProps{}).AlignSelf(ui.Center)
	})
}
