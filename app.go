package main

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const mobileUA = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1"

// countdownGrace is the cancel window between Start and page creation.
const countdownGrace = 3 * time.Second

// pageConfig is one editable row of the setup form: a name and an optional
// URL. A non-primary page left empty inherits the primary page's URL.
type pageConfig struct {
	id                  string
	name                string
	url                 string
	vars                string // template-mode placeholder assignments
	injectJS            string // per-view test script run at document start
	networkOffline      bool
	networkLatencyMs    float64
	networkDownloadKbps float64
	networkUploadKbps   float64
	networkPreset       string
	resW, resH          float64
}

// pageRecord is one guest page: its web view, ephemeral session, sync status
// and the ordered queue of operations replayed onto it.
type pageRecord struct {
	id           string
	name         string
	url          string
	base         string // variant prefix swapped when following navigations
	resW, resH   float64
	view         *mygo.WebView
	session      *mygo.Session
	status       string // loading, ready, error, closed, paused
	networkError string
	// simulatedOffline records that this page's offline network simulation was
	// applied, so a resulting load failure is explained as intentional instead
	// of as a broken real connection.
	simulatedOffline bool
	syncOn           bool // guarded by mu; read by the replay path
	isPrimary        bool
	closed           bool
	manualNav        bool // suppress follower reconciliation until this explicit load finishes
	manualNavFrom    string
	lastError        *syncError
	navError         *navFailure         // failed navigation (DNS/TLS/timeout…); guarded by mu
	navWarnURL       string              // requested/current destination for warning policy refresh; guarded by mu
	navWarnings      []navigationWarning // current URL's MCP local/private warnings; guarded by mu
	navFailed        bool                // current load attempt failed; gates Linux finish-after-fail; guarded by mu
	capture          *captureFlight      // outstanding CapturePage coalescing concurrent shots; guarded by mu
	diagnostics      bool                // collect console/network/error evidence from document start
	queue            *opQueue
	injectEvents     []injectedEvent // bounded host events from injected JS; guarded by mu
	injectTokens     float64
	injectTokenAt    time.Time

	// navPendingAt is guarded by mu: when an operation that may navigate was
	// enqueued, so navigation follow lets the replay navigate this page itself.
	navPendingAt time.Time

	// replaying is guarded by mu: true while replayOnce is resolving/replaying
	// an operation, so navigation follow never replaces the document mid-replay.
	replaying bool

	// pendingNav is guarded by mu: the latest follow destination skipped while
	// this page was busy replaying, reconciled once replay is safe.
	pendingNav string

	// navSignal is a buffered ping sent on every committed navigation so a
	// queued navigation barrier can wait for the follower to reach its target.
	navSignal chan struct{}
	navSeq    uint64

	// appliedZoom is touched only on the main thread by the native panel: it
	// tracks the last zoom set to fit the configured resolution.
	appliedZoom float64
}

// pageState is the panel's read-only view of one page. The json tags are the
// MCP peapod_status contract (docs/mcp.md); the panel reads the Go fields.
type pageState struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	URL       string  `json:"url"`
	Status    string  `json:"status"`
	SyncOn    bool    `json:"syncOn"`
	IsPrimary bool    `json:"isPrimary"`
	ResW      float64 `json:"resW"`
	ResH      float64 `json:"resH"`
	// Syncing/Pending expose the replay queue so the panel can show "syncing"
	// as soon as an operation is queued, instead of leaving the card "ready"
	// while the follower waits for an anchor.
	Syncing      bool                `json:"syncing,omitempty"`
	Pending      int                 `json:"pending,omitempty"`
	Error        *syncError          `json:"error"`
	NavError     *navFailure         `json:"navError,omitempty"`
	NetworkError string              `json:"networkError,omitempty"`
	Warnings     []navigationWarning `json:"warnings,omitempty"`
	// Diverged reports a follower that is no longer on the page the primary's
	// flow maps onto it — the silent failure where every card still reads
	// "ready" while the pages are actually on different steps. Expected is the
	// URL it should be on, so the panel can offer a one-click realign.
	Diverged bool   `json:"diverged,omitempty"`
	Expected string `json:"expected,omitempty"`
	// simulatedOffline is panel-only (not part of the MCP contract): it lets
	// the load-failure copy name the offline simulation instead of the network.
	simulatedOffline bool
}

// urlDraft keeps runtime URL edits stable while navigation updates the card.
type urlDraft struct {
	value string
	seen  string
}

// appState is everything the native panel renders, and the peapod_status payload.
type appState struct {
	Status   string      `json:"status"` // idle, starting, running, stopping, cleanup-error
	Pages    []pageState `json:"pages"`
	ActiveID string      `json:"activeId"`
	Errors   []syncError `json:"errors"`
	Message  string      `json:"message"`
	Notice   string      `json:"notice"`
	// NoticeKey/NoticeArgs are set for notices built from an i18n key, so the
	// panel re-renders them in the current language. Notice keeps the text
	// already resolved when the notice was published (MCP status contract).
	NoticeKey  string `json:"noticeKey,omitempty"`
	NoticeArgs []any  `json:"noticeArgs,omitempty"`
	// NoticeKind tiers Notice for the panel: info | success | warning | error.
	NoticeKind string `json:"noticeKind,omitempty"`
	// NoticePath/NoticePathIsDir drive the notice's open-folder/open-file action.
	NoticePath      string `json:"noticePath,omitempty"`
	NoticePathIsDir bool   `json:"noticePathIsDir,omitempty"`
	ShotBusy        bool   `json:"shotBusy,omitempty"`

	// Recording/replay evidence surface (docs/mcp.md). Recording is true while
	// a recorder is attached; Replay appears once a peapod_replay has started
	// and keeps its final result until the task stops or a new replay begins.
	Recording     bool         `json:"recording"`
	RecordSteps   int          `json:"recordSteps,omitempty"`
	RecordDialogs int          `json:"recordDialogs,omitempty"`
	RecordDir     string       `json:"recordDir,omitempty"`
	Replay        *replayState `json:"replay,omitempty"`

	// Verification is the latest completed multi-page assertion run.
	Verification *verificationReport `json:"verification,omitempty"`
	VerifyBusy   bool                `json:"verifyBusy,omitempty"`

	// SyncDelayMs is the running task's pace for continuous operations
	// (input/scroll); 0 replays them instantly.
	SyncDelayMs float64 `json:"syncDelayMs"`

	// ViewMode is the running task's resolved view mode; the stage and size
	// warnings read it from this snapshot instead of the guarded app field.
	ViewMode string `json:"viewMode,omitempty"`
	// PrimaryOnly blocks manual interaction on followers; host replay still runs.
	PrimaryOnly bool `json:"primaryOnly,omitempty"`
}

// app holds the task state. mu guards the task/page fields, which services and
// page handlers mutate off the main thread. The setup-form fields (configs,
// viewMode, resW/resH, shareStorage, syncUI, notice source) are touched only on
// the main thread by the native panel.
type app struct {
	mu          sync.Mutex
	captureGate chan struct{}
	win         *mygo.Window

	status  string
	taskID  string
	message string
	notice  string
	// noticeKind tiers the notice for the panel: info | success | warning | error.
	// Guarded by mu like notice; setNotice* write both together.
	noticeKind string
	// noticeKey/noticeArgs let the panel re-render a localized notice after a
	// language switch; notice keeps the text resolved at publish time.
	noticeKey  string
	noticeArgs []any
	// noticeSeq invalidates the auto-dismiss timer of an older notice.
	noticeSeq uint64
	// noticeTag marks a notice tied to a transient activity ("replay") so the
	// activity's end can replace or clear it instead of leaving it stale.
	noticeTag string
	// noticePath/noticePathIsDir attach an "open" action to a result notice
	// (screenshot folder, exported report).
	noticePath      string
	noticePathIsDir bool
	// shotBusy marks an in-flight batch so the panel can spin and disable the
	// trigger instead of letting a second batch stack on it.
	shotBusy  bool
	pages     map[string]*pageRecord
	order     []string
	activeID  string
	primaryID string
	cancel    chan struct{}
	seq       int
	// startAt marks when the countdown began, guarded by mu; the panel derives
	// the visible 3→2→1 countdown and ring progress from it.
	startAt time.Time

	// rec is the running task's operation recorder (record.go), nil when the
	// task does not record. replay is the latest peapod_replay run (replay.go).
	// Both are guarded by mu.
	rec    *recorder
	replay *replayRun

	verification     *verificationReport
	verificationBusy bool

	// taskViewMode is the resolved view mode of the running task, guarded by mu.
	// The stage renders from it, not the setup form's viewMode, so an MCP-started
	// task lays out by the mode it actually requested.
	taskViewMode    string
	taskPrimaryOnly bool
	taskSyncDelay   time.Duration

	configs   []*pageConfig
	configSeq int
	// fieldErr maps a setup-field id ("primary", "page:<id>", "template") to its
	// validation error; the form outlines the field and scrolls the first one
	// into view. Main-thread only, like configs; revalidated each render so a
	// corrected field clears its own outline.
	fieldErr       map[string]string
	scrollErrField string
	// lastScrolledErr is the field already scrolled into view, so the reveal
	// fires once per error rather than every frame (which would pin the scroll
	// and block the user from scrolling away). Main-thread only.
	lastScrolledErr string
	// revealedFieldErr is the validation field whose collapsed row was last
	// auto-opened. Revalidation only opens a row when the failing field changes,
	// so a manual collapse while an error is still shown is not undone.
	revealedFieldErr string
	template         string // optional URL template with {placeholders}; empty = plain URLs
	viewMode         string // desktop | mobile | free
	lastViewMode     string
	resW, resH       float64 // preset seeded by viewMode; each page copies it
	// resByMode remembers each view mode's last-used preset resolution so
	// switching back restores it instead of the factory preset. resByPage
	// additionally remembers each page's own resolution per mode, so a mode
	// switch no longer flattens customized page sizes.
	resByMode map[string][2]float64
	resByPage map[string]map[string][2]float64
	// professionalMode shows per-page testing controls.
	professionalMode bool
	// setupModeSeg and settingsScaleSeg are the stable int bindings for the two
	// segmented controls. Binding &a.field directly keeps Lobe's shared-
	// indicator Match identity stable across frames so its slide animates.
	setupModeSeg     int
	settingsScaleSeg int
	advancedOpen     bool
	helpOpen         map[string]bool
	// lastStatus/configScroll reset the setup form's scroll to the top whenever
	// the task status changes, so a state change never leaves the user scrolled
	// mid-form. Main-thread only.
	lastStatus   string
	configScroll ui.ScrollState
	canvasWidths map[string]float64
	canvasPos    map[string][2]float64
	// canvasStack is the free-canvas paint order, bottom to top. The page
	// being dragged or selected moves to the end so overlapping pages never
	// depend on creation order.
	canvasStack  []string
	canvasScroll ui.ScrollState
	// canvasViewW/H are the last main-thread stage viewport dimensions used to
	// choose readable default page widths that fit the visible canvas.
	canvasViewW, canvasViewH float64
	// pendingCanvasLayout is a profile's saved free-canvas arrangement applied
	// when the next task's pages are created; lastCanvasLayout preserves the
	// previous task's arrangement so saving a profile after stopping keeps it.
	pendingCanvasLayout []profileCanvasLayout
	lastCanvasLayout    []profileCanvasLayout
	recents             []recentTask
	pendingRecent       *recentTask
	// Runtime flow timeline (flow.go), guarded by mu for steps/seq.
	flowSteps     []flowStep
	flowSeq       int
	flowView      flowTimelineView
	evidenceView  evidenceView
	diffView      pageDiffView
	diffSnapshots []pageDiffSnapshot
	diffShots     map[string][]byte
	diffBusy      bool
	diffTaskID    string
	diffErr       string
	mcpLog        []mcpLogEntry
	mcpLogOpen    bool
	// stageStopped distinguishes "never run" from "run and stopped" for the
	// stage's empty-state copy. Main-thread only.
	stageStopped bool
	// mcp is the live loopback server, nil when disabled or failed to start.
	// Assigned once in WhenReady before the first frame; read by the title bar.
	mcp          *mcpServer
	uaPreset     string // built-in UA option key (ua.go); UI-owned like viewMode
	uaCustom     string // full UA string when uaPreset == uaCustom
	shareStorage bool
	primaryOnly  bool
	record       bool   // record operations + per-step screenshots; UI-owned like shareStorage
	diagnostics  bool   // collect console/network/error evidence from document start
	syncDelay    string // continuous-operation pace in ms ("0" = instant); UI-owned like shareStorage
	syncUI       map[string]*bool
	urlDrafts    map[string]*urlDraft
	// pageDetails remembers which runtime page cards are expanded to their URL /
	// sync controls. Cards default to one summary line so ten pages stay
	// scannable; UI-owned and reset with each new task.
	pageDetails map[string]bool
	// setupCollapsed remembers which professional-mode setup rows are folded
	// into a one-line summary. Rows default expanded (like the earlier form),
	// and each row can be toggled alone or all at once. UI-owned like configs.
	setupCollapsed map[string]bool

	// Setup profiles (profiles.go): profileName is the save-as input, profileSel
	// the picked existing profile, profiles the cached list refreshed on
	// startup/save/delete. All UI-owned like the fields above.
	profileName      string
	profileNameAuto  string
	profileNameDirty bool
	profileSel       string
	profileShownSel  string
	profiles         []string
	// profileOverwriteOpen/profileOverwriteName gate saving over an existing
	// profile behind a confirm modal. UI-owned like the fields above.
	profileOverwriteOpen bool
	profileOverwriteName string
	// profileDeleteOpen/profileDeleteName gate deleting a profile behind a
	// confirm modal, since the file cannot be recovered.
	profileDeleteOpen bool
	profileDeleteName string

	// panelW is the sidebar's current (possibly animating) width in DIPs,
	// computed by view on the main thread and read by the stage, native page
	// anchors and stage overlays so every layer stays aligned while the side
	// bar collapses or expands.
	panelW float32
	// sidebarCollapsed is the user's side-bar state. sidebarAutoCollapsed
	// records that the collapse came from starting a task (rather than a
	// manual click), so the panel can spring back open when that task ends
	// without overriding a deliberate collapse.
	sidebarCollapsed     bool
	sidebarAutoCollapsed bool

	themeMode string // system | light | dark
	// captionTheme is the theme last given to the native caption buttons, so
	// syncCaptionTheme only repaints them when the panel theme changes.
	captionTheme            string
	scalePct                string // UI zoom percent: 100 | 125 | 150
	defaults                userSettings
	mcpNavPolicy            mcpNavigationPolicy // guarded by mu; immutable after replacement
	settingsOpen            bool
	settingsSection         int
	settingsDraft           userSettings
	settingsErr             string
	settingsScroll          ui.ScrollState
	appearanceDirty         bool
	appearanceRetryAt       time.Time
	pendingTaskDefaults     bool
	pendingTaskDefaultsMode bool
	shotName                string // base name for batch screenshots
	bulkOpen                bool   // URL-list bulk add area expanded; UI-owned like shotName
	bulkText                string // pasted URL list, one per line; UI-owned like shotName
	// pendingAdd/pendingDup/pendingRemove defer row mutations clicked during
	// the setup range loop until after it, so the loop never reads a shifted
	// slice.
	pendingAdd    bool
	pendingDup    string
	pendingRemove string
	// confirmStop gates the irreversible stop behind a confirmation modal;
	// replayPendingDir/replayEntryURL/replayConfirmOpen hold a replay awaiting the
	// entry-URL precheck choice. All UI-owned, touched only on the main thread.
	confirmStop       bool
	replayPendingDir  string
	replayEntryURL    string
	replayConfirmOpen bool
	lang              string // zh | en; bound to the panel Select, touched only on the main thread

	// langVal publishes lang for off-thread readers (MCP handlers, cleanup and
	// screenshot goroutines). The panel stores it after each frame; readers load
	// it through currentLang so they never race the Select's write to lang.
	langVal atomic.Value

	// recView is the in-app recordings browser (recordview.go), UI-owned like
	// the setup form: touched only on the main thread in view().
	recView    recBrowser
	verifyView verificationView
	// recRefreshPending is set when a recording summary lands; view() refreshes
	// an already-open recordings browser so its live badge/summary update.
	// Guarded by mu.
	recRefreshPending bool
}

func newApp() *app {
	a := &app{
		status:       "idle",
		captureGate:  make(chan struct{}, 1),
		pages:        map[string]*pageRecord{},
		viewMode:     "desktop",
		lastViewMode: "desktop",
		resW:         1280,
		resH:         800,
		resByMode: map[string][2]float64{
			"desktop": {1280, 800},
			"mobile":  {390, 844},
			"free":    {1280, 800},
		},
		resByPage:      map[string]map[string][2]float64{},
		lastStatus:     "idle",
		uaPreset:       uaDefault,
		themeMode:      "system",
		scalePct:       "100",
		defaults:       defaultUserSettings(),
		mcpNavPolicy:   mcpNavigationPolicy{WarnPrivate: true, Allowlist: map[string]bool{}},
		syncDelay:      "100",
		lang:           "zh",
		syncUI:         map[string]*bool{},
		urlDrafts:      map[string]*urlDraft{},
		pageDetails:    map[string]bool{},
		setupCollapsed: map[string]bool{},
		canvasWidths:   map[string]float64{},
		canvasPos:      map[string][2]float64{},
		verifyView: verificationView{
			checks:    []verificationCheck{{Kind: "http", Operator: "success"}},
			timeoutMs: "5000",
		},
		configs: []*pageConfig{
			{id: "c1", resW: 1280, resH: 800},
			{id: "c2", resW: 1280, resH: 800},
		},
		configSeq: 2,
	}
	a.langVal.Store(a.lang)
	a.profiles = listProfiles()
	a.recents = loadRecentTasks()
	return a
}

// currentLang returns the published UI language for off-thread readers. It
// falls back to zh before the panel has published a value.
func (a *app) currentLang() string {
	if v, ok := a.langVal.Load().(string); ok && v != "" {
		return v
	}
	return "zh"
}

// resolvedPage is a setup row after URL inheritance and validation. base is
// the page's variant prefix: its origin in plain mode, the rendered template
// in template mode.
type resolvedPage struct {
	name, url  string
	base       string
	injectJS   string
	network    mygo.NetworkConditions
	resW, resH float64
}

const (
	maxNetworkLatencyMs = 60_000
	maxNetworkKbps      = 1_000_000_000

	networkPresetNormal  = "normal"
	networkPresetWeak    = "weak"
	networkPresetOffline = "offline"
	networkPresetCustom  = "custom"

	networkWeakLatencyMs    = 300
	networkWeakDownloadKbps = 400
	networkWeakUploadKbps   = 150
)

func makeNetworkConditions(offline bool, latencyMs, downloadKbps, uploadKbps float64) (mygo.NetworkConditions, error) {
	for _, v := range []float64{latencyMs, downloadKbps, uploadKbps} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return mygo.NetworkConditions{}, fmt.Errorf("network values must be finite and non-negative")
		}
	}
	if latencyMs > maxNetworkLatencyMs || downloadKbps > maxNetworkKbps || uploadKbps > maxNetworkKbps {
		return mygo.NetworkConditions{}, fmt.Errorf("network values exceed supported limits")
	}
	return mygo.NetworkConditions{
		Offline:            offline,
		Latency:            time.Duration(latencyMs * float64(time.Millisecond)),
		DownloadThroughput: networkThroughputBytesPerSecond(downloadKbps),
		UploadThroughput:   networkThroughputBytesPerSecond(uploadKbps),
	}, nil
}

func networkThroughputBytesPerSecond(kbps float64) int64 {
	if kbps == 0 {
		return 0
	}
	return max(1, int64(math.Round(kbps*125)))
}

func setNetworkPreset(cfg *pageConfig, preset string) {
	cfg.networkPreset = preset
	switch preset {
	case networkPresetNormal:
		cfg.networkOffline = false
		cfg.networkLatencyMs = 0
		cfg.networkDownloadKbps = 0
		cfg.networkUploadKbps = 0
	case networkPresetWeak:
		cfg.networkOffline = false
		cfg.networkLatencyMs = networkWeakLatencyMs
		cfg.networkDownloadKbps = networkWeakDownloadKbps
		cfg.networkUploadKbps = networkWeakUploadKbps
	case networkPresetOffline:
		cfg.networkOffline = true
		cfg.networkLatencyMs = 0
		cfg.networkDownloadKbps = 0
		cfg.networkUploadKbps = 0
	}
}

func networkPreset(cfg *pageConfig) string {
	if cfg.networkPreset == networkPresetCustom {
		return networkPresetCustom
	}
	switch {
	case cfg.networkOffline && cfg.networkLatencyMs == 0 && cfg.networkDownloadKbps == 0 && cfg.networkUploadKbps == 0:
		return networkPresetOffline
	case !cfg.networkOffline && cfg.networkLatencyMs == networkWeakLatencyMs &&
		cfg.networkDownloadKbps == networkWeakDownloadKbps && cfg.networkUploadKbps == networkWeakUploadKbps:
		return networkPresetWeak
	case !cfg.networkOffline && cfg.networkLatencyMs == 0 && cfg.networkDownloadKbps == 0 && cfg.networkUploadKbps == 0 && cfg.networkPreset != networkPresetCustom:
		return networkPresetNormal
	default:
		return networkPresetCustom
	}
}

func hasNetworkConditions(c mygo.NetworkConditions) bool {
	return c.Offline || c.Latency > 0 || c.DownloadThroughput > 0 || c.UploadThroughput > 0
}

type startRequest struct {
	pages        []resolvedPage
	shareStorage bool
	primaryOnly  bool
	viewMode     string
	userAgent    string        // resolved UA applied to every page; empty = engine default
	diagnostics  bool          // inject the opt-in diagnostics collector at document start
	record       bool          // record dispatched operations + per-step screenshots
	syncDelay    time.Duration // pace between continuous (input/scroll) replays; 0 = instant
}

// capturePayload is what a guest page's preload sends.
type capturePayload struct {
	PageID    string    `json:"pageId"`
	Operation operation `json:"operation"`
}

// dialogPayload is what a guest page's recording-only preload sends when a
// popup appears. Text is untrusted page content, bounded at the source and
// again here.
type dialogPayload struct {
	PageID   string `json:"pageId"`
	Kind     string `json:"kind"` // dialog | modal | toast | alert | confirm | prompt
	Role     string `json:"role,omitempty"`
	Text     string `json:"text"`
	Selector string `json:"selector,omitempty"`
	Value    string `json:"value,omitempty"` // prompt() default, otherwise empty
}

// validateDialog mirrors validateOperation's bounds for popup evidence. Text
// and metadata are clipped by UTF-8 bytes, not rejected: the in-page clip counts
// UTF-16 units, so a long CJK message would otherwise be dropped silently.
func validateDialog(d *dialogPayload) error {
	switch d.Kind {
	case "dialog", "modal", "toast", "alert", "confirm", "prompt":
	default:
		return fmt.Errorf("unknown dialog kind %q", d.Kind)
	}
	d.Text = clipUTF8(d.Text, 4000)
	d.Role = clipUTF8(d.Role, 64)
	d.Selector = clipUTF8(d.Selector, 512)
	d.Value = clipUTF8(d.Value, 200)
	return nil
}

// clipUTF8 cuts s to at most n bytes without splitting a UTF-8 sequence.
func clipUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut]
}

// canRecordDialogsLocked reports whether popup reports may be queued in the
// current state. Reports are accepted from the moment pages start loading
// (the recorder attaches before createPages loads them), so a load-time
// consent modal or alert is not lost. Idle and cleanup-error have no recorder.
func (a *app) canRecordDialogsLocked() bool {
	if a.rec == nil {
		return false
	}
	switch a.status {
	case "starting", "running", "stopping":
		return true
	}
	return false
}

// Dialog accepts a popup report from a guest page. Any page may report its own
// popup (unlike Capture, which is primary-only): each variant's popup is
// recorded separately. It is a no-op when no recording is attached.
func (s *SyncService) Dialog(ctx context.Context, payload dialogPayload) error {
	a := s.a
	caller := mygo.CallerPage(ctx)
	if err := validateDialog(&payload); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.canRecordDialogsLocked() {
		return nil
	}
	p := a.pages[payload.PageID]
	if p == nil || p.closed || caller != p.view.Page() {
		return fmt.Errorf("forbidden")
	}
	a.recordDialogLocked(p, payload)
	return nil
}

// SyncService is the bridge guest pages call to report a captured operation.
// It is the only IPC service left: the panel is native UI calling app directly.
type SyncService struct{ a *app }

// Capture accepts a trusted operation from the primary page and queues it onto
// every other synced target. Only the primary page may call it.
func (s *SyncService) Capture(ctx context.Context, payload capturePayload) error {
	a := s.a
	caller := mygo.CallerPage(ctx)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.status != "running" || a.primaryID == "" {
		return nil
	}
	primary := a.pages[a.primaryID]
	if primary == nil || caller != primary.view.Page() {
		return fmt.Errorf("forbidden")
	}
	if payload.PageID != a.primaryID {
		return fmt.Errorf("forbidden")
	}
	op := payload.Operation
	if err := validateOperation(&op); err != nil {
		return err
	}
	a.recordOpLocked(op, "guest")
	for _, id := range a.order {
		if id == a.primaryID {
			continue
		}
		if p := a.pages[id]; p != nil {
			a.enqueueOp(p, op)
		}
	}
	return nil
}

// addPage appends a setup row, up to ten pages.
func (a *app) addPage() {
	if len(a.configs) >= 10 {
		return
	}
	a.configSeq++
	a.configs = append(a.configs, &pageConfig{
		id:   fmt.Sprintf("c%d", a.configSeq),
		resW: a.resW,
		resH: a.resH,
	})
}

// removePage drops a setup row, keeping at least one page and never the primary.
func (a *app) removePage(id string) {
	if len(a.configs) <= 1 {
		return
	}
	for i, cfg := range a.configs {
		if cfg.id == id && i > 0 {
			a.configs = append(a.configs[:i], a.configs[i+1:]...)
			delete(a.setupCollapsed, id)
			return
		}
	}
}

// duplicatePage clones a setup row right after its source, so a variant that
// differs in one field starts from a filled row instead of an empty one.
func (a *app) duplicatePage(id string) {
	if len(a.configs) >= 10 {
		return
	}
	for i, cfg := range a.configs {
		if cfg.id != id {
			continue
		}
		a.configSeq++
		clone := *cfg
		clone.id = fmt.Sprintf("c%d", a.configSeq)
		if clone.name != "" {
			clone.name = a.tr("ui.page.copyName", clone.name)
		}
		a.configs = append(a.configs, nil)
		copy(a.configs[i+2:], a.configs[i+1:])
		a.configs[i+1] = &clone
		return
	}
}

// parseURLLines splits a pasted URL list into trimmed, non-empty lines.
func parseURLLines(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		if s := strings.TrimSpace(line); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// defaultPageName derives a setup-row name from a URL. Same-host variants are
// the common case (example.com/en vs example.com/zh), so the path is part of
// the name; the host alone cannot tell them apart in cards or screenshots.
// A leading locale-like segment (en-us, zh-cn, ja, pt-br) is the exception: it
// is both short and exactly what the multi-locale flow needs to tell cards,
// slots and screenshot filenames apart.
func defaultPageName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.TrimSpace(raw)
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(segs) > 0 && looksLikeLocale(segs[0]) {
		return segs[0]
	}
	name := u.Host
	if path := strings.Trim(u.Path, "/"); path != "" {
		name += "/" + path
	}
	return name
}

// looksLikeLocale reports whether a path segment reads as a language tag
// (en, en-us, zh-hant, pt-br). Two- or three-letter primary subtag plus an
// optional two-to-four-character region/script subtag.
// commonLocaleCodes are primary language subtags that may legitimately appear
// as the first path segment of a locale variant. Restricting the set keeps
// ordinary paths such as /api, /app or /new from being mistaken for locales and
// losing their host context in the generated page name.
var commonLocaleCodes = map[string]bool{
	"af": true, "am": true, "ar": true, "az": true, "be": true, "bg": true,
	"bn": true, "bs": true, "ca": true, "cs": true, "cy": true, "da": true,
	"de": true, "el": true, "en": true, "es": true, "et": true, "eu": true,
	"fa": true, "fi": true, "fil": true, "fr": true, "ga": true, "gl": true,
	"gu": true, "ha": true, "he": true, "hi": true, "hr": true, "hu": true,
	"hy": true, "id": true, "ig": true, "is": true, "it": true, "ja": true,
	"ka": true, "kk": true, "km": true, "kn": true, "ko": true, "ky": true,
	"lo": true, "lt": true, "lv": true, "mk": true, "ml": true, "mn": true,
	"mr": true, "ms": true, "mt": true, "my": true, "nb": true, "ne": true,
	"nl": true, "no": true, "pa": true, "pl": true, "pt": true, "ro": true,
	"ru": true, "rw": true, "si": true, "sk": true, "sl": true, "so": true,
	"sq": true, "sr": true, "sv": true, "sw": true, "ta": true, "te": true,
	"th": true, "tl": true, "tr": true, "uk": true, "ur": true, "uz": true,
	"vi": true, "xh": true, "yo": true, "zh": true, "zu": true,
}

func looksLikeLocale(seg string) bool {
	parts := strings.Split(seg, "-")
	if len(parts) < 1 || len(parts) > 2 {
		return false
	}
	if !commonLocaleCodes[strings.ToLower(parts[0])] {
		return false
	}
	if len(parts) == 1 {
		return true
	}
	if l := len(parts[1]); l < 2 || l > 4 {
		return false
	}
	for _, r := range parts[1] {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}

func baseName(name string) string {
	if name == "" {
		return "page"
	}
	return name
}

func uniqueName(base string, used map[string]bool) string {
	name := base
	for i := 2; used[name]; i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	used[name] = true
	return name
}

// bulkPageNames previews the names bulkAddURLs will give the pasted lines.
// Variant detection makes query/host lists read as locales or environments
// instead of repeated host/path names with numeric suffixes.
func (a *app) bulkPageNames(lines []string, replace bool) []string {
	hint, detected := detectBulkVariants(lines)
	used := map[string]bool{}
	if !replace {
		for _, cfg := range a.configs {
			if n := strings.TrimSpace(cfg.name); n != "" {
				used[n] = true
			}
		}
	}
	names := make([]string, len(lines))
	for i, line := range lines {
		name := defaultPageName(line)
		if detected && i < len(hint.Names) && strings.TrimSpace(hint.Names[i]) != "" {
			name = hint.Names[i]
		}
		names[i] = uniqueName(baseName(name), used)
	}
	return names
}

// configsAreBlankDefaults reports whether the setup form still holds only the
// untouched default rows. Pasting a URL list replaces those instead of leaving
// empty rows behind, which makes a paste immediately become the page group.
func (a *app) configsAreBlankDefaults() bool {
	if len(a.configs) == 0 {
		return true
	}
	for _, cfg := range a.configs {
		if strings.TrimSpace(cfg.name) != "" || strings.TrimSpace(cfg.url) != "" ||
			strings.TrimSpace(cfg.vars) != "" || strings.TrimSpace(cfg.injectJS) != "" ||
			cfg.networkOffline || cfg.networkLatencyMs != 0 || cfg.networkDownloadKbps != 0 || cfg.networkUploadKbps != 0 ||
			cfg.networkPreset != "" && cfg.networkPreset != networkPresetNormal ||
			cfg.resW != a.resW || cfg.resH != a.resH {
			return false
		}
	}
	return true
}

// bulkAddURLs turns pasted URL lines into setup rows, all or nothing: every
// line must validate and the total must stay within the ten-page cap. Blank
// default rows are replaced; otherwise the new rows append. Generated rows
// inherit the preset resolution and are named by locale code or host/path,
// with a numeric suffix when a name would repeat.
func (a *app) bulkAddURLs(raw string) (int, error) {
	if a.templateMode() {
		return 0, fmt.Errorf("%s", a.tr("err.bulkPlain"))
	}
	lines := parseURLLines(raw)
	if len(lines) == 0 {
		return 0, fmt.Errorf("%s", a.tr("err.bulkEmpty"))
	}
	replace := a.configsAreBlankDefaults()
	existing := len(a.configs)
	if replace {
		existing = 0
	}
	if existing+len(lines) > 10 {
		return 0, fmt.Errorf("%s", a.tr("err.bulkTooMany", len(lines), existing))
	}
	for i, line := range lines {
		if err := a.validateURL(line); err != nil {
			return 0, fmt.Errorf("%s", a.tr("err.bulkURL", i+1, err.Error()))
		}
	}
	names := a.bulkPageNames(lines, replace)
	if replace {
		a.configs = nil
		a.setupCollapsed = map[string]bool{}
	}
	for i, line := range lines {
		a.configSeq++
		cfg := &pageConfig{
			id:   fmt.Sprintf("c%d", a.configSeq),
			url:  line,
			name: names[i],
			resW: a.resW,
			resH: a.resH,
		}
		a.configs = append(a.configs, cfg)
	}
	return len(lines), nil
}

// buildRequest resolves the setup form. In plain mode the primary URL is
// required and empty non-primary URLs inherit it. In template mode each page's
// variant base is rendered from the shared template plus its own vars, and the
// URL field becomes an optional path appended to that base.
func (a *app) buildRequest() (startRequest, error) {
	a.fieldErr = map[string]string{}
	a.scrollErrField = ""
	if len(a.configs) < 1 || len(a.configs) > 10 {
		return startRequest{}, fmt.Errorf("%s", a.tr("err.pageCount"))
	}
	tmpl := strings.TrimSpace(a.template)
	primaryURL := ""
	if tmpl == "" {
		primaryURL = strings.TrimSpace(a.configs[0].url)
		if primaryURL == "" {
			return startRequest{}, a.fieldError("page:"+a.configs[0].id, a.tr("err.primaryURLEmpty"))
		}
		if err := a.validateURL(primaryURL); err != nil {
			return startRequest{}, a.fieldError("page:"+a.configs[0].id, a.tr("err.primaryURL", err.Error()))
		}
	}
	pages := make([]resolvedPage, 0, len(a.configs))
	plainURLs := make([]string, 0, len(a.configs))
	for i, cfg := range a.configs {
		if len(cfg.injectJS) > maxInjectedJSBytes {
			return startRequest{}, a.fieldError("inject:"+cfg.id, a.tr("err.injectTooLong", maxInjectedJSBytes))
		}
		network, networkErr := makeNetworkConditions(cfg.networkOffline, cfg.networkLatencyMs, cfg.networkDownloadKbps, cfg.networkUploadKbps)
		if networkErr != nil {
			return startRequest{}, a.fieldError("network:"+cfg.id, a.tr("err.networkConditions"))
		}
		var raw, base string
		if tmpl == "" {
			raw = strings.TrimSpace(cfg.url)
			if i > 0 && raw == "" {
				raw = primaryURL
			}
			if err := a.validateURL(raw); err != nil {
				return startRequest{}, a.fieldError("page:"+cfg.id, a.tr("err.pageURL", a.cfgName(cfg, i), err.Error()))
			}
			base = originOf(raw)
			plainURLs = append(plainURLs, raw)
		} else {
			if rawPath := strings.TrimSpace(cfg.url); strings.HasPrefix(strings.ToLower(rawPath), "http://") || strings.HasPrefix(strings.ToLower(rawPath), "https://") {
				return startRequest{}, a.fieldError("page:"+cfg.id, a.tr("err.templatePathURL"))
			}
			vars, bad := parseVars(cfg.vars)
			if bad != "" {
				return startRequest{}, a.fieldError("vars:"+cfg.id, a.tr("err.vars", a.cfgName(cfg, i), bad))
			}
			b, missing := renderTemplate(tmpl, vars)
			if len(missing) > 0 {
				return startRequest{}, a.fieldError("vars:"+cfg.id, a.tr("err.template", a.cfgName(cfg, i), strings.Join(missing, ", ")))
			}
			if err := a.validateURL(b); err != nil {
				return startRequest{}, a.fieldError("page:"+cfg.id, a.tr("err.pageURL", a.cfgName(cfg, i), err.Error()))
			}
			clean, ok := cleanTemplateBase(b)
			if !ok {
				return startRequest{}, a.fieldError("page:"+cfg.id, a.tr("err.templateBase", a.cfgName(cfg, i)))
			}
			base = clean
			var pathErr error
			raw, pathErr = appendTemplatePath(base, cfg.url)
			if pathErr != nil {
				return startRequest{}, a.fieldError("page:"+cfg.id, a.tr("err.pageURL", a.cfgName(cfg, i), a.tr("err.urlInvalid")))
			}
			if err := a.validateURL(raw); err != nil {
				return startRequest{}, a.fieldError("page:"+cfg.id, a.tr("err.pageURL", a.cfgName(cfg, i), err.Error()))
			}
		}
		pages = append(pages, resolvedPage{
			name: a.cfgName(cfg, i), url: raw, base: base, injectJS: cfg.injectJS, network: network,
			resW: clampRes(cfg.resW, a.resW), resH: clampRes(cfg.resH, a.resH),
		})
	}
	if tmpl == "" {
		bases := inferPlainBases(plainURLs)
		for i := range pages {
			pages[i].base = bases[i]
		}
	}
	return startRequest{pages: pages, shareStorage: a.shareStorage, primaryOnly: a.primaryOnly, viewMode: a.viewMode,
		userAgent: resolveUA(a.uaPreset, a.uaCustom, a.viewMode), record: a.record, diagnostics: a.diagnostics,
		syncDelay: formSyncDelay(a.syncDelay)}, nil
}

// fieldError records a per-field validation error for the setup form's outline
// and auto-scroll, remembering the first failing field, and returns it as the
// build error. Main-thread only, like the form fields.
func (a *app) fieldError(id, msg string) error {
	if a.fieldErr == nil {
		a.fieldErr = map[string]string{}
	}
	a.fieldErr[id] = msg
	if a.scrollErrField == "" {
		a.scrollErrField = id
	}
	return fmt.Errorf("%s", msg)
}

// revealSetupErrorFields clears the fold preference of the row holding the
// current validation error, once per failing field: the first failure opens
// its collapsed row and it stays open while the user edits, while a later
// failure in another collapsed row opens that row too. The caller must have
// run buildRequest/fieldError so scrollErrField names the failing field.
func (a *app) revealSetupErrorFields() {
	key := a.scrollErrField
	if key == "" || key == a.revealedFieldErr {
		return
	}
	a.revealedFieldErr = key
	if _, rowID, ok := strings.Cut(key, ":"); ok {
		delete(a.setupCollapsed, rowID)
	}
}

func (a *app) cfgName(cfg *pageConfig, i int) string {
	if n := strings.TrimSpace(cfg.name); n != "" {
		return n
	}
	if i == 0 {
		return a.tr("ui.page.primary")
	}
	return a.tr("ui.page.n", i+1)
}

// clampRes keeps a resolution within the supported range, falling back to the
// preset when unset.
func clampRes(v, fallback float64) float64 {
	if v <= 0 {
		v = fallback
	}
	return min(max(v, 200), 3840)
}

// startTask validates the form, then counts down before creating pages.
func (a *app) startTask() {
	req, err := a.buildRequest()
	if err != nil {
		// Only a field failure is cleared by fixing the form; anything else
		// (page count) has no field to correct and must stay visible. A failing
		// row is unfolded once here so the user can fix it in place and it does
		// not fold back under the cursor as soon as the error clears mid-edit.
		if len(a.fieldErr) > 0 {
			a.revealSetupErrorFields()
			a.setNoticeErrTag("form", err.Error())
		} else {
			a.setNoticeErr(err.Error())
		}
		return
	}
	if err := a.launch(req); err != nil {
		a.setNoticeErr(err.Error())
	}
}

// launch begins a resolved request: it marks the task starting and counts
// down before creating pages. It is shared by the panel and the MCP server.
func (a *app) launch(req startRequest) error {
	a.mu.Lock()
	if a.status == "cleanup-error" {
		a.mu.Unlock()
		return fmt.Errorf("%s", a.tr("err.cleanupBlocked"))
	}
	if a.status != "idle" {
		a.mu.Unlock()
		return fmt.Errorf("%s", a.tr("err.notIdle"))
	}
	a.seq++
	a.taskID = fmt.Sprintf("task-%d", a.seq)
	a.status = "starting"
	a.startAt = time.Now()
	a.message = ""
	a.clearNoticeLocked()
	a.verification = nil
	recent := recentTaskFromRequest(req)
	a.pendingRecent = &recent
	a.cancel = make(chan struct{})
	cancel := a.cancel
	taskID := a.taskID
	lang := a.currentLang()
	a.mu.Unlock()
	a.invalidate()
	go a.runCountdown(taskID, cancel, req, lang)
	return nil
}

// cancelStart aborts the countdown before any page is created.
func (a *app) cancelStart() {
	a.mu.Lock()
	if a.status == "starting" && a.cancel != nil {
		close(a.cancel)
		a.cancel = nil
	}
	a.mu.Unlock()
	a.invalidate()
}

// stopTask tears down every page and clears its session data. cleanup-error is
// rejected: cleanup already emptied a.pages, so re-running it would reset to
// idle without retrying the failed wipe and silently clear the restart lockout.
func (a *app) stopTask() error {
	a.mu.Lock()
	if a.status == "cleanup-error" {
		a.mu.Unlock()
		return fmt.Errorf("%s", a.tr("err.cleanupBlocked"))
	}
	if a.status == "idle" || a.status == "stopping" {
		a.mu.Unlock()
		return nil
	}
	if a.cancel != nil {
		close(a.cancel)
		a.cancel = nil
	}
	a.status = "stopping"
	pages := make([]*pageRecord, 0, len(a.order))
	for _, id := range a.order {
		if p := a.pages[id]; p != nil {
			pages = append(pages, p)
		}
	}
	a.mu.Unlock()
	a.invalidate()
	go a.cleanup(pages, a.currentLang())
	return nil
}

// setActive switches which page the stage shows.
func (a *app) setActive(id string) {
	a.mu.Lock()
	if p := a.pages[id]; p != nil && !p.closed {
		a.activeID = id
		if a.taskViewMode == "free" {
			a.bringCanvasPageToFrontLocked(id)
		}
	}
	a.mu.Unlock()
	a.invalidate()
}

// reloadPage reloads a page and clears its paused state. A running follower
// reloads to the primary's current URL mapped onto its own variant, so one
// click also repairs a desynced page.
func (a *app) reloadPage(id string) {
	a.mu.Lock()
	p := a.pages[id]
	var view *mygo.WebView
	resync := ""
	if p != nil && !p.closed {
		resetNavLocked(p)
		p.manualNav = false
		p.manualNavFrom = ""
		// An explicit reload/resync supersedes any deferred follow destination;
		// leaving it would let the navigation handler undo the repair.
		p.pendingNav = ""
		p.navPendingAt = time.Time{}
		view = p.view
		if a.status == "running" && !p.isPrimary {
			if primary := a.pages[a.primaryID]; primary != nil && !primary.closed {
				resync = mapNavigation(primary.base, p.base, primary.url)
			}
		}
		target := resync
		if target == "" {
			target = p.navWarnURL
			if target == "" {
				target = p.url
			}
		}
		a.updatePageNavigationWarningsLocked(p, target)
	}
	a.mu.Unlock()
	if view != nil {
		if resync != "" {
			view.Page().LoadURL(resync)
		} else {
			view.Page().Reload()
		}
	}
	a.invalidate()
}

// resumePage lifts a pause by skipping the failed step: the sync queue continues
// with the next operation instead of retrying the one that desynced this variant.
func (a *app) resumePage(id string) {
	a.mu.Lock()
	p := a.pages[id]
	if p != nil && !p.closed && p.status == "paused" {
		p.status = "ready"
		p.lastError = nil
		// A pause can coexist with a nav failure; leaving navFailed/pendingNav
		// set would block markNavSucceededLocked and re-apply the failed URL on
		// the next reconcile, looping straight back into the pause.
		p.navError = nil
		p.navFailed = false
		p.pendingNav = ""
		p.navPendingAt = time.Time{}
	}
	a.mu.Unlock()
	a.pushState()
}

// gotoPageHome navigates a page back to its own variant origin — the recovery
// when a followed path does not exist under that variant.
func (a *app) gotoPageHome(id string) {
	a.mu.Lock()
	p := a.pages[id]
	var view *mygo.WebView
	home := ""
	if p != nil && !p.closed {
		resetNavLocked(p)
		p.manualNav = false
		p.manualNavFrom = ""
		p.pendingNav = ""
		p.navPendingAt = time.Time{}
		view = p.view
		home = p.base
		a.updatePageNavigationWarningsLocked(p, home)
	}
	a.mu.Unlock()
	if view != nil && home != "" {
		view.Page().LoadURL(home)
	}
	a.invalidate()
}

// realignPage puts a diverged follower back on the page the primary's flow maps
// onto it, without reloading the primary or touching the other pages. It clears
// pause/manual-nav state so the next primary move follows again.
func (a *app) realignPage(id string) {
	a.mu.Lock()
	// Only a running task has pages to move; a stopping/cleaning task is tearing
	// its views down, and a queued load there would race cleanup for nothing.
	if a.status != "running" {
		a.mu.Unlock()
		return
	}
	p := a.pages[id]
	var view *mygo.WebView
	target := ""
	if p != nil && !p.closed {
		if primary := a.pages[a.primaryID]; primary != nil && !primary.closed {
			target = mapNavigation(primary.base, p.base, primary.url)
		}
		if target != "" {
			resetNavLocked(p)
			p.manualNav = false
			p.manualNavFrom = ""
			p.pendingNav = ""
			p.navPendingAt = time.Time{}
			view = p.view
			a.updatePageNavigationWarningsLocked(p, target)
		}
	}
	a.mu.Unlock()
	if view != nil && target != "" {
		view.Page().LoadURL(target)
	}
	a.invalidate()
}

// screenshotAll captures every running page to a PNG named
// {base}_{pageName}.png inside a per-batch folder under the user's
// Pictures/Peapod screenshots root.
// The stage keeps every page placed (stacked under the active one), so each
// view renders without being brought to the front; CapturePage is
// goroutine-safe.
func (a *app) screenshotAll() {
	a.mu.Lock()
	if a.status != "running" {
		a.mu.Unlock()
		a.setNoticeErrKey("err.notRunning")
		return
	}
	if a.shotBusy {
		a.mu.Unlock()
		return
	}
	a.shotBusy = true
	type shot struct {
		name string
		id   string
	}
	shots := make([]shot, 0, len(a.order))
	for _, id := range a.order {
		if p := a.pages[id]; p != nil && !p.closed {
			shots = append(shots, shot{name: p.name, id: id})
		}
	}
	base := strings.TrimSpace(a.shotName)
	taskID := a.taskID
	a.mu.Unlock()
	if len(shots) == 0 {
		a.finishBatchShot(taskID)
		a.setNoticeErrKey("err.noPages")
		return
	}
	if base == "" {
		base = "screenshot"
	}
	a.pushState()
	go func() {
		defer a.finishBatchShot(taskID)
		dir, err := screenshotDir(base)
		if err != nil {
			if !a.batchStale(taskID) {
				a.setNoticeErrKey("err.shotDir", err.Error())
			}
			return
		}
		used := map[string]bool{}
		saved, failed := 0, 0
		for _, s := range shots {
			a.mu.Lock()
			var f *captureFlight
			if a.batchShotValidLocked(taskID, s.id) {
				p := a.pages[s.id]
				f = a.capturePageFlight(p, func() ([]byte, error) { return a.captureAtConfiguredSize(p, captureTimeout) })
			}
			a.mu.Unlock()
			if f == nil {
				failed++
				continue
			}
			png, err := waitCapture(f, captureTimeout)
			if err != nil {
				failed++
				continue
			}
			stem := fmt.Sprintf("%s_%s", sanitizeFileName(base), sanitizeFileName(s.name))
			fname := stem + ".png"
			for i := 2; used[fname]; i++ {
				fname = fmt.Sprintf("%s_%d.png", stem, i)
			}
			used[fname] = true
			if err := os.WriteFile(filepath.Join(dir, fname), png, 0o644); err != nil {
				failed++
				continue
			}
			saved++
		}
		if a.batchStale(taskID) {
			return
		}
		if failed > 0 {
			a.setNoticeOpenKey("warning", "notice.shotPartial", dir, true, saved, failed)
			return
		}
		a.setNoticeOpenKey("success", "notice.shotDone", dir, true, saved)
	}()
}

// batchShotValidLocked reports whether a batch screenshot shot still belongs to
// the originating, running task. Page IDs (p1, p2, …) are reused across tasks, so
// a batch goroutine that outlives its task — e.g. while waiting on a capture
// timeout — must not capture a newly started task's pages under the old batch's
// names. The caller holds mu.
func (a *app) batchShotValidLocked(taskID, id string) bool {
	if a.taskID != taskID || a.status != "running" {
		return false
	}
	p := a.pages[id]
	return p != nil && !p.closed
}

// batchStale reports whether a batch goroutine outlived its task, so its result
// notice (and open-folder action) must not land on a newer task or idle screen.
func (a *app) batchStale(taskID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.taskID != taskID || a.status != "running"
}

func (a *app) finishBatchShot(taskID string) {
	a.mu.Lock()
	if a.taskID == taskID {
		a.shotBusy = false
	}
	a.mu.Unlock()
	a.pushState()
}

// setNoticeErr tiers a notice as an error so the panel renders it as an alert
// instead of undifferentiated gray text.
func (a *app) setNoticeErr(msg string) { a.setNoticeFull(msg, "error", "", "", false) }

// setNoticeTextLocked publishes a literal notice, dropping any keyed notice it
// replaces and moving the sequence so a pending TTL from an older notice cannot
// dismiss this one. The caller holds a.mu.
func (a *app) setNoticeTextLocked(msg, kind, tag string) {
	a.notice = msg
	a.noticeKind = kind
	a.noticeKey = ""
	a.noticeArgs = nil
	a.noticeTag = tag
	a.noticePath = ""
	a.noticePathIsDir = false
	a.noticeSeq++
}

// setNoticeErrTag publishes a literal error tied to a transient form; the
// setup form clears it once its validation errors are gone.
func (a *app) setNoticeErrTag(tag, msg string) {
	a.setNoticeFull(msg, "error", tag, "", false)
}

// setNoticeKey* publish a notice from an i18n key and arguments, so the panel
// re-renders it in the language selected later instead of freezing the text.
func (a *app) setNoticeKey(kind, key string, args ...any) {
	a.setNoticeKeyFull(kind, key, "", "", false, args...)
}
func (a *app) setNoticeOKKey(key string, args ...any)   { a.setNoticeKey("success", key, args...) }
func (a *app) setNoticeWarnKey(key string, args ...any) { a.setNoticeKey("warning", key, args...) }
func (a *app) setNoticeErrKey(key string, args ...any)  { a.setNoticeKey("error", key, args...) }
func (a *app) setNoticeOpenKey(kind, key, path string, isDir bool, args ...any) {
	a.setNoticeKeyFull(kind, key, "", path, isDir, args...)
}

func (a *app) setNoticeFull(msg, kind, tag, path string, isDir bool) {
	a.publishNotice(msg, kind, tag, path, isDir, "", nil)
}

func (a *app) setNoticeKeyFull(kind, key, tag, path string, isDir bool, args ...any) {
	a.publishNotice(a.tr(key, args...), kind, tag, path, isDir, key, args)
}

// noticeTTL is how long a transient success/info notice stays before it
// auto-dismisses; errors and warnings stay until replaced or closed.
const noticeTTL = 5 * time.Second

// noticeAutoExpires reports whether a notice may dismiss itself. Result notices
// that carry an artifact path stay up: the open-folder button is the only
// in-app route back to the screenshot/recording they produced.
func noticeAutoExpires(kind, path string) bool {
	if path != "" {
		return false
	}
	return kind == "success" || kind == "info"
}

func (a *app) publishNotice(msg, kind, tag, path string, isDir bool, key string, args []any) {
	a.mu.Lock()
	a.notice = msg
	a.noticeKind = kind
	a.noticeKey = key
	a.noticeArgs = append([]any(nil), args...)
	a.noticeTag = tag
	a.noticePath = path
	a.noticePathIsDir = isDir
	if key == "notice.recordSaved" {
		a.recRefreshPending = true
	}
	a.noticeSeq++
	seq := a.noticeSeq
	a.mu.Unlock()
	if noticeAutoExpires(kind, path) {
		time.AfterFunc(noticeTTL, func() { a.expireNotice(seq) })
	}
	a.pushState()
}

// expireNotice clears a success/info notice only if it is still the one the
// timer was scheduled for, so a newer notice is never dismissed early.
func (a *app) expireNotice(seq uint64) {
	a.mu.Lock()
	if a.noticeSeq != seq || (a.noticeKind != "success" && a.noticeKind != "info") {
		a.mu.Unlock()
		return
	}
	a.clearNoticeLocked()
	a.mu.Unlock()
	a.pushState()
}

func (a *app) clearNoticeLocked() {
	a.notice = ""
	a.noticeKind = ""
	a.noticeKey = ""
	a.noticeArgs = nil
	a.noticeTag = ""
	a.noticePath = ""
	a.noticePathIsDir = false
}

// clearNoticeTag drops the notice only if it still carries tag, so a newer
// notice set while the activity ran is not clobbered when the activity ends.
func (a *app) clearNoticeTag(tag string) {
	a.mu.Lock()
	if a.noticeTag != tag {
		a.mu.Unlock()
		return
	}
	a.clearNoticeLocked()
	a.mu.Unlock()
	a.pushState()
}

// dismissNotice hides the current notice. Errors used to stay pinned forever
// with no way to clear them, which teaches users to ignore the footer; every
// notice can now be dismissed, and the next event replaces it as before.
func (a *app) dismissNotice() {
	a.mu.Lock()
	a.clearNoticeLocked()
	a.mu.Unlock()
	a.pushState()
	a.invalidate()
}

// userArtifactRoot is the user-writable root for saved artifacts (screenshots,
// recordings): Pictures/Peapod under the user's home, falling back to the
// config dir and then a relative folder. It is never the executable's own
// directory — an installed app lives somewhere read-only (e.g. Program Files),
// which is exactly where captures used to fail.
func userArtifactRoot() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Pictures", "Peapod")
	}
	if cfg, err := os.UserConfigDir(); err == nil && cfg != "" {
		return filepath.Join(cfg, "Peapod")
	}
	return "Peapod"
}

// screenshotDir creates a per-batch folder under the user's Pictures/Peapod
// screenshots root so repeated captures never overwrite earlier ones, and
// returns its absolute path.
func screenshotDir(base string) (string, error) {
	return batchDir(filepath.Join(userArtifactRoot(), "screenshots"), base)
}

// batchDir creates root/{base}_{timestamp} and returns its absolute path. The
// timestamp keeps repeated batches apart; base is sanitized for the filesystem.
func batchDir(root, base string) (string, error) {
	dir := filepath.Join(root, fmt.Sprintf("%s_%s", sanitizeFileName(base), time.Now().Format("20060102-150405")))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return abs, nil
	}
	return dir, nil
}

func sanitizeFileName(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\\', '/', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		}
		return r
	}, strings.TrimSpace(s))
}

// runCountdown waits the grace period, then creates the pages, unless the
// user cancels first. It repaints on a short tick so the panel's countdown
// digit and ring advance even without other events.
func (a *app) runCountdown(taskID string, cancel chan struct{}, req startRequest, lang string) {
	deadline := time.NewTimer(countdownGrace)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-cancel:
			a.mu.Lock()
			if a.taskID == taskID && a.status == "starting" {
				a.status = "idle"
			}
			a.mu.Unlock()
			a.invalidate()
			return
		case <-deadline.C:
			a.createPages(taskID, req, lang)
			return
		case <-tick.C:
			a.invalidate()
		}
	}
}

// countdownProgress derives the visible countdown from the mu-guarded start
// timestamp: the remaining whole seconds (3→2→1) and the elapsed percent for
// the progress ring. Both are zero when not starting.
func (a *app) countdownProgress() (sec int, pct float32) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.status != "starting" || a.startAt.IsZero() {
		return 0, 0
	}
	elapsed := time.Since(a.startAt)
	rem := countdownGrace - elapsed
	sec = min(max(int(rem.Seconds()+0.999), 1), 3)
	pct = min(max(float32(elapsed.Seconds()/countdownGrace.Seconds()*100), 0), 100)
	return sec, pct
}

// reseedViewMode applies a view-mode change on the main thread. Each page's
// resolution is remembered under the mode it was edited in, and restored when
// the user returns to that mode; pages without a saved value for the entering
// mode take that mode's preset. Switching modes therefore never flattens the
// per-page sizes the user configured for the other mode.
func (a *app) reseedViewMode() {
	if a.viewMode == a.lastViewMode {
		return
	}
	if a.resByMode == nil {
		a.resByMode = map[string][2]float64{}
	}
	if a.resByPage == nil {
		a.resByPage = map[string]map[string][2]float64{}
	}
	if a.resByPage[a.lastViewMode] == nil {
		a.resByPage[a.lastViewMode] = map[string][2]float64{}
	}
	w, h := a.resW, a.resH
	if len(a.configs) > 0 && a.configs[0].resW > 0 && a.configs[0].resH > 0 {
		w, h = a.configs[0].resW, a.configs[0].resH
	}
	a.resByMode[a.lastViewMode] = [2]float64{w, h}
	for _, cfg := range a.configs {
		a.resByPage[a.lastViewMode][cfg.id] = [2]float64{cfg.resW, cfg.resH}
	}
	r, ok := a.resByMode[a.viewMode]
	if !ok {
		if a.viewMode == "mobile" {
			r = [2]float64{390, 844}
		} else {
			r = [2]float64{1280, 800}
		}
	}
	a.resW, a.resH = r[0], r[1]
	saved := a.resByPage[a.viewMode]
	for _, cfg := range a.configs {
		if p, ok := saved[cfg.id]; ok && p[0] > 0 && p[1] > 0 {
			cfg.resW, cfg.resH = p[0], p[1]
			continue
		}
		cfg.resW, cfg.resH = a.resW, a.resH
	}
	a.lastViewMode = a.viewMode
}

// createPages builds one web view per resolved page with capture preload,
// lockdown handlers and a replay worker, then marks the task running.
func (a *app) createPages(taskID string, req startRequest, lang string) {
	a.mu.Lock()
	if a.taskID != taskID || a.status != "starting" {
		a.mu.Unlock()
		return
	}
	a.taskViewMode = req.viewMode
	a.taskPrimaryOnly = req.primaryOnly
	a.taskSyncDelay = req.syncDelay
	a.mu.Unlock()

	var shared *mygo.Session
	if req.shareStorage {
		shared = mygo.NewEphemeralSession()
	}
	// Attach the recorder before any page loads: a load-time alert or consent
	// modal on the first page must not fall into a recording gap.
	if req.record {
		a.startRecording(taskID, req)
	}

	for i, rp := range req.pages {
		a.mu.Lock()
		if a.taskID != taskID || a.status != "starting" {
			if a.rec != nil && a.rec.taskID == taskID {
				a.stopRecordingLocked()
			}
			a.mu.Unlock()
			return
		}
		a.mu.Unlock()

		id := fmt.Sprintf("p%d", i+1)
		session := shared
		if session == nil {
			session = mygo.NewEphemeralSession()
		}
		pageOpts := mygo.PageOptions{
			TrustedOrigins:       []string{originOf(rp.url)},
			BackgroundThrottling: mygo.ThrottlingOff,
			Session:              session,
			UserAgent:            req.userAgent,
		}
		preload := capturePreload(id)
		if req.record {
			preload += "\n" + dialogPreload(id)
		}
		if req.diagnostics {
			preload += "\n" + diagPreload()
		}
		preload += "\n" + injectedPreload(id, rp.injectJS)
		pageOpts.PreloadScript = preload
		view, err := a.win.NewWebView(mygo.WebViewOptions{Page: pageOpts})
		if err != nil {
			a.mu.Lock()
			a.message = trLang(lang, "err.createPage", rp.name, err)
			a.mu.Unlock()
			continue
		}
		networkError := ""
		simulatedOffline := false
		if hasNetworkConditions(rp.network) {
			if err := view.Page().SetNetworkConditions(rp.network); err != nil {
				networkError = err.Error()
				if resetErr := view.Page().SetNetworkConditions(mygo.NetworkConditions{}); resetErr != nil {
					networkError += fmt.Sprintf("; resetting network conditions failed: %v", resetErr)
				}
			} else {
				simulatedOffline = rp.network.Offline
			}
		}
		p := &pageRecord{
			id:               id,
			name:             rp.name,
			url:              rp.url,
			base:             rp.base,
			resW:             rp.resW,
			resH:             rp.resH,
			view:             view,
			session:          session,
			status:           "loading",
			networkError:     networkError,
			simulatedOffline: simulatedOffline,
			syncOn:           true,
			isPrimary:        i == 0,
			diagnostics:      req.diagnostics,
			queue:            newOpQueue(req.syncDelay),
			navSignal:        make(chan struct{}, 1),
		}
		a.attachHandlers(p)

		a.mu.Lock()
		if a.taskID != taskID || a.status != "starting" {
			if a.rec != nil && a.rec.taskID == taskID {
				a.stopRecordingLocked()
			}
			a.mu.Unlock()
			view.Destroy()
			return
		}
		a.pages[id] = p
		var warning navigationWarning
		warning, _ = a.updatePageNavigationWarningsLocked(p, rp.url)
		a.order = append(a.order, id)
		if i == 0 {
			a.primaryID = id
		}
		a.mu.Unlock()
		a.notifyMCPNavigationWarning(warning)
		if err := view.Page().LoadURL(rp.url); err != nil {
			a.mu.Lock()
			p.status = "error"
			a.message = trLang(lang, "err.createPage", rp.name, err)
			a.mu.Unlock()
		}
		go a.replayWorker(p)
	}

	a.mu.Lock()
	if a.taskID != taskID || a.status != "starting" {
		if a.rec != nil && a.rec.taskID == taskID {
			a.stopRecordingLocked()
		}
		a.mu.Unlock()
		return
	}
	a.status = "running"
	a.activeID = a.primaryID
	a.taskViewMode = req.viewMode
	a.taskPrimaryOnly = req.primaryOnly
	a.taskSyncDelay = req.syncDelay
	a.mu.Unlock()
	a.invalidate()
}

// attachHandlers locks the page down (no popups, no permissions) and tracks
// its load status for the panel.
func (a *app) attachHandlers(p *pageRecord) {
	page := p.view.Page()
	page.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })
	page.SetPermissionHandler(func(mygo.PermissionRequest) bool { return false })
	page.OnWillNavigate(func(e *mygo.NavigateEvent) {
		a.mu.Lock()
		var warning navigationWarning
		var warned bool
		if !p.closed {
			p.navSeq++
			if !sameDocumentURL(p.url, e.URL) && p.status != "paused" {
				p.status = "loading"
			}
			warning, warned = a.updatePageNavigationWarningsLocked(p, e.URL)
		}
		a.mu.Unlock()
		if warned {
			a.notifyMCPNavigationWarning(warning)
		}
		a.pushState()
	})
	page.OnDOMReady(func() {
		a.mu.Lock()
		a.markReadyLocked(p)
		a.mu.Unlock()
		a.pushState()
	})
	page.OnDidFinishLoad(func() {
		a.mu.Lock()
		a.markNavSucceededLocked(p)
		a.finishManualNavLocked(p)
		a.mu.Unlock()
		a.pushState()
	})
	page.OnDidFailLoad(func(e *mygo.LoadError) {
		a.mu.Lock()
		a.markNavFailedLocked(p, e)
		a.clearManualNavLocked(p)
		a.mu.Unlock()
		a.pushState()
	})
	page.OnDidNavigate(func(u string) {
		a.mu.Lock()
		var targets []followTarget
		var nav string
		var warning navigationWarning
		var warned bool
		var navWarning navigationWarning
		view := p.view
		if !p.closed {
			prevURL := p.url
			p.url = u
			a.markNavCommittedLocked(p, u)
			if p.isPrimary && !sameDocumentURL(prevURL, u) {
				a.recordFlowNavigationLocked(u)
			}
			warning, warned = a.updatePageNavigationWarningsLocked(p, u)
			select {
			case p.navSignal <- struct{}{}:
			default:
			}
			if p.isPrimary {
				targets = a.followTargets(p, u)
			} else if !p.manualNav {
				// This page navigated; any replay that was expected to cause
				// it has landed, so follow may act on the next primary move.
				p.navPendingAt = time.Time{}
				if p.pendingNav != "" && sameFollowURL(p.pendingNav, u) {
					p.pendingNav = ""
				} else {
					nav = a.reconcileNavLocked(p, false)
					if nav != "" && len(p.navWarnings) > 0 {
						navWarning = p.navWarnings[0]
					}
				}
			}
		}
		a.mu.Unlock()
		if warned {
			a.notifyMCPNavigationWarning(warning)
		}
		for _, t := range targets {
			a.notifyMCPNavigationWarning(t.warning)
			t.view.Page().LoadURL(t.url)
		}
		if nav != "" && view != nil {
			a.notifyMCPNavigationWarning(navWarning)
			view.Page().LoadURL(nav)
		}
		a.pushState()
	})
}

// cleanup clears each page's session data and destroys its view. A failure
// leaves the task in cleanup-error, which blocks new tasks.
func (a *app) cleanup(pages []*pageRecord, lang string) {
	a.mu.Lock()
	if len(a.order) > 0 {
		a.lastCanvasLayout = a.canvasLayoutsLocked()
	}
	a.mu.Unlock()
	var failed bool
	for _, p := range pages {
		a.mu.Lock()
		if !p.closed {
			p.closed = true
			p.queue.close()
		}
		session := p.session
		view := p.view
		a.mu.Unlock()

		if session != nil {
			if err := session.ClearData(mygo.SiteDataAll); err != nil {
				failed = true
			}
		}
		if view != nil {
			view.Destroy()
		}
	}
	a.mu.Lock()
	// Detach the recorder (its goroutine flushes the script and writes the
	// summary asynchronously) and cancel any in-flight replay before the page
	// map is cleared.
	a.stopRecordingLocked()
	if rp := a.replay; rp != nil {
		if rp.active {
			rp.cancel()
		}
		a.replay = nil
	}
	a.pages = map[string]*pageRecord{}
	a.order = nil
	a.activeID = ""
	a.primaryID = ""
	a.cancel = nil
	a.taskViewMode = ""
	a.taskPrimaryOnly = false
	a.taskSyncDelay = 0
	// Drop the previous task's result notice so a stale screenshot path does
	// not linger in the footer after stop; the recorder's save notice (if any)
	// lands afterwards as a fresh result. Clear the tag/path/key too, so a replay
	// finishing concurrently cannot resurrect its result over this reset.
	a.clearNoticeLocked()
	// A batch goroutine may outlive the task (capture timeouts); release its
	// busy flags so the next task's buttons are not disabled by a dead batch.
	a.shotBusy = false
	if failed {
		a.status = "cleanup-error"
		a.message = trLang(lang, "err.cleanupFailed")
	} else {
		a.status = "idle"
		a.message = ""
	}
	a.mu.Unlock()
	a.invalidate()
}

// snapshot builds the panel state under the lock.
func (a *app) snapshot() appState {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := appState{
		Status:          a.status,
		ActiveID:        a.activeID,
		Message:         a.message,
		Notice:          a.notice,
		NoticeKey:       a.noticeKey,
		NoticeArgs:      append([]any(nil), a.noticeArgs...),
		NoticeKind:      a.noticeKind,
		NoticePath:      a.noticePath,
		NoticePathIsDir: a.noticePathIsDir,
		ShotBusy:        a.shotBusy,
		Pages:           make([]pageState, 0, len(a.order)),
		Errors:          []syncError{},
		SyncDelayMs:     float64(a.taskSyncDelay) / float64(time.Millisecond),
		ViewMode:        a.taskViewMode,
		PrimaryOnly:     a.taskPrimaryOnly,
	}
	for _, id := range a.order {
		p := a.pages[id]
		if p == nil {
			continue
		}
		pending := 0
		if p.queue != nil {
			pending = p.queue.len()
		}
		if p.replaying {
			pending++
		}
		syncing := p.status == "ready" && pending > 0
		ps := pageState{
			ID: p.id, Name: p.name, URL: p.url, Status: p.status,
			SyncOn: p.syncOn, IsPrimary: p.isPrimary, Error: p.lastError, NavError: p.navError, NetworkError: p.networkError,
			ResW: p.resW, ResH: p.resH, Syncing: syncing, Pending: pending,
			Warnings:         cloneNavigationWarnings(p.navWarnings),
			simulatedOffline: p.simulatedOffline,
		}
		// A follower is diverged when the primary's current page maps onto it as
		// a URL it is not on. Pages that are mid-navigation, queued, paused or
		// explicitly moved are not flagged: they are visibly busy or already
		// explained elsewhere.
		if primary := a.pages[a.primaryID]; primary != nil && !primary.closed &&
			!p.isPrimary && p.syncOn && p.status == "ready" && p.pendingNav == "" && p.queue != nil && pending == 0 {
			if want := mapNavigation(primary.base, p.base, primary.url); want != "" && !sameFollowURLNormalized(want, p.url) {
				ps.Diverged = true
				ps.Expected = want
			}
		}
		st.Pages = append(st.Pages, ps)
		if p.lastError != nil {
			st.Errors = append(st.Errors, *p.lastError)
		}
	}
	if r := a.rec; r != nil {
		st.Recording = true
		st.RecordSteps = r.seq
		st.RecordDialogs = r.dialogSeq
		st.RecordDir = r.dir
	}
	if rp := a.replay; rp != nil {
		st.Replay = &replayState{Active: rp.active, Done: rp.done, Total: rp.total, Skipped: rp.skipped, Failed: rp.failed, Error: rp.err}
	}
	st.Verification = a.verification
	st.VerifyBusy = a.verificationBusy
	return st
}

// pushState redraws the native panel. Page handlers call it off the main
// thread; Invalidate is safe from any goroutine.
func (a *app) pushState() {
	a.invalidate()
}

// invalidate redraws the window when one exists (tests run without a window).
func (a *app) invalidate() {
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *app) runtimeURLDraft(id, current string) *urlDraft {
	if a.urlDrafts == nil {
		a.urlDrafts = map[string]*urlDraft{}
	}
	d := a.urlDrafts[id]
	if d == nil {
		d = &urlDraft{value: current, seen: current}
		a.urlDrafts[id] = d
		return d
	}
	if d.seen != current {
		if d.value == d.seen {
			d.value = current
		}
		d.seen = current
	}
	return d
}

func (a *app) validateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s", a.tr("err.urlInvalid"))
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%s", a.tr("err.urlScheme"))
	}
	if u.Host == "" {
		return fmt.Errorf("%s", a.tr("err.urlHost"))
	}
	if u.User != nil {
		return fmt.Errorf("%s", a.tr("err.urlCreds"))
	}
	return nil
}

// originOf returns the scheme://host[:port] prefix used as a variant base. It
// normalizes the way browsers report origins (lowercase host, no default port)
// so a configured URL like https://EXAMPLE.com:443 still matches the URL the
// web view reports after navigating.
func originOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if port == "" || (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		return u.Scheme + "://" + host
	}
	return u.Scheme + "://" + host + ":" + port
}
