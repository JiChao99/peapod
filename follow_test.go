package main

import (
	"encoding/json"
	"testing"
	"time"
)

func TestMapNavigation(t *testing.T) {
	cases := []struct {
		primaryBase, followerBase, raw, want string
	}{
		{"https://a.com", "https://b.com", "https://a.com/step2?x=1#top", "https://b.com/step2?x=1#top"},
		{"https://a.com", "https://b.com", "https://a.com", "https://b.com"},
		{"https://a.com", "https://b.com", "https://a.com?q=1", "https://b.com?q=1"},
		{"https://a.com", "https://b.com", "https://a.com#frag", "https://b.com#frag"},
		{"http://a.com:8080", "http://b.com:9090", "http://a.com:8080/x", "http://b.com:9090/x"},
		// Same host, different path prefix (template-style bases).
		{"https://x.com/en", "https://x.com/de", "https://x.com/en/shop?x=1", "https://x.com/de/shop?x=1"},
		{"https://x.com/en", "https://x.com/de", "https://x.com/en", "https://x.com/de"},
		// Query variants remain page-specific while other query values follow,
		// keeping the primary's pair order and raw encoding.
		{"https://x.com/?lang=0", "https://x.com/?lang=2", "https://x.com/home", "https://x.com/home?lang=2"},
		{"https://x.com/?lang=0", "https://x.com/?lang=2", "https://x.com/shop?page=2&lang=0#top", "https://x.com/shop?page=2&lang=2#top"},
		{"https://x.com/en?lang=0", "https://x.com/tr?lang=2", "https://x.com/en/shop?filter=hot", "https://x.com/tr/shop?filter=hot&lang=2"},
		{"https://a.com/?lang=en", "https://b.com/?lang=tr", "https://a.com/home", "https://b.com/home?lang=tr"},
		// Stray escapes url.ParseQuery rejects still pass through verbatim.
		{"https://x.com/?lang=0", "https://x.com/?lang=2", "https://x.com/s?q=100%&lang=0", "https://x.com/s?q=100%&lang=2"},
		// A variant key only the follower configured still wins over the primary's value.
		{"https://x.com", "https://x.com/?lang=2", "https://x.com/s?lang=9", "https://x.com/s?lang=2"},
		// Multi-value variant keys are replaced as a whole.
		{"https://x.com/?tag=a&tag=b", "https://x.com/?tag=c", "https://x.com/s?tag=a&tag=b&page=1", "https://x.com/s?page=1&tag=c"},
		// A page that never configured the variant key keeps none on follow.
		{"https://x.com/?lang=0", "https://x.com", "https://x.com/s?lang=0&page=1", "https://x.com/s?page=1"},
		// Outside the primary's variant space: no follow.
		{"https://a.com", "https://b.com", "https://elsewhere.com/x", ""},
		{"https://a.com", "https://b.com", "https://a.com.evil.com/x", ""},
		{"https://x.com/?lang=0", "https://x.com/?lang=2", "https://elsewhere.com/home", ""},
		{"https://x.com/en?lang=0", "https://x.com/tr?lang=2", "https://x.com/english/home", ""},
		{"https://x.com/en", "https://x.com/de", "https://x.com/english/x", ""},
		{"", "https://b.com", "https://a.com/x", ""},
	}
	for _, c := range cases {
		if got := mapNavigation(c.primaryBase, c.followerBase, c.raw); got != c.want {
			t.Errorf("mapNavigation(%q, %q, %q) = %q, want %q",
				c.primaryBase, c.followerBase, c.raw, got, c.want)
		}
	}
}

func followFixture() (*app, *pageRecord) {
	a := newApp()
	a.status = "running"
	primary := &pageRecord{id: "p1", base: "https://a.com", url: "https://a.com/step2", isPrimary: true}
	f1 := &pageRecord{id: "p2", base: "https://b.com", url: "https://b.com/step1", syncOn: true, status: "ready", queue: newOpQueue(0)}
	f2 := &pageRecord{id: "p3", base: "https://c.com", url: "https://c.com/step1", syncOn: true, status: "ready", queue: newOpQueue(0)}
	a.pages = map[string]*pageRecord{"p1": primary, "p2": f1, "p3": f2}
	a.order = []string{"p1", "p2", "p3"}
	a.primaryID = "p1"
	return a, primary
}

func TestFollowTargets(t *testing.T) {
	a, primary := followFixture()
	targets := a.followTargets(primary, "https://a.com/step2")
	if len(targets) != 2 {
		t.Fatalf("got %d targets, want 2", len(targets))
	}
	if targets[0].url != "https://b.com/step2" || targets[1].url != "https://c.com/step2" {
		t.Errorf("targets = %q, %q", targets[0].url, targets[1].url)
	}
}

func TestFollowTargetsSkips(t *testing.T) {
	cases := []struct {
		name  string
		setup func(a *app)
	}{
		{"not running", func(a *app) { a.status = "starting" }},
		{"sync off", func(a *app) { a.pages["p2"].syncOn = false; a.pages["p3"].syncOn = false }},
		{"paused", func(a *app) { a.pages["p2"].status = "paused"; a.pages["p3"].status = "paused" }},
		{"closed", func(a *app) { a.pages["p2"].closed = true; a.pages["p3"].closed = true }},
		{"already at target", func(a *app) {
			a.pages["p2"].url = "https://b.com/step2"
			a.pages["p3"].url = "https://c.com/step2"
		}},
		{"replay queued", func(a *app) {
			a.pages["p2"].queue.push(operation{Type: "click"})
			a.pages["p3"].queue.push(operation{Type: "click"})
		}},
		{"replay may navigate", func(a *app) {
			a.pages["p2"].navPendingAt = time.Now()
			a.pages["p3"].navPendingAt = time.Now()
		}},
		{"outside variant space", func(a *app) {
			a.pages["p2"].base = "https://b.com"
			a.pages["p3"].base = "https://c.com"
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, primary := followFixture()
			c.setup(a)
			raw := "https://a.com/step2"
			if c.name == "outside variant space" {
				raw = "https://elsewhere.com/step2"
			}
			if targets := a.followTargets(primary, raw); len(targets) != 0 {
				t.Errorf("got %d targets, want 0", len(targets))
			}
		})
	}
}

func TestFollowTargetsMixed(t *testing.T) {
	a, primary := followFixture()
	a.pages["p2"].syncOn = false
	a.pages["p3"].navPendingAt = time.Now().Add(-2 * navFollowGrace)
	targets := a.followTargets(primary, "https://a.com/step2")
	if len(targets) != 1 || targets[0].url != "https://c.com/step2" {
		t.Fatalf("got %+v, want only p3", targets)
	}
}

func TestEnqueueOpMarksNavPending(t *testing.T) {
	a := newApp()
	p := &pageRecord{id: "p2", syncOn: true, status: "ready", queue: newOpQueue(0)}
	a.enqueueOp(p, operation{Type: "scroll", Anchor: anchor{Type: "css", Selector: "body"}})
	if !p.navPendingAt.IsZero() {
		t.Error("scroll must not mark nav pending")
	}
	a.enqueueOp(p, operation{Type: "click", Anchor: anchor{Type: "id", Selector: "next"}, Value: json.RawMessage(`""`)})
	if p.navPendingAt.IsZero() {
		t.Error("click must mark nav pending")
	}
}

func TestBuildRequestSetsBases(t *testing.T) {
	a := newApp()
	a.addPage()
	a.configs[0].url = "https://a.com/start"
	a.configs[1].url = "http://b.com:8080/start"
	req, err := a.buildRequest()
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	if req.pages[0].base != "https://a.com" {
		t.Errorf("primary base = %q", req.pages[0].base)
	}
	if req.pages[1].base != "http://b.com:8080" {
		t.Errorf("follower base = %q", req.pages[1].base)
	}
	if req.pages[2].base != "https://a.com" {
		t.Errorf("inheriting follower base = %q", req.pages[2].base)
	}
}

func TestOriginOfNormalizes(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://EXAMPLE.com:443/start", "https://example.com"},
		{"http://Example.COM:80/x", "http://example.com"},
		{"https://Example.com:8443/x", "https://example.com:8443"},
		{"http://[::1]:8099/x", "http://[::1]:8099"},
		{"https://a.com/start", "https://a.com"},
	}
	for _, c := range cases {
		if got := originOf(c.in); got != c.want {
			t.Errorf("originOf(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFirstPathSeg(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://x.com/en-us/docs/intro", "en-us"},
		{"https://x.com/zh-cn/", "zh-cn"},
		{"https://x.com/", ""},
		{"https://x.com", ""},
		{"https://x.com/en-us?q=1", "en-us"},
		{"https://x.com/a/b/c", "a"},
	}
	for _, c := range cases {
		if got := firstPathSeg(c.in); got != c.want {
			t.Errorf("firstPathSeg(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestInferPlainBases(t *testing.T) {
	cases := []struct {
		name string
		urls []string
		want []string
	}{
		{
			// Same-origin path variants: the divergent first segment becomes the base.
			"locale variants",
			[]string{"https://x.com/en-us/docs", "https://x.com/zh-cn/docs", "https://x.com/ja-jp/docs"},
			[]string{"https://x.com/en-us", "https://x.com/zh-cn", "https://x.com/ja-jp"},
		},
		{
			// All pages mirror one URL: origin-only base, full mirroring preserved.
			"identical urls",
			[]string{"https://x.com/docs/intro", "https://x.com/docs/intro"},
			[]string{"https://x.com", "https://x.com"},
		},
		{
			// Different query values become per-page variants.
			"query variants",
			[]string{"https://x.com/?lang=0", "https://x.com/?lang=2"},
			[]string{"https://x.com?lang=0", "https://x.com?lang=2"},
		},
		{
			// Identical query values across pages are not variants: full mirroring.
			"shared query values",
			[]string{"https://x.com/?lang=0", "https://x.com/?lang=0"},
			[]string{"https://x.com", "https://x.com"},
		},
		{
			// A page without the variant key keeps an origin-only base.
			"query variant absent on one page",
			[]string{"https://x.com/?lang=0", "https://x.com/?lang=2", "https://x.com/"},
			[]string{"https://x.com?lang=0", "https://x.com?lang=2", "https://x.com"},
		},
		{
			// Path and query variants combine in one base.
			"path and query variants",
			[]string{"https://x.com/en?lang=0", "https://x.com/de?lang=2"},
			[]string{"https://x.com/en?lang=0", "https://x.com/de?lang=2"},
		},
		{
			// Same first segment across pages: still origin-only (no variant to swap).
			"shared first segment",
			[]string{"https://x.com/docs/a", "https://x.com/docs/b"},
			[]string{"https://x.com", "https://x.com"},
		},
		{
			// Different hosts keep origin bases (host swap already preserves path).
			"different hosts",
			[]string{"https://a.com/en-us/p", "https://b.com/zh-cn/p"},
			[]string{"https://a.com", "https://b.com"},
		},
		{
			// A root page among variants has no prefix of its own.
			"root among variants",
			[]string{"https://x.com/en-us/p", "https://x.com/zh-cn/p", "https://x.com/"},
			[]string{"https://x.com/en-us", "https://x.com/zh-cn", "https://x.com"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := inferPlainBases(c.urls)
			for i := range c.want {
				if got[i] != c.want[i] {
					t.Errorf("base[%d] = %q, want %q", i, got[i], c.want[i])
				}
			}
		})
	}
}

func TestBuildRequestPreservesPathVariants(t *testing.T) {
	a := newApp()
	a.addPage()
	a.configs[0].url = "https://x.com/en-us/docs"
	a.configs[1].url = "https://x.com/zh-cn/docs"
	a.configs[2].url = "https://x.com/ja-jp/docs"
	req, err := a.buildRequest()
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	want := []string{"https://x.com/en-us", "https://x.com/zh-cn", "https://x.com/ja-jp"}
	for i, w := range want {
		if req.pages[i].base != w {
			t.Errorf("page %d base = %q, want %q", i, req.pages[i].base, w)
		}
	}
	// A primary move within its variant maps each follower onto its OWN variant,
	// never copying the primary's en-us path.
	got := mapNavigation(req.pages[0].base, req.pages[1].base, "https://x.com/en-us/products?q=1")
	if got != "https://x.com/zh-cn/products?q=1" {
		t.Errorf("follower mapped to %q, want its own zh-cn variant", got)
	}
}

func TestBuildRequestPreservesQueryVariants(t *testing.T) {
	a := newApp()
	a.configs = a.configs[:2]
	a.configs[0].url = "https://example.com/?lang=0"
	a.configs[1].url = "https://example.com/?lang=2"

	req, err := a.buildRequest()
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	if req.pages[0].url != "https://example.com/?lang=0" ||
		req.pages[1].url != "https://example.com/?lang=2" {
		t.Fatalf("configured URLs changed: %q, %q", req.pages[0].url, req.pages[1].url)
	}
	if got := mapNavigation(req.pages[0].base, req.pages[1].base, "https://example.com/home"); got != "https://example.com/home?lang=2" {
		t.Errorf("query variant follow after redirect = %q", got)
	}
	if got := mapNavigation(req.pages[0].base, req.pages[1].base, "https://example.com/home?page=3&lang=0"); got != "https://example.com/home?page=3&lang=2" {
		t.Errorf("query variant follow with route query = %q", got)
	}
}

func TestFollowKeepsFollowerSelfNavigationQueryVariants(t *testing.T) {
	// With query variants the mapped target re-encodes the query while the
	// follower's own replay lands on the site's query order. Both address the
	// same page, so follow must not clobber the self-navigation with a reload.
	a := newApp()
	a.status = "running"
	primary := &pageRecord{id: "p1", base: "https://x.com?lang=0", url: "https://x.com/shop?page=2&lang=0", isPrimary: true}
	f := &pageRecord{id: "p2", base: "https://x.com?lang=2", url: "https://x.com/?lang=2", syncOn: true, status: "ready", queue: newOpQueue(0)}
	a.pages = map[string]*pageRecord{"p1": primary, "p2": f}
	a.order = []string{"p1", "p2"}
	a.primaryID = "p1"

	f.navPendingAt = time.Now()
	a.followTargets(primary, "https://x.com/shop?page=2&lang=0")
	if f.pendingNav != "https://x.com/shop?page=2&lang=2" {
		t.Fatalf("pendingNav = %q, want the follower's own variant", f.pendingNav)
	}
	// The follower's replay commits the same page with the site's query order.
	f.navPendingAt = time.Time{}
	f.url = "https://x.com/shop?lang=2&page=2"
	if nav := a.reconcileNavLocked(f, false); nav != "" {
		t.Errorf("reordered self-navigation must not be clobbered, got %q", nav)
	}
	// A later primary move to the same page must also skip the follower.
	if targets := a.followTargets(primary, "https://x.com/shop?page=2&lang=0"); len(targets) != 0 {
		t.Errorf("follower already at target (reordered query), got %+v", targets)
	}
}

func TestWaitNavCommitAcceptsReorderedQuery(t *testing.T) {
	a, _ := followFixture()
	f := a.pages["p2"]
	f.url = "https://b.com/s?lang=2&page=2"
	start := time.Now()
	a.waitNavCommit(f, "https://b.com/s?page=2&lang=2", time.Now().Add(500*time.Millisecond))
	if elapsed := time.Since(start); elapsed > 250*time.Millisecond {
		t.Errorf("waitNavCommit stalled on a reordered query: %v", elapsed)
	}
}

func TestFollowKeepsFollowerSelfNavigation(t *testing.T) {
	// The follower replays the click and navigates itself to its own variant.
	// Navigation follow's saved destination must match that self-navigation so it
	// clears instead of clobbering the follower back to the primary's variant.
	a := newApp()
	a.status = "running"
	primary := &pageRecord{id: "p1", base: "https://x.com/en-us", url: "https://x.com/en-us/docs", isPrimary: true}
	f := &pageRecord{id: "p2", base: "https://x.com/zh-cn", url: "https://x.com/zh-cn/docs", syncOn: true, status: "ready", queue: newOpQueue(0)}
	a.pages = map[string]*pageRecord{"p1": primary, "p2": f}
	a.order = []string{"p1", "p2"}
	a.primaryID = "p1"

	// Primary clicks a link; the follower is busy replaying it, so follow defers.
	f.navPendingAt = time.Now()
	a.followTargets(primary, "https://x.com/en-us/products")
	if f.pendingNav != "https://x.com/zh-cn/products" {
		t.Fatalf("pendingNav = %q, want the follower's own variant", f.pendingNav)
	}
	// The follower's own replay commits its variant URL: the deferred target equals
	// it, so nothing is left to override the self-navigation.
	f.navPendingAt = time.Time{}
	f.url = "https://x.com/zh-cn/products"
	if nav := a.reconcileNavLocked(f, false); nav != "" {
		t.Errorf("self-navigation must not be clobbered, reconcile returned %q", nav)
	}
}

func TestFollowTargetsRemembersPendingNav(t *testing.T) {
	a, primary := followFixture()
	f := a.pages["p2"]
	f.replaying = true
	targets := a.followTargets(primary, "https://a.com/step2")
	if len(targets) != 1 || targets[0].url != "https://c.com/step2" {
		t.Fatalf("busy follower must be skipped, got %+v", targets)
	}
	if f.pendingNav != "https://b.com/step2" {
		t.Errorf("pendingNav = %q, want remembered destination", f.pendingNav)
	}
}

func TestFollowTargetsClearsPendingNavAtTarget(t *testing.T) {
	a, primary := followFixture()
	f := a.pages["p2"]
	f.pendingNav = "https://b.com/step2"
	f.url = "https://b.com/step2"
	a.followTargets(primary, "https://a.com/step2")
	if f.pendingNav != "" {
		t.Errorf("pendingNav should clear once at target, got %q", f.pendingNav)
	}
}

func TestFinishReplayReconciles(t *testing.T) {
	a, _ := followFixture()
	f := a.pages["p2"]

	// Non-navigating replay reconciles a skipped destination immediately.
	f.replaying = true
	f.pendingNav = "https://b.com/step2"
	a.finishReplay(f, operation{Type: "input"})
	if f.replaying {
		t.Error("replaying flag not cleared")
	}
	if f.pendingNav != "" {
		t.Errorf("input replay should reconcile, pendingNav = %q", f.pendingNav)
	}

	// A navigating replay within the grace window defers to its own navigation.
	f.replaying = true
	f.pendingNav = "https://b.com/step3"
	f.navPendingAt = time.Now()
	a.finishReplay(f, operation{Type: "click"})
	if f.pendingNav != "https://b.com/step3" {
		t.Errorf("click within grace should defer, pendingNav = %q", f.pendingNav)
	}

	// Once the grace expires the skipped destination is reconciled.
	f.navPendingAt = time.Now().Add(-2 * navFollowGrace)
	a.finishReplay(f, operation{Type: "click"})
	if f.pendingNav != "" {
		t.Errorf("click after grace should reconcile, pendingNav = %q", f.pendingNav)
	}
}

func TestFollowTargetsClearsPendingNavWhenUnmappable(t *testing.T) {
	a, primary := followFixture()
	f := a.pages["p2"]
	f.pendingNav = "https://b.com/step2"
	a.followTargets(primary, "https://elsewhere.com/x")
	if f.pendingNav != "" {
		t.Errorf("unmappable primary URL must clear pendingNav, got %q", f.pendingNav)
	}
}

func TestFollowTargetsRetainsPendingNavWhenBusyAtTarget(t *testing.T) {
	a, primary := followFixture()
	f := a.pages["p2"]
	f.replaying = true
	f.url = "https://b.com/step1"
	f.pendingNav = "https://b.com/step2"
	// Primary goes Back to /step1, mapping onto the follower's current URL while
	// its replay is still in flight: the latest target must be retained.
	a.followTargets(primary, "https://a.com/step1")
	if f.pendingNav != "https://b.com/step1" {
		t.Errorf("busy follower must retain the latest target, got %q", f.pendingNav)
	}
}

func TestFollowTargetsEnqueuesNavBarrier(t *testing.T) {
	a, primary := followFixture()
	f := a.pages["p2"]
	f.replaying = true
	a.followTargets(primary, "https://a.com/step2")
	if f.pendingNav != "https://b.com/step2" {
		t.Fatalf("pendingNav = %q, want remembered destination", f.pendingNav)
	}
	if op, ok := f.queue.pop(); !ok || op.Type != navBarrier {
		t.Errorf("queued op = %q (ok=%v), want navBarrier", op.Type, ok)
	}
}

func TestFinishReplayDefersNavigatingInput(t *testing.T) {
	a, _ := followFixture()
	f := a.pages["p2"]
	f.replaying = true
	f.pendingNav = "https://b.com/step2"
	f.navPendingAt = time.Now()
	// input/change/select may navigate too, so they get the same grace as click.
	a.finishReplay(f, operation{Type: "input"})
	if f.pendingNav != "https://b.com/step2" {
		t.Errorf("input within grace must defer, pendingNav = %q", f.pendingNav)
	}
}

func TestReconcileNavLockedEligibility(t *testing.T) {
	a, _ := followFixture()
	f := a.pages["p2"]
	f.pendingNav = "https://b.com/step2"

	f.syncOn = false
	if nav := a.reconcileNavLocked(f, false); nav != "" {
		t.Errorf("sync-off follower must not auto-navigate, got %q", nav)
	}
	f.syncOn = true
	f.status = "paused"
	if nav := a.reconcileNavLocked(f, false); nav != "" {
		t.Errorf("paused follower must not auto-navigate, got %q", nav)
	}
	f.status = "ready"
	f.queue.push(operation{Type: "click"})
	if nav := a.reconcileNavLocked(f, false); nav != "" {
		t.Errorf("busy queue must defer reconciliation, got %q", nav)
	}
	f.queue.pop()
	if nav := a.reconcileNavLocked(f, false); nav != "https://b.com/step2" {
		t.Errorf("eligible follower should reconcile, got %q", nav)
	}
	if f.pendingNav != "" {
		t.Errorf("pendingNav should clear after reconcile, got %q", f.pendingNav)
	}
}

func TestApplyNavBarrierReconcilesAfterGrace(t *testing.T) {
	a, _ := followFixture()
	f := a.pages["p2"]
	f.pendingNav = "https://b.com/step2"
	f.navPendingAt = time.Now().Add(-2 * navFollowGrace)
	a.applyNavBarrier(f)
	if f.pendingNav != "" {
		t.Errorf("barrier should reconcile after grace, pendingNav = %q", f.pendingNav)
	}
}

func TestReplayWorkerAppliesBarrierBeforeOps(t *testing.T) {
	a, _ := followFixture()
	f := a.pages["p2"]
	f.pendingNav = "https://b.com/step2"
	f.navPendingAt = time.Now().Add(-2 * navFollowGrace)
	f.queue.push(operation{Type: navBarrier})
	f.queue.push(operation{Type: "input", Anchor: anchor{Type: "id", Selector: "x"}})
	f.queue.close()
	a.replayWorker(f)
	if f.pendingNav != "" {
		t.Errorf("barrier must reconcile before queued ops, pendingNav = %q", f.pendingNav)
	}
}
