package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestFitCanvasLayoutFitsViewport(t *testing.T) {
	a := newApp()
	a.canvasViewW, a.canvasViewH = 800, 600
	p1 := &pageRecord{id: "p1", resW: 1280, resH: 800}
	p2 := &pageRecord{id: "p2", resW: 1280, resH: 800}
	a.pages = map[string]*pageRecord{"p1": p1, "p2": p2}
	a.order = []string{"p1", "p2"}
	a.mu.Lock()
	a.canvasWidths = map[string]float64{"p1": 400, "p2": 400}
	a.canvasPos = map[string][2]float64{"p1": {0, 0}, "p2": {1200, 300}}
	a.mu.Unlock()
	a.fitCanvasLayout([]*pageRecord{p1, p2})
	a.mu.Lock()
	maxX, maxY := 0.0, 0.0
	for _, p := range []*pageRecord{p1, p2} {
		pos := a.canvasPos[p.id]
		w := float64(a.canvasWidths[p.id])
		h := w * p.resH / p.resW
		maxX = max(maxX, pos[0]+w)
		maxY = max(maxY, pos[1]+h+canvasLabelH)
	}
	a.mu.Unlock()
	if maxX > 801 || maxY > 601 {
		t.Fatalf("fit content = %vx%v, want within 800x600", maxX, maxY)
	}
}

func TestSnapCanvasPositionAlignsEdges(t *testing.T) {
	pos, guides := snapCanvasPosition([2]float64{103, 51}, 200, 120,
		[]canvasSnapRect{{x: 100, y: 0, w: 200, h: 200}}, canvasSnapThreshold)
	if pos != [2]float64{100, 51} {
		t.Fatalf("snapped pos = %v, want [100 51]", pos)
	}
	if len(guides) != 1 || !guides[0].vertical || guides[0].pos != 100 {
		t.Fatalf("guides = %+v, want vertical guide at 100", guides)
	}
	pos, guides = snapCanvasPosition([2]float64{103, 4}, 200, 120,
		[]canvasSnapRect{{x: 100, y: 0, w: 200, h: 200}}, canvasSnapThreshold)
	if pos != [2]float64{100, 0} || len(guides) != 2 {
		t.Fatalf("snapped pos = %v guides=%+v, want [100 0] with 2 guides", pos, guides)
	}
}

func TestRecentTasksPersistDedupeAndRestore(t *testing.T) {
	pinProfileHome(t)
	req := startRequest{
		pages: []resolvedPage{
			{name: "en", url: "https://example.com/en", resW: 1280, resH: 800},
			{name: "ja", url: "https://example.com/ja", resW: 1280, resH: 800},
		},
		viewMode: "free", diagnostics: true,
	}
	rt := recentTaskFromRequest(req)
	a := newApp()
	a.rememberRecentTask(rt)
	if len(a.recents) != 1 || a.recents[0].Title != "en" {
		t.Fatalf("recents = %+v", a.recents)
	}
	// Same page group replaces the old entry instead of duplicating it.
	a.rememberRecentTask(rt)
	if len(a.recents) != 1 {
		t.Fatalf("dedupe failed: %+v", a.recents)
	}
	loaded := loadRecentTasks()
	if len(loaded) != 1 || loaded[0].Profile.ViewMode != "free" || len(loaded[0].Profile.Pages) != 2 {
		t.Fatalf("loaded recents = %+v", loaded)
	}
	b := newApp()
	b.applyRecentTask(loaded[0])
	if len(b.configs) != 2 || b.configs[0].url != "https://example.com/en" || b.viewMode != "free" || !b.diagnostics {
		t.Fatalf("restored form = view %q diagnostics %v configs %+v", b.viewMode, b.diagnostics, b.configs)
	}
}

func TestEvidenceScanMergesKinds(t *testing.T) {
	pinProfileHome(t)
	root := evidenceRoot()
	shotDir := filepath.Join(root, "screenshots", "batch_20260101-120000")
	if err := os.MkdirAll(shotDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shotDir, "a.png"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	recDir := writeSession(t, filepath.Join(root, "recordings"), "recording_20260102-120000", time.Date(2026, 1, 2, 12, 0, 0, 0, time.Local), true)
	verDir := filepath.Join(root, "verifications", "verification_20260103-120000-abc")
	if err := os.MkdirAll(verDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rep, _ := json.Marshal(verificationReport{Status: "pass", EndedAt: time.Date(2026, 1, 3, 12, 0, 0, 0, time.UTC).Format(time.RFC3339Nano), Pages: []verificationPageResult{{PageID: "p1"}}})
	if err := os.WriteFile(filepath.Join(verDir, "verification.json"), rep, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(verDir, verificationHTMLName), []byte("<html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	items := scanEvidence("en")
	kinds := map[string]bool{}
	for _, item := range items {
		kinds[item.Kind] = true
		if item.Kind == "verification" && (item.IsDir || filepath.Base(item.Path) != verificationHTMLName) {
			t.Fatalf("verification item should open report.html: %+v", item)
		}
	}
	for _, k := range []string{"screenshot", "recording", "verification"} {
		if !kinds[k] {
			t.Fatalf("evidence missing %q in %+v (rec=%s)", k, items, recDir)
		}
	}
}

func TestFlowTimelineRecordsStepsAndSnapshots(t *testing.T) {
	a := runningFixture(t)
	op := operation{Type: "click", Anchor: anchor{Type: "id", Selector: "#go"}}
	a.mu.Lock()
	a.recordOpLocked(op, "guest")
	a.recordFlowNavigationLocked("https://a.com/next")
	a.mu.Unlock()
	steps := a.flowStepsSnapshot()
	if len(steps) != 2 {
		t.Fatalf("flow steps = %d, want 2", len(steps))
	}
	if steps[0].Op.Type != "click" || len(steps[0].Pages) != 2 || steps[0].Pages[0].Name != "Primary" {
		t.Fatalf("click step = %+v", steps[0])
	}
	if steps[1].Op.Type != "navigate" || steps[1].URL != "https://a.com/next" {
		t.Fatalf("navigation step = %+v", steps[1])
	}
	if got := flowStepLabel(steps[1], "en"); got == "" || got == steps[1].URL {
		t.Fatalf("navigation label = %q", got)
	}
}

func TestMCPActivityLog(t *testing.T) {
	a := newApp()
	cs := connectMCP(t, a)
	if _, err := cs.CallTool(context.Background(), &sdk.CallToolParams{
		Name:      "peapod_navigate",
		Arguments: map[string]any{"url": "https://example.com"},
	}); err != nil {
		t.Fatalf("call navigate: %v", err)
	}
	entries := a.mcpLogSnapshot()
	if len(entries) != 1 || entries[0].Tool != "peapod_navigate" || entries[0].OK {
		t.Fatalf("mcp log = %+v", entries)
	}
	for i := 0; i < maxMCPLogEntries+5; i++ {
		a.recordMCPCall("test", "x", true)
	}
	if got := len(a.mcpLogSnapshot()); got != maxMCPLogEntries {
		t.Fatalf("mcp log length = %d, want bounded %d", got, maxMCPLogEntries)
	}
}

func TestCleanupPreservesCanvasLayoutBeforeClosingPages(t *testing.T) {
	a := newApp()
	p1 := &pageRecord{id: "p1", status: "ready", queue: newOpQueue(0)}
	p2 := &pageRecord{id: "p2", status: "ready", queue: newOpQueue(0)}
	a.mu.Lock()
	a.status = "running"
	a.taskID = "task-1"
	a.order = []string{"p1", "p2"}
	a.pages = map[string]*pageRecord{"p1": p1, "p2": p2}
	a.canvasWidths = map[string]float64{"p1": 480, "p2": 390}
	a.canvasPos = map[string][2]float64{"p1": {12, 34}, "p2": {500, 60}}
	a.mu.Unlock()
	a.cleanup([]*pageRecord{p1, p2}, "zh")
	a.mu.Lock()
	layout := append([]profileCanvasLayout(nil), a.lastCanvasLayout...)
	a.mu.Unlock()
	if len(layout) != 2 || layout[0].Width != 480 || layout[0].X != 12 || layout[1].Y != 60 {
		t.Fatalf("canvas layout lost on cleanup: %+v", layout)
	}
}

func TestPendingCanvasLayoutClearedOnMismatchOrPartial(t *testing.T) {
	a := newApp()
	a.pendingCanvasLayout = []profileCanvasLayout{{Width: 500, X: 10, Y: 20}}
	p1 := &pageRecord{id: "p1", resW: 1280, resH: 800}
	a.mu.Lock()
	a.ensureCanvasLayoutLocked([]*pageRecord{p1})
	if a.pendingCanvasLayout != nil {
		t.Fatal("stale pending layout must be cleared on page-count mismatch")
	}
	a.mu.Unlock()
	a.pendingCanvasLayout = []profileCanvasLayout{{Width: 500, X: 10, Y: 20}, {}}
	p2 := &pageRecord{id: "p2", resW: 1280, resH: 800}
	p3 := &pageRecord{id: "p3", resW: 1280, resH: 800}
	a.mu.Lock()
	a.ensureCanvasLayoutLocked([]*pageRecord{p2, p3})
	pos2, pos3 := a.canvasPos["p2"], a.canvasPos["p3"]
	a.mu.Unlock()
	if pos2 == pos3 {
		t.Fatalf("partial canvas layout stacked pages: %v / %v", pos2, pos3)
	}
}
