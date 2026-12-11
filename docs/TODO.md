# TODO

- [ ] **macOS/Linux 逐页网络模拟**：Windows WebView2 已通过 MyGo personal backport 支持离线、延迟和上下行限速，覆盖导航与子资源。macOS/Linux 后端仍返回 unsupported；需要各平台原生代理或请求拦截后再开放，不能用 JS fetch/XHR 假限速替代，以免漏掉导航、子资源、Worker 和 WebSocket。
- [ ] **Windows Authenticode 签名**：本机和 GitHub 仓库均没有可用证书。`.github/workflows/release.yml` 已预留 `WINDOWS_CERTIFICATE_BASE64` 与 `WINDOWS_CERTIFICATE_PASSWORD` 签名入口；配置有效证书后自动签名，当前 Release 仍为未签名包。
- [ ] **配置 MyGo 更新签名 Secret**：本机 Ed25519 私钥位于 `%APPDATA%\mygo\update-keys\mygo-update.key`，不得提交到仓库；需将其内容配置为 GitHub Actions Secret `MYGO_UPDATER_PRIVATE_KEY`，否则 Release 工作流会在打包前失败。
- [ ] **macOS 应用内更新真机验收**：MyGo 原生 updater 已接入；待 Developer ID 签名、公证后，在 Apple Silicon 与 Intel Mac 上验证 `/Applications` 和 `~/Applications` 的更新与权限行为。
- [ ] **Checkpoint Sync**：当前验证层只等待有界的页面条件，不让所有业务状态同步后再继续。待真实复杂流程证明 Action Sync 的局限后，再考虑 URL/DOM/业务标记检查点，避免提前重构同步引擎。
- [ ] **macOS Developer ID 签名与公证**：当前 Universal DMG 使用 MyGo 默认 ad-hoc 签名，未配置 Apple Developer 证书或公证凭据；在其他 Mac 上可能被 Gatekeeper 拦截。正式分发前需配置 `MACOS_CERTIFICATE`、`MACOS_CERTIFICATE_PASSWORD`、Apple ID/Team ID/App Password 与 MyGo 公证参数。
- [ ] **macOS 真机能力矩阵**：CI 已覆盖 macOS build/vet/test、Universal app bundle 与 DMG 校验；仍需在 Apple Silicon 与 Intel Mac 上验证截图、诊断、导航、录制、MCP 和更新行为。
