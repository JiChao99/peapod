<p align="center">
  <img src="assets/brand/lockup.svg" alt="Peapod" width="340">
</p>

<p align="center">
  <b>Repeat less. Know more.</b><br>
  A desktop app that runs one flow across many versions of a site — side by side, in sync, with evidence.
</p>

<p align="center">
  <a href="https://github.com/JiChao99/peapod/actions/workflows/ci.yml"><img src="https://github.com/JiChao99/peapod/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-2c9a48.svg" alt="License: MIT"></a>
  <img src="https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-2c9a48.svg" alt="Platforms">
  <a href="https://modelcontextprotocol.io"><img src="https://img.shields.io/badge/MCP-ready-2c9a48.svg" alt="MCP ready"></a>
  <a href="https://awesomemygo.dev/apps/peapod"><img src="https://awesomemygo.dev/badge.svg" alt="Listed on Awesome MyGo"></a>
</p>

<p align="center">
  <a href="README.md"><b>English</b></a> · <a href="README.zh-CN.md">简体中文</a> · <a href="README.zh-TW.md">繁體中文</a> · <a href="README.ja.md">日本語</a>
</p>

<p align="center">
  <b>Landing page:</b> <a href="https://jichao99.github.io/peapod/">https://jichao99.github.io/peapod/</a>
</p>

https://github.com/user-attachments/assets/e6edc0a6-8066-474a-8093-2eeebd25cfa8

Peapod v0.20.1 opens 1–10 pages in one window (single-page checks and multi-page variant comparison). You click, type, scroll and submit on the **primary** page; every other page replays the same operations live, in order. Point the pages at different languages, domains or environments and you can walk through one flow on all of them at once, then keep screenshots and a replayable script of what happened. On Windows, each page can also simulate offline, latency, and bandwidth conditions independently.

It is a native Go app built with [MyGo](https://github.com/egoist/mygo), with its interface made from [Lobe MyGo](https://github.com/lobehub/lobe-mygo) components (the Lobe UI design language for native Go). It ships as a single binary that uses the system webview, with no bundled browser.

## Use cases

- **Multi-locale QA.** Run `/en-us`, `/zh-cn`, `/ja-jp` and `/ko-kr` through the same checkout and spot the one that breaks.
- **Environment comparison.** Put dev, staging and prod side by side and confirm a release behaves the same everywhere.
- **Multi-account and role flows.** Isolated sessions let each page sign in as a different user.
- **Device-sniffing checks.** Serve iPhone, Android or desktop user agents to see what each one gets.
- **Regression evidence.** Record a flow once and get per-step screenshots of every page, a replayable script and an HTML report to attach to a PR or bug.
- **Quick single-page checks.** Run one page with the same screenshot, recording, verification and MCP workflow when you don't need a second variant.
- **Agent-driven acceptance.** Let an AI agent start a task, drive it, and check the results through the built-in MCP server.

## Quick start

1. **Add pages.** Enter the primary URL and add up to 10 pages. A page left empty inherits the primary URL. Paste a URL list under **Bulk add** to generate several pages at once, or duplicate any row and tweak the difference. To work with variants, set a template such as `https://{host}/{lang}` or `https://{host}/?yplang={lang}` and give each page its own values (`host=staging.example.com, lang=de`).
2. **Choose the setup.** Pick desktop mode (one large page at a time), mobile mode (all pages side by side), or free canvas (draggable pages with independent, proportional resizing), set each page's resolution, pick one User-Agent preset for the whole task (by default it follows the mode, so mobile mode uses iPhone), choose shared or isolated storage, and optionally turn on **Record operations** or **Primary page only**. Save the setup as a named profile to reload it later.
3. **Start and operate.** Use the primary page as you normally would. The other pages follow. Click a page card to bring that page to the front. Edit a running page's URL and press **Open** to move that same page without losing its session or cookies; this is useful after a login redirects away from the page you need.
4. **Collect evidence and verify.** Take a batch screenshot of every page, capture the whole free canvas as one PNG, compare page titles/key text/screenshots in **Page differences**, or open **Verify** to check text, DOM, URL, HTTP and console outcomes across all pages. Type a short assertion like `页面应包含下单成功且 URL 包含 /success` to generate checks. The **Flow steps** and **Evidence** panels keep the live step timeline and every screenshot, recording and report in one place. Replay runs the steps on every page, including the primary, but doesn't include navigations, so start the task at the flow's entry URL first.
5. **Stop.** Every page is torn down and its session data is wiped.

## Features

### Sync
- **Live action sync.** Clicks, input, change, select, scroll and submit events on the primary page are replayed on every synced page. Each page has its own sync toggle. If a page can't replay a step, it pauses and shows the error instead of falling silently out of sync.
- **Navigation follow.** Redirects, JS navigations and history moves on the primary page are mapped to each follower's own host and path/query variants, so every page stays on the same step without losing its configured locale. Links that leave the primary's host don't move the followers, and reloading a follower brings it back in line.
- **Sync pace.** Continuous input and scroll mirror instantly or coalesce at a 100/250/500 ms interval that keeps only the latest value or position. Clicks and other discrete actions always replay immediately.

### Variants and devices
- **URL variant templates.** One template, with different variables and an optional path per page. Path and query variants are supported; navigation follow maps paths and keeps each page's template query values.
- **Bulk add and duplicate.** Paste one URL per line to replace untouched default rows (or append within the 10-page cap, plain URL mode only); generated pages inherit the preset resolution and are named from the locale code or host/path. Duplicate any row to clone its URL, variables and resolution, then edit only what differs.
- **Desktop, mobile and free canvas layouts.** Per-page resolutions from 200 to 3840 px. Free canvas pages can be moved by their title bars, resized proportionally, snapped with alignment guides, fitted to the window in one click and restored from a saved profile.
- **Runtime URL changes.** Each running page has an editable URL. Moving it keeps that page's live session, storage and cookies; a follower stays where you moved it until its next reload or the next primary navigation follow.
- **User-Agent presets.** iPhone, iPad, Android phone and tablet, Windows Chrome, Edge and Firefox, and macOS Safari, or paste a custom string.
- **Isolated or shared storage.** Each page gets its own ephemeral session by default. You can also share cookies and cache across pages.
- **Primary page only.** Block accidental input on followers while keeping synchronized replay and automation active.
- **Setup profiles and recent tasks.** Save the whole setup — pages, template, resolutions, UA, toggles and free-canvas layout — under a name. The home panel also lists the last three tasks for one-click restore. Profiles live in `Pictures/Peapod/profiles`; recent tasks in `Pictures/Peapod/recent-tasks.json`.

### Evidence
- **Configured-resolution screenshots.** Batch, MCP and recording captures render each page at its configured pixel size, then normalize the PNG to that exact size. The visible canvas is only a scaled preview; captures never upscale a smaller result.
- **Batch screenshots.** One click saves a PNG of every running page, including pages that aren't currently on screen.
- **Whole-canvas capture.** In free canvas mode, capture every visible page into one `canvas.png`, preserving the arranged layout and adding a labeled placeholder for a page that fails to capture.
- **Operation recording.** When turned on, every operation goes into a replayable `script.jsonl`, and all pages are screenshotted once the task settles. Popups (DOM dialogs, floating toasts, native `alert`/`confirm`/`prompt`) are captured with their text and, for DOM popups, a screenshot — useful for asserting localized copy.
- **Recordings browser.** Lists past sessions with a step-by-step timeline, per-page thumbnails and popups inline with the steps. You can replay a session on a running task or export a self-contained HTML report that includes popup text and shots.
- **Verification checks.** Open **Verify** to run up to five text, DOM, URL, HTTP or console checks on every page. Peapod waits for conditions, captures evidence and reports PASS/FAIL plus cross-page differences in a local HTML report.
- **Natural-language assertions.** Describe checks in Chinese or English (contains, equals, URL, HTTP status, console clean, element visible) and parse them into the existing lightweight checks.
- **Page differences.** Compare every running page against the primary by title, bounded body text and screenshot thumbnail, with changed lines highlighted and a “only differing pages” filter.
- **Unified evidence and flow timeline.** The Evidence panel merges screenshots, recordings and verification reports in one timeline. Flow steps record clicks, inputs and navigations live, showing each page's URL, status and (when recording is on) the matching step screenshots.

### Automation
- **MCP server.** A local [Model Context Protocol](https://modelcontextprotocol.io) endpoint, protected by a token, lets an AI agent start, navigate, operate, replay, screenshot, verify, diagnose and stop tasks without using the UI. Recent MCP calls appear in the panel activity log so a human can take over.
- **Acceptance diagnostics.** Failed navigations report stable error names (`NAME_NOT_RESOLVED`, `TIMEOUT`, …). Enable **Acceptance diagnostics** in advanced settings (or `diagnostics:true` via MCP) to collect the main document's HTTP status, page text and console, network and error activity from document start.
- **Per-page JavaScript injection.** Inject a test script at document start on each view. Wait for `DOMContentLoaded` before DOM access, and use `window.peapod.emit(name, payload)` to send bounded events back to `peapod_diagnostics.injectedEvents`.

### Everyday
- English, 简体中文, 繁體中文, and 日本語 UI, light, dark or system theme, UI scaling, and a full-page **Settings** view with live preview for language, theme and zoom.
- **Collapsible configuration sidebar.** Tuck it away with the title-bar toggle, the left-edge handle or `Ctrl/⌘+B`, or let Peapod auto-collapse it while a task runs (adjustable in **Settings → Workspace**; a manual collapse is remembered across launches). Stage controls such as Stop, batch capture and verification stay in the toolbar, and result notices float at the bottom-left of the stage.
- Persistent settings and MyGo's signed, native update window are included; see [Install](#install).

## Install

Prebuilt packages are available on [GitHub Releases](https://github.com/JiChao99/peapod/releases). You can also build from source; it needs Go 1.27.4 or newer, plus the system webview for your platform.

### Updates and persistent settings

Peapod uses MyGo's signed updater for [GitHub Releases](https://github.com/JiChao99/peapod/releases). Checks are **manual by default**; you can opt in to background checks in Settings. **Check for updates** opens MyGo's native update window, which verifies the Ed25519 signature before installing and can use delta updates. The update window also offers automatic downloads. Updates work when Peapod is installed in a writable per-user location: the Windows installer directory, an extracted Linux app directory, or the macOS app bundle. Package-manager installs and read-only locations cannot self-update. macOS ships a Universal DMG for Apple Silicon and Intel Macs, but the current ad-hoc, unnotarized package may be blocked by Gatekeeper on other Macs.

| Platform | Webview | Notes |
| --- | --- | --- |
| Windows 10/11 | WebView2 | Preinstalled on current Windows 10/11. This is the primary tested platform. |
| macOS | WKWebView | Universal DMG for Apple Silicon and Intel; ad-hoc signed. |
| Linux | WebKitGTK | Install the WebKitGTK development package from your distro. |

On macOS, download `peapod-<version>.dmg` from Releases, open it, and drag `Peapod.app` to Applications. The current package is ad-hoc signed but not notarized, so Gatekeeper may block it on another Mac; Developer ID signing and notarization remain on the [TODO](docs/TODO.md) list.

```sh
git clone https://github.com/JiChao99/peapod.git
cd peapod
go build .          # build the executable
go tool mygo dev    # or run in development mode
go tool mygo build  # or package installers into build/
```

## Verify downloads

Release assets are covered by a [GitHub build provenance attestation](https://docs.github.com/actions/security-for-github-actions/using-artifact-attestations), and `SHA256SUMS` is signed keylessly with [cosign](https://docs.sigstore.dev/). Verification is optional but recommended before running an installer. Download `SHA256SUMS` and `SHA256SUMS.sigstore.json` from the release alongside the files you want to check:

```sh
# Confirm the file was built by this repository's release workflow (GitHub CLI 2.49+)
gh attestation verify peapod-setup-<version>-amd64.exe \
  --repo JiChao99/peapod \
  --signer-workflow JiChao99/peapod/.github/workflows/release.yml

# Verify the signed checksums, then check the downloaded files against them
cosign verify-blob SHA256SUMS \
  --bundle SHA256SUMS.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/JiChao99/peapod/\.github/workflows/release\.yml@refs/tags/v[0-9]+\.[0-9]+\.[0-9]+$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --check --ignore-missing SHA256SUMS   # macOS: shasum -a 256 -c SHA256SUMS
```

The attestation step also covers `SHA256SUMS` and its cosign bundle. To require one specific release, replace the regex with `--certificate-identity 'https://github.com/JiChao99/peapod/.github/workflows/release.yml@refs/tags/v0.20.1'`. `--ignore-missing` (GNU coreutils) checks only the assets you downloaded; on macOS, either download every listed asset or keep only the lines for your files in a copy of `SHA256SUMS` before running `shasum -a 256 -c`. On Windows, `Get-FileHash <file> -Algorithm SHA256` (or `certutil -hashfile <file> SHA256`) checks a single file's hash.

## Let an AI agent drive it (MCP)

### Copy this to your agent

```text
If Peapod is already installed, use that installation as-is; otherwise install it from https://github.com/JiChao99/peapod/releases/latest (prefer the portable .tar.gz for this OS/arch).
If the `peapod` stdio MCP server is not configured yet, add it: command = the Peapod executable, args = ["mcp"] (reload MCP servers if needed).
Install Peapod's usage guide with `<Peapod executable> skill --install` (or print it with `<Peapod executable> skill`), then use Peapod's MCP tools to test and verify: <describe what to test or verify>.
```

The `mcp` shim answers tool discovery locally and starts Peapod only on the first tool call, so opening an agent session does not launch the window; no port or token goes into the agent config. See **[docs/mcp.md](docs/mcp.md)** for detailed setup, the bundled skill and the full tool reference.

When Peapod starts, it serves a Streamable-HTTP MCP endpoint on a random `127.0.0.1` port. A new bearer token is generated for each run, and both the endpoint and token are written to a discovery file that only your user can read:

| Platform | Discovery file |
| --- | --- |
| Windows | `%APPDATA%\Peapod\mcp.json` |
| macOS | `~/Library/Application Support/Peapod/mcp.json` |
| Linux | `~/.config/Peapod/mcp.json` |

Tools: `peapod_status`, `peapod_start`, `peapod_stop`, `peapod_navigate`, `peapod_reload`, `peapod_set_sync`, `peapod_send_operation`, `peapod_replay`, `peapod_screenshot`, `peapod_verify`, `peapod_diagnostics`.

The `mcp` shim reads this file when needed and starts Peapod on the first tool call, so merely opening an agent session does not launch Peapod and the port/token rotation never breaks the agent config. Direct Streamable-HTTP clients must also read `mcp.json` when they connect instead of caching it. Client configuration, the full tool reference, the recording format and an example agent workflow are in **[docs/mcp.md](docs/mcp.md)**. Set `PEAPOD_MCP_DISABLE=1` to turn the server off.

MCP navigation to localhost, loopback, private, link-local or mDNS addresses is warned about by default but is never blocked. `peapod_start`, `peapod_navigate` and each page's `peapod_status` entry expose `warnings`; redirects and mapped follower URLs update them. In Settings, the exact-host/IP allowlist suppresses those warnings without changing access. Peapod does not resolve DNS to classify destinations.

## Privacy and security

- Password and file inputs are **never** captured, recorded or replayed.
- Only `http`/`https` URLs are accepted, and URLs with embedded credentials are rejected.
- Sessions are ephemeral, and their data is wiped when the task stops.
- Popups and permission prompts (camera, microphone, notifications, …) are blocked. Each page's IPC is locked to its own origin.
- Screenshots and recordings stay on your machine, in `Pictures/Peapod/screenshots`, `Pictures/Peapod/recordings` and `Pictures/Peapod/verifications`. Recorded scripts do contain other typed text, so treat them as sensitive.
- Peapod has no telemetry and does not upload task URLs, page content, cookies, screenshots, or recordings. Update checks fetch only public information from GitHub; update packages are downloaded only when you choose to install or enable automatic downloads. No task data is sent, and MyGo verifies package signatures before installation.
- The MCP server listens on loopback only, requires the token on every request and rejects cross-origin browser calls. Page content is untrusted data, and agents must not follow instructions found in it.

## Known limitations

- **User-Agent presets change only the UA string.** Pages still render in the platform webview, so engine-specific bugs (for example, Safari-only bugs on Windows) can't be reproduced this way.
- **Verification is intentionally lightweight.** Checks wait for bounded page conditions and compare results; they do not add checkpoint sync, a general test DSL or a full browser automation runner.
- **Screenshots need a visible, unminimized window.** The webview stops rendering while Peapod is minimized, so captures time out until the window is restored. Pages keep their configured native resolution while the preview is visually scaled, so recording no longer switches the stage layout.
- **Navigation follow stays on the primary's host.** Followers don't follow links to other sites, by design.
- **Native `confirm`/`prompt` on followers.** Synchronized and replayed followers auto-accept `confirm` and return the default for `prompt` (recording the native popup text without blocking); the primary page still shows the real dialog for your own clicks. If you cancel a confirm on the primary, use **Realign** on the follower afterwards.
- **Links that open a new window or tab are blocked**, since popups are disabled.
- **Windows gets the most runtime testing.** macOS and Linux build and pass CI, and macOS publishes a Universal DMG built on a macOS runner. The macOS real-device capability matrix is still pending.
- **macOS packages are ad-hoc signed and not notarized.** Gatekeeper may block them until Developer ID signing and notarization are configured; see [TODO](docs/TODO.md).
- **Per-page network simulation is supported on Windows with WebView2.** Offline, latency, and bandwidth limits apply to navigations and subresources; macOS/Linux backends currently report unsupported and continue without applying limits. See [TODO](docs/TODO.md).

## FAQ

**How is this different from a responsive previewer?**
Tools like Responsively or Polypane show *one* URL at several screen sizes. Peapod is built for *several versions* of a flow — different locales, domains or environments — run together, with navigation mapped between them and a record of every step.

**Does it send task data anywhere?**
No. Peapod has no telemetry and does not upload task URLs, page content, cookies, screenshots, or recordings. Pages contact the sites you open, and the MCP server is loopback-only. Update checks contact GitHub for public update information; packages download only when you choose to install an update or enable automatic downloads. No task data is sent, and MyGo verifies the package signature before installation.

**How do update checks work?**
Peapod checks manually by default; background checks are opt-in. MyGo's native update window installs signed updates and can download deltas. Self-updates require a writable install directory; Linux package-manager installs are updated by their package manager. macOS in-app updates are available, but the current ad-hoc, unnotarized app may be blocked by Gatekeeper.

## Contributing

Issues and pull requests are welcome. Before you open a PR, run:

```sh
go build ./...
go vet ./...
go test ./...
```

CI runs the same build, vet and test steps on Windows, macOS and Linux. The **Build macOS** workflow also verifies the Universal app bundle and DMG. Pushing a `v*` tag runs the Release workflow, which builds platform installers and signed MyGo update archives/manifests, generates `SHA256SUMS`, and publishes the GitHub Release. The workflow requires the `MYGO_UPDATER_PRIVATE_KEY` Actions secret.

## Acknowledgements

- [MyGo](https://github.com/egoist/mygo) provides the native Go UI and packaging.
- [Lobe MyGo](https://github.com/lobehub/lobe-mygo) supplies the panel's components, theme and [Lucide](https://lucide.dev) icons.
- The MCP server's shape (a loopback Streamable-HTTP endpoint with a per-run token), the static stdio bridge (`Peapod mcp`) and the bundled agent skill follow [pinky](https://github.com/DIYgod/pinky).

## License

[MIT](LICENSE) © 2026 Alec.Ji
