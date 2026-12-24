package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func testPeapodMCPUpstream(t *testing.T, token string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	srv := sdk.NewServer(&sdk.Implementation{Name: "peapod-test", Version: "test"}, nil)
	type statusIn struct{}
	sdk.AddTool(srv, &sdk.Tool{Name: "peapod_status", Description: "Return test status."},
		func(_ context.Context, _ *sdk.CallToolRequest, _ statusIn) (*sdk.CallToolResult, any, error) {
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "status-ok"}}}, nil, nil
		})
	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv }, nil)
	var deletes atomic.Int32
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcpAuth(token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.Header.Get("Mcp-Session-Id") != "" {
			deletes.Add(1)
		}
		http.NewCrossOriginProtection().Handler(handler).ServeHTTP(w, r)
	})))
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts, &deletes
}

func writeTestDiscovery(t *testing.T, path, url, token string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(mcpDiscovery{URL: url, Token: token})
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

type shimTestSession struct {
	t     *testing.T
	inW   *io.PipeWriter
	outR  *io.PipeReader
	outW  *io.PipeWriter
	lines chan string
	errCh chan error
	shim  *mcpShim
}

func startShimTestSession(t *testing.T, discPath string, startApp func() error) *shimTestSession {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	shim := newMCPShim(inR, outW, io.Discard, discPath, startApp)
	shim.startupWait = 5 * time.Second
	shim.probeWait = 500 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	errCh := make(chan error, 1)
	go func() {
		errCh <- shim.run(ctx)
		cancel()
	}()
	lines := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	s := &shimTestSession{t: t, inW: inW, outR: outR, outW: outW, lines: lines, errCh: errCh, shim: shim}
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outW.Close()
		_ = outR.Close()
	})
	return s
}

func (s *shimTestSession) send(msg string) {
	s.t.Helper()
	if _, err := io.WriteString(s.inW, msg+"\n"); err != nil {
		s.t.Fatalf("write stdin: %v", err)
	}
}

func (s *shimTestSession) read() map[string]any {
	s.t.Helper()
	select {
	case line, ok := <-s.lines:
		if !ok {
			s.t.Fatal("stdout closed")
		}
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			s.t.Fatalf("response is not JSON: %q: %v", line, err)
		}
		return msg
	case <-time.After(5 * time.Second):
		s.t.Fatal("timed out waiting for response")
		return nil
	}
}

func (s *shimTestSession) expectOK(id float64) map[string]any {
	s.t.Helper()
	msg := s.read()
	if msg["id"] != id {
		s.t.Fatalf("response id = %v, want %v: %v", msg["id"], id, msg)
	}
	if _, ok := msg["error"]; ok {
		s.t.Fatalf("unexpected JSON-RPC error: %v", msg["error"])
	}
	return msg
}

func (s *shimTestSession) initialize() {
	s.t.Helper()
	s.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"shim-test","version":"1"}}}`)
	initReply := s.expectOK(1)
	result, _ := initReply["result"].(map[string]any)
	serverInfo, _ := result["serverInfo"].(map[string]any)
	if serverInfo["name"] != "peapod" {
		s.t.Fatalf("initialize serverInfo = %v, want peapod", result["serverInfo"])
	}
	s.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
}

func (s *shimTestSession) closeAndWait() {
	s.t.Helper()
	if err := s.inW.Close(); err != nil {
		s.t.Fatal(err)
	}
	select {
	case err := <-s.errCh:
		if err != nil {
			s.t.Fatalf("shim run: %v", err)
		}
	case <-time.After(5 * time.Second):
		s.t.Fatal("shim did not exit after stdin closed")
	}
	_ = s.outW.Close()
}

func TestPeapodToolCatalog(t *testing.T) {
	tools, err := peapodToolCatalog()
	if err != nil {
		t.Fatalf("peapodToolCatalog: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
		if tool.InputSchema == nil {
			t.Errorf("tool %s has no input schema", tool.Name)
		}
	}
	for _, want := range []string{"peapod_status", "peapod_start", "peapod_verify", "peapod_diagnostics"} {
		if !names[want] {
			t.Errorf("tool catalog missing %s (got %v)", want, names)
		}
	}
}

func TestMCPShimDefersAppStartUntilToolCall(t *testing.T) {
	const token = "test-token"
	ts, deletes := testPeapodMCPUpstream(t, token)
	discPath := filepath.Join(t.TempDir(), "Peapod", "mcp.json")
	var starts atomic.Int32
	s := startShimTestSession(t, discPath, func() error {
		starts.Add(1)
		writeTestDiscovery(t, discPath, ts.URL+"/mcp", token)
		return nil
	})

	// Startup handshake and tool discovery must not launch the Peapod app.
	s.initialize()
	if starts.Load() != 0 {
		t.Fatalf("startApp called during initialize")
	}
	s.send(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	listReply := s.expectOK(2)
	result, _ := listReply["result"].(map[string]any)
	tools, _ := result["tools"].([]any)
	if len(tools) < 10 {
		t.Fatalf("tools/list returned %d tools, want Peapod's tool set", len(tools))
	}
	if starts.Load() != 0 {
		t.Fatalf("startApp called during tools/list")
	}

	// The first real tool call starts Peapod and connects upstream.
	s.send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"peapod_status","arguments":{}}}`)
	callReply := s.expectOK(3)
	raw, _ := json.Marshal(callReply)
	if !strings.Contains(string(raw), "status-ok") {
		t.Fatalf("tool result = %s, want status-ok", raw)
	}
	if starts.Load() != 1 {
		t.Fatalf("startApp calls = %d, want 1 after first tool call", starts.Load())
	}

	// Later tool calls reuse the same upstream MCP session.
	s.send(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"peapod_status","arguments":{}}}`)
	second := s.expectOK(4)
	if raw, _ := json.Marshal(second); !strings.Contains(string(raw), "status-ok") {
		t.Fatalf("second tool result = %s, want status-ok", raw)
	}
	if starts.Load() != 1 {
		t.Fatalf("startApp calls = %d, want 1 across multiple tool calls", starts.Load())
	}

	s.closeAndWait()
	if deletes.Load() == 0 {
		t.Fatal("shim did not close its upstream MCP session")
	}
}

func TestMCPShimUsesLiveEndpointWithoutStartingApp(t *testing.T) {
	const token = "live-token"
	ts, _ := testPeapodMCPUpstream(t, token)
	discPath := filepath.Join(t.TempDir(), "mcp.json")
	writeTestDiscovery(t, discPath, ts.URL+"/mcp", token)
	var starts atomic.Int32
	s := startShimTestSession(t, discPath, func() error {
		starts.Add(1)
		return nil
	})
	s.initialize()
	s.send(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	s.expectOK(2)
	s.send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"peapod_status","arguments":{}}}`)
	reply := s.expectOK(3)
	if raw, _ := json.Marshal(reply); !strings.Contains(string(raw), "status-ok") {
		t.Fatalf("tool result = %s, want status-ok", raw)
	}
	if starts.Load() != 0 {
		t.Fatalf("startApp called %d times for a live endpoint", starts.Load())
	}
	s.closeAndWait()
}

func TestMCPShimReturnsErrorOnUpstreamHTTPError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.Error(w, "Accept must contain 'text/event-stream' for GET requests", http.StatusBadRequest)
			return
		}
		http.Error(w, "invalid token", http.StatusUnauthorized)
	}))
	defer ts.Close()
	discPath := filepath.Join(t.TempDir(), "mcp.json")
	writeTestDiscovery(t, discPath, ts.URL+"/mcp", "good-token")
	s := startShimTestSession(t, discPath, nil)
	s.initialize()
	s.send(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	s.expectOK(2)
	s.send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"peapod_status","arguments":{}}}`)
	msg := s.read()
	if msg["id"] != float64(3) {
		t.Fatalf("id = %v, want 3", msg["id"])
	}
	errObj, _ := msg["error"].(map[string]any)
	if errObj == nil {
		t.Fatalf("error = %v, want upstream HTTP error", msg["error"])
	}
	errText := fmt.Sprint(errObj["message"])
	if !strings.Contains(errText, "401") && !strings.Contains(errText, "Unauthorized") {
		t.Fatalf("error = %v, want upstream HTTP 401/Unauthorized", msg["error"])
	}
	s.closeAndWait()
}

func TestEndpointAliveRequiresPeapodProbeResponse(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{"live", http.StatusBadRequest, "Accept must contain 'text/event-stream' for GET requests", true},
		{"bad token", http.StatusUnauthorized, "peapod: send Authorization: Bearer <token>", false},
		{"other server 404", http.StatusNotFound, "not found", false},
		{"other server 200", http.StatusOK, "hello", false},
		{"redirect", http.StatusFound, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.status == http.StatusFound {
					w.Header().Set("Location", "http://example.com/elsewhere")
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer ts.Close()
			shim := newMCPShim(strings.NewReader(""), io.Discard, io.Discard, filepath.Join(t.TempDir(), "mcp.json"), nil)
			disc := mcpDiscovery{URL: ts.URL + "/mcp", Token: "tok"}
			if got := shim.endpointAlive(t.Context(), disc); got != tc.want {
				t.Fatalf("endpointAlive(%d) = %v, want %v", tc.status, got, tc.want)
			}
		})
	}
}

func TestReadMCPDiscoveryRequiresLoopback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.json")
	for _, tc := range []struct {
		url string
		ok  bool
	}{
		{"http://127.0.0.1:1234/mcp", true},
		{"http://localhost:1234/mcp", true},
		{"http://[::1]:1234/mcp", true},
		{"http://example.com/mcp", false},
		{"https://10.0.0.1/mcp", false},
		{"http://user@127.0.0.1:1234/mcp", false},
	} {
		data, _ := json.Marshal(mcpDiscovery{URL: tc.url, Token: "tok"})
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := readMCPDiscovery(path)
		if (err == nil) != tc.ok {
			t.Errorf("readMCPDiscovery(%q) err=%v, want ok=%v", tc.url, err, tc.ok)
		}
	}
}

func TestStartLockPreventsDuplicateStarts(t *testing.T) {
	discPath := filepath.Join(t.TempDir(), "Peapod", "mcp.json")
	shimA := newMCPShim(strings.NewReader(""), io.Discard, io.Discard, discPath, nil)
	shimB := newMCPShim(strings.NewReader(""), io.Discard, io.Discard, discPath, nil)
	releaseA, okA := shimA.acquireStartLock()
	if !okA {
		t.Fatal("first lock acquisition failed")
	}
	if _, okB := shimB.acquireStartLock(); okB {
		t.Fatal("second shim acquired the start lock while held")
	}
	releaseA()
	releaseB, okB := shimB.acquireStartLock()
	if !okB {
		t.Fatal("lock was not released")
	}
	releaseB()

	// A stale lock (older than the startup budget) is replaced.
	lockPath := filepath.Join(filepath.Dir(discPath), "mcp-start.lock")
	if err := os.WriteFile(lockPath, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(lockPath, old, old); err != nil {
		t.Fatal(err)
	}
	releaseC, okC := shimA.acquireStartLock()
	if !okC {
		t.Fatal("stale lock was not recovered")
	}
	releaseC()
}

func TestSkillInstallAndCLI(t *testing.T) {
	if !skillIsPeapod(peapodSkill) {
		t.Fatal("embedded SKILL.md does not declare name: peapod")
	}
	if !bytes.Contains(peapodSkill, []byte("peapod_verify")) {
		t.Fatal("embedded SKILL.md does not mention peapod_verify")
	}
	dirs := []string{filepath.Join(t.TempDir(), "claude", "peapod"), filepath.Join(t.TempDir(), "agents", "peapod")}
	installed, skipped, err := installPeapodSkill(dirs)
	if err != nil {
		t.Fatal(err)
	}
	if len(installed) != 2 || len(skipped) != 0 {
		t.Fatalf("installed=%v skipped=%v", installed, skipped)
	}
	for _, dir := range dirs {
		data, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
		if err != nil || !bytes.Equal(data, peapodSkill) {
			t.Fatalf("skill not written correctly at %s: %v", dir, err)
		}
	}

	// A user-authored skill with the same folder name is preserved.
	customDir := t.TempDir()
	customPath := filepath.Join(customDir, "SKILL.md")
	if err := os.WriteFile(customPath, []byte("---\nname: other\n---\nkeep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	installed, skipped, err = installPeapodSkill([]string{customDir})
	if err != nil {
		t.Fatal(err)
	}
	if len(installed) != 0 || len(skipped) != 1 {
		t.Fatalf("installed=%v skipped=%v, want skipped custom skill", installed, skipped)
	}
	if data, _ := os.ReadFile(customPath); !strings.Contains(string(data), "keep me") {
		t.Fatalf("custom skill was overwritten: %q", data)
	}

	var out, errOut bytes.Buffer
	if code, handled := runCLI([]string{"skill"}, strings.NewReader(""), &out, &errOut); !handled || code != 0 {
		t.Fatalf("runCLI skill: handled=%v code=%d err=%s", handled, code, errOut.String())
	}
	if out.String() != string(peapodSkill) {
		t.Fatal("runCLI skill did not print the embedded skill")
	}
	out.Reset()
	if code, handled := runCLI([]string{"--version"}, strings.NewReader(""), &out, &errOut); !handled || code != 0 || strings.TrimSpace(out.String()) != appVersion {
		t.Fatalf("runCLI --version: handled=%v code=%d out=%q", handled, code, out.String())
	}
	if _, handled := runCLI([]string{"some-gui-arg"}, strings.NewReader(""), &out, &errOut); handled {
		t.Fatal("unknown argument should fall through to the GUI")
	}

	for _, tc := range []struct {
		name string
		data string
		want bool
	}{
		{"quoted name", "---\nname: \"peapod\"\n---\nbody\n", true},
		{"comment after name", "---\nname: peapod # ours\n---\nbody\n", true},
		{"name only inside description", "---\nname: other\ndescription: |\n  name: peapod\n---\nbody\n", false},
		{"crlf front matter", "---\r\nname: peapod\r\n---\r\nbody\r\n", true},
	} {
		if got := skillIsPeapod([]byte(tc.data)); got != tc.want {
			t.Errorf("skillIsPeapod(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
	errOut.Reset()
	if code := runSkillCLI(nil, failingWriter{}, &errOut); code != 1 || !strings.Contains(errOut.String(), "write output") {
		t.Fatalf("runSkillCLI with failing stdout: code=%d stderr=%q", code, errOut.String())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
