package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	mcpShimStartupTimeout = 20 * time.Second
	mcpShimProbeTimeout   = 1 * time.Second
	mcpShimRequestTimeout = 180 * time.Second
	mcpShimStartLockStale = 30 * time.Second
)

// mcpDiscovery is the endpoint and per-run bearer token written by the app to
// the user-only mcp.json discovery file.
type mcpDiscovery struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

func mcpDiscoveryPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Peapod", "mcp.json"), nil
}

func readMCPDiscovery(path string) (mcpDiscovery, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return mcpDiscovery{}, err
	}
	var d mcpDiscovery
	if err := json.Unmarshal(data, &d); err != nil {
		return mcpDiscovery{}, fmt.Errorf("decode %s: %w", path, err)
	}
	d.URL = strings.TrimSpace(d.URL)
	d.Token = strings.TrimSpace(d.Token)
	if d.URL == "" || d.Token == "" {
		return mcpDiscovery{}, fmt.Errorf("%s is missing url or token", path)
	}
	u, err := url.Parse(d.URL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return mcpDiscovery{}, fmt.Errorf("%s has an invalid url", path)
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		if !ip.IsLoopback() {
			return mcpDiscovery{}, fmt.Errorf("%s url is not a loopback address", path)
		}
	} else if !strings.EqualFold(host, "localhost") {
		return mcpDiscovery{}, fmt.Errorf("%s url is not a loopback address", path)
	}
	return d, nil
}

// mcpShim exposes Peapod's MCP tools over stdio. The client config only names
// the Peapod executable with the argument "mcp". Startup and tools/list are
// served locally without launching the GUI; Peapod is started and connected
// only when the first tool call actually needs it.
type mcpShim struct {
	stdin         io.Reader
	stdout        io.Writer
	stderr        io.Writer
	discoveryPath string
	startApp      func() error
	probeClient   *http.Client
	startupWait   time.Duration
	probeWait     time.Duration

	upMu     sync.Mutex
	upstream *sdk.ClientSession
}

func newMCPShim(stdin io.Reader, stdout, stderr io.Writer, discoveryPath string, startApp func() error) *mcpShim {
	transport := &http.Transport{
		Proxy: nil, // loopback must never go through a system HTTP proxy
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     60 * time.Second,
	}
	return &mcpShim{
		stdin:         stdin,
		stdout:        stdout,
		stderr:        stderr,
		discoveryPath: discoveryPath,
		startApp:      startApp,
		probeClient: &http.Client{
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		startupWait: mcpShimStartupTimeout,
		probeWait:   mcpShimProbeTimeout,
	}
}

// runMCPShim is the stdio MCP server entry point for `Peapod mcp`.
func runMCPShim(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) error {
	if os.Getenv("PEAPOD_MCP_DISABLE") != "" {
		return errors.New("peapod MCP is disabled (PEAPOD_MCP_DISABLE is set)")
	}
	path, err := mcpDiscoveryPath()
	if err != nil {
		return err
	}
	return newMCPShim(stdin, stdout, stderr, path, startPeapodApp).run(ctx)
}

func (s *mcpShim) run(ctx context.Context) error {
	srv, err := s.newServer()
	if err != nil {
		return err
	}
	defer s.closeUpstream()
	err = srv.Run(ctx, &sdk.IOTransport{
		Reader: nopReadCloser{s.stdin},
		Writer: nopWriteCloser{s.stdout},
	})
	if err == nil || errors.Is(err, io.EOF) {
		return nil
	}
	if s.stderr != nil {
		fmt.Fprintf(s.stderr, "peapod MCP bridge: %v\n", err)
	}
	return err
}

type nopReadCloser struct{ io.Reader }

func (nopReadCloser) Close() error { return nil }

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// newServer builds an MCP server with Peapod's real tool definitions. The
// definitions are produced by the same registerMCPTools used by the app, so
// schemas stay in sync without running the app during agent startup.
func (s *mcpShim) newServer() (*sdk.Server, error) {
	tools, err := peapodToolCatalog()
	if err != nil {
		return nil, err
	}
	srv := sdk.NewServer(&sdk.Implementation{Name: "peapod", Title: "Peapod", Version: appVersion},
		&sdk.ServerOptions{Instructions: mcpInstructions})
	for _, tool := range tools {
		srv.AddTool(tool, s.callTool)
	}
	return srv, nil
}

func peapodToolCatalog() ([]*sdk.Tool, error) {
	meta := sdk.NewServer(&sdk.Implementation{Name: "peapod", Title: "Peapod", Version: appVersion},
		&sdk.ServerOptions{Instructions: mcpInstructions})
	// Registering tools only captures handlers; nothing invokes the empty app.
	(&app{}).registerMCPTools(meta)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, ct := sdk.NewInMemoryTransports()
	ss, err := meta.Connect(ctx, st, nil)
	if err != nil {
		return nil, fmt.Errorf("build tool catalog: %w", err)
	}
	defer ss.Close()
	client := sdk.NewClient(&sdk.Implementation{Name: "peapod-mcp-bridge", Version: appVersion}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		return nil, fmt.Errorf("build tool catalog: %w", err)
	}
	defer cs.Close()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("list tool catalog: %w", err)
	}
	return res.Tools, nil
}

func (s *mcpShim) callTool(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
	cs, err := s.ensureUpstream(ctx)
	if err != nil {
		return nil, err
	}
	args := any(map[string]any{})
	if raw := req.Params.Arguments; len(raw) > 0 {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, fmt.Errorf("invalid tool arguments: %w", err)
		}
		args = v
	}
	params := &sdk.CallToolParams{
		Name:           req.Params.Name,
		Arguments:      args,
		InputResponses: req.Params.InputResponses,
		RequestState:   req.Params.RequestState,
	}
	params.Meta = req.Params.Meta
	callCtx, cancel := context.WithTimeout(ctx, mcpShimRequestTimeout)
	defer cancel()
	res, err := cs.CallTool(callCtx, params)
	if err != nil {
		s.dropUpstream(cs)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	return res, nil
}

func (s *mcpShim) ensureUpstream(ctx context.Context) (*sdk.ClientSession, error) {
	s.upMu.Lock()
	defer s.upMu.Unlock()
	if s.upstream != nil {
		return s.upstream, nil
	}
	disc, err := s.ensureReady(ctx)
	if err != nil {
		return nil, err
	}
	base := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ResponseHeaderTimeout: mcpShimRequestTimeout,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
	}
	httpClient := &http.Client{
		Transport: &mcpAuthTransport{token: disc.Token, next: base},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	client := sdk.NewClient(&sdk.Implementation{Name: "peapod-mcp-bridge", Version: appVersion}, nil)
	connectCtx, cancel := context.WithTimeout(ctx, mcpShimStartupTimeout)
	defer cancel()
	cs, err := client.Connect(connectCtx, &sdk.StreamableClientTransport{
		Endpoint:             disc.URL,
		HTTPClient:           httpClient,
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return nil, fmt.Errorf("connect to Peapod MCP: %w", err)
	}
	s.upstream = cs
	return cs, nil
}

type mcpAuthTransport struct {
	token string
	next  http.RoundTripper
}

func (t *mcpAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+t.token)
	return t.next.RoundTrip(clone)
}

func (s *mcpShim) dropUpstream(cs *sdk.ClientSession) {
	s.upMu.Lock()
	if s.upstream == cs {
		s.upstream = nil
	}
	s.upMu.Unlock()
	if cs != nil {
		_ = cs.Close()
	}
}

func (s *mcpShim) closeUpstream() {
	s.upMu.Lock()
	cs := s.upstream
	s.upstream = nil
	s.upMu.Unlock()
	if cs != nil {
		_ = cs.Close()
	}
}

func (s *mcpShim) ensureReady(ctx context.Context) (mcpDiscovery, error) {
	if disc, err := readMCPDiscovery(s.discoveryPath); err == nil && s.endpointAlive(ctx, disc) {
		return disc, nil
	}
	// Only one shim starts the app; other concurrent shims wait for the same
	// discovery file instead of opening duplicate Peapod windows.
	release, acquired := s.acquireStartLock()
	if acquired {
		defer release()
		if s.startApp != nil {
			if err := s.startApp(); err != nil {
				return mcpDiscovery{}, fmt.Errorf("could not start Peapod: %w", err)
			}
		}
	}
	deadline := time.Now().Add(s.startupWait)
	var lastErr error
	for {
		if disc, err := readMCPDiscovery(s.discoveryPath); err == nil {
			if s.endpointAlive(ctx, disc) {
				return disc, nil
			}
			lastErr = fmt.Errorf("discovery file %s is stale or Peapod is not answering", s.discoveryPath)
		} else {
			lastErr = err
		}
		if !time.Now().Before(deadline) {
			return mcpDiscovery{}, fmt.Errorf("peapod is not running and its MCP server did not become ready within %s (%v); start Peapod, then retry", s.startupWait, lastErr)
		}
		select {
		case <-ctx.Done():
			return mcpDiscovery{}, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// acquireStartLock creates a user-only lock file next to the discovery file.
// A lock older than the startup budget is treated as stale and replaced.
func (s *mcpShim) acquireStartLock() (release func(), acquired bool) {
	dir := filepath.Dir(s.discoveryPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return func() {}, false
	}
	lockPath := filepath.Join(dir, "mcp-start.lock")
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintf(f, "%d %s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339))
			f.Close()
			return func() { _ = os.Remove(lockPath) }, true
		}
		if !os.IsExist(err) {
			break
		}
		if fi, serr := os.Stat(lockPath); serr == nil && time.Since(fi.ModTime()) > mcpShimStartLockStale {
			_ = os.Remove(lockPath)
			continue
		}
		break
	}
	return func() {}, false
}

// endpointAlive probes the authenticated endpoint without creating an MCP
// session. Peapod answers a GET without the SSE Accept header with 400 (an
// invalid token gets 401 first); anything else is not a live Peapod endpoint.
func (s *mcpShim) endpointAlive(ctx context.Context, disc mcpDiscovery) bool {
	probeCtx, cancel := context.WithTimeout(ctx, s.probeWait)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, disc.URL, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+disc.Token)
	resp, err := s.probeClient.Do(req)
	if err != nil {
		return false
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	return resp.StatusCode == http.StatusBadRequest &&
		strings.Contains(string(body), "Accept") &&
		strings.Contains(string(body), "text/event-stream")
}

func startPeapodApp() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	detachProcess(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
