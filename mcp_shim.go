package main

import (
	"bufio"
	"bytes"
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
)

const (
	mcpShimStartupTimeout = 20 * time.Second
	mcpShimProbeTimeout   = 1 * time.Second
	mcpShimRequestTimeout = 180 * time.Second
	mcpShimShutdownGrace  = 5 * time.Second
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

// mcpShim bridges an MCP client's stdio transport to Peapod's loopback
// Streamable-HTTP endpoint. The client config only names the Peapod executable
// with the argument "mcp"; the per-run port and token are read from the
// discovery file at connect time and never live in the client config.
type mcpShim struct {
	stdin         io.Reader
	stdout        io.Writer
	stderr        io.Writer
	discoveryPath string
	startApp      func() error
	client        *http.Client
	startupWait   time.Duration
	probeWait     time.Duration

	outMu           sync.Mutex
	sessionMu       sync.Mutex
	protoMu         sync.Mutex
	sessionID       string
	protocolVersion string
	disc            mcpDiscovery
	wg              sync.WaitGroup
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
		client: &http.Client{
			Transport: transport,
			// Never follow a redirect: the discovery file is loopback-only and
			// the bearer token must not leave it.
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
	disc, err := s.ensureReady(ctx)
	if err != nil {
		return err
	}
	s.disc = disc
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	finish := func() {
		done := make(chan struct{})
		go func() {
			s.wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(mcpShimShutdownGrace):
			cancel()
			<-done
		}
		s.closeUpstream()
	}

	reader := bufio.NewReaderSize(s.stdin, 64*1024)
	for {
		line, readErr := reader.ReadBytes('\n')
		if msg := bytes.TrimSpace(line); len(msg) > 0 {
			if !json.Valid(msg) {
				fmt.Fprintf(s.stderr, "peapod MCP bridge: ignored invalid JSON-RPC line\n")
			} else {
				msg = append([]byte(nil), msg...)
				if s.mustForwardSynchronously(msg) {
					s.forward(runCtx, msg)
				} else {
					s.wg.Add(1)
					go func() {
						defer s.wg.Done()
						s.forward(runCtx, msg)
					}()
				}
			}
		}
		if readErr != nil {
			if readErr != io.EOF && !errors.Is(readErr, context.Canceled) {
				finish()
				return readErr
			}
			break
		}
	}
	finish()
	return nil
}

// mustForwardSynchronously keeps the initialize handshake, notifications
// (including notifications/initialized) and anything before a session exists
// in wire order. Normal requests after the handshake run concurrently.
func (s *mcpShim) mustForwardSynchronously(msg []byte) bool {
	var peek struct {
		Method string          `json:"method"`
		ID     json.RawMessage `json:"id"`
	}
	if json.Unmarshal(msg, &peek) != nil {
		return true
	}
	if peek.Method == "initialize" {
		return true
	}
	if len(peek.ID) == 0 {
		return true
	}
	return s.getSessionID() == ""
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
	resp, err := s.client.Do(req)
	if err != nil {
		return false
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	return resp.StatusCode == http.StatusBadRequest &&
		strings.Contains(string(body), "Accept") &&
		strings.Contains(string(body), "text/event-stream")
}

func (s *mcpShim) getSessionID() string {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	return s.sessionID
}

func (s *mcpShim) setSessionID(id string) {
	if id == "" {
		return
	}
	s.sessionMu.Lock()
	s.sessionID = id
	s.sessionMu.Unlock()
}

func (s *mcpShim) getProtocolVersion() string {
	s.protoMu.Lock()
	defer s.protoMu.Unlock()
	return s.protocolVersion
}

func (s *mcpShim) setProtocolVersion(v string) {
	if v == "" {
		return
	}
	s.protoMu.Lock()
	s.protocolVersion = v
	s.protoMu.Unlock()
}

func (s *mcpShim) newRequest(ctx context.Context, method string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.disc.URL, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.disc.Token)
	if sid := s.getSessionID(); sid != "" {
		req.Header.Set("Mcp-Session-Id", sid)
	}
	if pv := s.getProtocolVersion(); pv != "" {
		req.Header.Set("MCP-Protocol-Version", pv)
	}
	return req, nil
}

func (s *mcpShim) forward(ctx context.Context, msg []byte) {
	reqCtx, cancel := context.WithTimeout(ctx, mcpShimRequestTimeout)
	defer cancel()
	req, err := s.newRequest(reqCtx, http.MethodPost, bytes.NewReader(msg))
	if err != nil {
		s.failMessage(msg, err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			s.failMessage(msg, fmt.Errorf("peapod MCP request failed: %w", err))
		}
		return
	}
	defer resp.Body.Close()
	s.setSessionID(resp.Header.Get("Mcp-Session-Id"))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		detail := strings.TrimSpace(string(body))
		if detail == "" {
			detail = resp.Status
		}
		errText := fmt.Sprintf("peapod MCP returned HTTP %d: %s", resp.StatusCode, detail)
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusNotFound {
			errText += " (Peapod may have restarted; restart this MCP server)"
		}
		s.failMessage(msg, errors.New(errText))
		return
	}
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.HasPrefix(contentType, "text/event-stream") {
		emitted := false
		err := copySSEMessages(resp.Body, func(data []byte) error {
			emitted = true
			return s.writeMessage(data)
		})
		if err != nil && !emitted {
			s.failMessage(msg, fmt.Errorf("peapod MCP event stream failed: %w", err))
		}
		return
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		s.failMessage(msg, fmt.Errorf("read peapod MCP response: %w", err))
		return
	}
	if trimmed := bytes.TrimSpace(body); len(trimmed) > 0 {
		if err := s.writeMessage(trimmed); err != nil {
			fmt.Fprintf(s.stderr, "peapod MCP bridge: write response: %v\n", err)
		}
	}
}

func (s *mcpShim) writeMessage(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return nil
	}
	var observed struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"result"`
	}
	if json.Unmarshal(data, &observed) == nil {
		s.setProtocolVersion(observed.Result.ProtocolVersion)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err == nil {
		data = compact.Bytes()
	}
	s.outMu.Lock()
	defer s.outMu.Unlock()
	if _, err := s.stdout.Write(append(data, '\n')); err != nil {
		return err
	}
	return nil
}

// failMessage turns a transport/HTTP error into a JSON-RPC error response when
// the outgoing message was a request (not a notification).
func (s *mcpShim) failMessage(msg []byte, err error) {
	var peek struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(msg, &peek) != nil || len(peek.ID) == 0 {
		fmt.Fprintf(s.stderr, "peapod MCP bridge: %v\n", err)
		return
	}
	reply, merr := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      peek.ID,
		"error": map[string]any{
			"code":    -32603,
			"message": err.Error(),
		},
	})
	if merr != nil {
		fmt.Fprintf(s.stderr, "peapod MCP bridge: %v\n", err)
		return
	}
	if werr := s.writeMessage(reply); werr != nil {
		fmt.Fprintf(s.stderr, "peapod MCP bridge: write error response: %v\n", werr)
	}
}

func (s *mcpShim) closeUpstream() {
	if s.getSessionID() == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := s.newRequest(ctx, http.MethodDelete, nil)
	if err != nil {
		return
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
}

// copySSEMessages parses a text/event-stream body and calls emit for each
// event's data payload.
func copySSEMessages(r io.Reader, emit func([]byte) error) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var data bytes.Buffer
	flush := func() error {
		if data.Len() == 0 {
			return nil
		}
		payload := bytes.TrimSpace(data.Bytes())
		data.Reset()
		if len(payload) == 0 {
			return nil
		}
		return emit(append([]byte(nil), payload...))
	}
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			line = bytes.TrimRight(line, "\r\n")
			switch {
			case len(line) == 0:
				if ferr := flush(); ferr != nil {
					return ferr
				}
			case bytes.HasPrefix(line, []byte(":")):
				// SSE comment / keepalive
			case bytes.HasPrefix(line, []byte("data:")):
				value := line[len("data:"):]
				if len(value) > 0 && value[0] == ' ' {
					value = value[1:]
				}
				if data.Len() > 0 {
					data.WriteByte('\n')
				}
				data.Write(value)
			default:
				// event:, id:, retry: do not carry message data
			}
		}
		if err != nil {
			if ferr := flush(); ferr != nil {
				return ferr
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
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
