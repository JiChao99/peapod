package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

const maxMCPLogEntries = 40

type mcpLogEntry struct {
	At      time.Time `json:"at"`
	Tool    string    `json:"tool"`
	Summary string    `json:"summary"`
	OK      bool      `json:"ok"`
}

// recordMCPCall appends a bounded audit line for an MCP tool invocation. The
// panel shows these so a human can see what an agent changed and take over.
func (a *app) recordMCPCall(tool, summary string, ok bool) {
	a.mu.Lock()
	entry := mcpLogEntry{At: time.Now(), Tool: tool, Summary: truncateRunes(strings.TrimSpace(summary), 160), OK: ok}
	a.mcpLog = append(a.mcpLog, entry)
	if len(a.mcpLog) > maxMCPLogEntries {
		a.mcpLog = append([]mcpLogEntry(nil), a.mcpLog[len(a.mcpLog)-maxMCPLogEntries:]...)
	}
	a.mu.Unlock()
	a.invalidate()
}

func (a *app) mcpPageLabel(id string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if id == "" {
		id = a.primaryID
	}
	if p := a.pages[id]; p != nil {
		return fmt.Sprintf("%s (%s)", p.name, p.id)
	}
	if id == "" {
		return "primary"
	}
	return id
}

func (a *app) mcpLogSnapshot() []mcpLogEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]mcpLogEntry, len(a.mcpLog))
	copy(out, a.mcpLog)
	return out
}

func (a *app) renderMCPLog(c *ui.Context, tk *theme.Tokens) {
	entries := a.mcpLogSnapshot()
	if len(entries) == 0 {
		return
	}
	show := entries
	if !a.mcpLogOpen && len(show) > 3 {
		show = show[len(show)-3:]
	}
	ui.Column(c).Gap(6).Padding(10, 12).Radius(tk.BorderRadiusLG).AlignItems(ui.Stretch).
		Background(tk.BgContainerSecondary).Border(1, tk.BorderSecondary).Children(func() {
		hdr := ui.ButtonBase(c).Label(a.tr("ui.mcp.log")).AlignSelf(ui.Stretch).Gap(6).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).TextColor(tk.TextSecondary)
		hdr.Children(func() {
			ui.Icon(c, lucide.Bot()).FontSize(14).TextColor(tk.Primary)
			ui.Text(c, a.tr("ui.mcp.logCount", len(entries))).FontSize(12).Bold().Grow(1)
			icon := lucide.ChevronDown()
			if a.mcpLogOpen {
				icon = lucide.ChevronUp()
			}
			ui.Icon(c, icon).FontSize(13)
		})
		if hdr.Clicked() {
			a.mcpLogOpen = !a.mcpLogOpen
		}
		for i := len(show) - 1; i >= 0; i-- {
			e := show[i]
			color := display.TagSuccess
			if !e.OK {
				color = display.TagError
			}
			ui.Row(c).Key(fmt.Sprintf("mcp-log-%d-%d", e.At.UnixNano(), i)).Gap(6).AlignItems(ui.Start).Children(func() {
				display.Tag(c, e.Tool, display.TagProps{Color: color, Size: theme.Small, Round: true})
				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					ui.Text(c, e.Summary).FontSize(11).TextColor(tk.Text).Wrap()
					ui.Text(c, e.At.Local().Format("15:04:05")).FontSize(10).TextColor(tk.TextTertiary)
				})
			})
		}
	})
}
