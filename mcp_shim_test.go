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
	type echoIn struct {
		Text string `json:"text"`
	}
	sdk.AddTool(srv, &sdk.Tool{Name: "echo", Description: "Echo text back."},
		func(_ context.Context, _ *sdk.CallToolRequest, in echoIn) (*sdk.CallToolResult, any, error) {
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "echo: " + in.Text}}}, nil, nil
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

func TestMCPShimAutoStartsAndForwards(t *testing.T) {
	const token = "test-token"
	ts, deletes := testPeapodMCPUpstream(t, token)
	discPath := filepath.Join(t.TempDir(), "Peapod", "mcp.json")

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var starts atomic.Int32
	startApp := func() error {
		starts.Add(1)
		writeTestDiscovery(t, discPath, ts.URL+"/mcp", token)
		return nil
	}
	shim := newMCPShim(inR, outW, io.Discard, discPath, startApp)
	shim.startupWait = 5 * time.Second
	shim.probeWait = 500 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- shim.run(ctx)
	}()

	lines := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()

	send := func(s string) {
		t.Helper()
		if _, err := io.WriteString(inW, s+"\n"); err != nil {
			t.Fatalf("write stdin: %v", err)
		}
	}
	read := func() map[string]any {
		t.Helper()
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("stdout closed")
			}
			var msg map[string]any
			if err := json.Unmarshal([]byte(line), &msg); err != nil {
				t.Fatalf("response is not JSON: %q: %v", line, err)
			}
			return msg
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for response")
			return nil
		}
	}
	expectExit := func() {
		t.Helper()
		select {
		case err := <-errCh:
			if err != nil {
				t.Fatalf("shim run: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("shim did not exit after stdin closed")
		}
	}
	expectID := func(msg map[string]any, want float64) {
		t.Helper()
		if msg["id"] != want {
			t.Fatalf("response id = %v, want %v: %v", msg["id"], want, msg)
		}
		if _, ok := msg["error"]; ok {
			t.Fatalf("unexpected JSON-RPC error: %v", msg["error"])
		}
	}

	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"shim-test","version":"1"}}}`)
	initReply := read()
	expectID(initReply, 1)
	if starts.Load() != 1 {
		t.Fatalf("startApp calls = %d, want 1", starts.Load())
	}
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	listReply := read()
	expectID(listReply, 2)
	result, _ := listReply["result"].(map[string]any)
	tools, _ := result["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools/list returned %v, want one tool", result["tools"])
	}
	send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hi"}}}`)
	callReply := read()
	expectID(callReply, 3)
	raw, _ := json.Marshal(callReply)
	if !strings.Contains(string(raw), "echo: hi") {
		t.Fatalf("tool result = %s, want echo: hi", raw)
	}

	if err := inW.Close(); err != nil {
		t.Fatal(err)
	}
	expectExit()
	_ = outW.Close()
	if deletes.Load() == 0 {
		t.Fatal("shim did not DELETE its upstream MCP session")
	}
}

func TestMCPShimUsesLiveEndpointWithoutStartingApp(t *testing.T) {
	const token = "live-token"
	ts, _ := testPeapodMCPUpstream(t, token)
	discPath := filepath.Join(t.TempDir(), "mcp.json")
	writeTestDiscovery(t, discPath, ts.URL+"/mcp", token)
	var starts atomic.Int32
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	shim := newMCPShim(inR, outW, io.Discard, discPath, func() error {
		starts.Add(1)
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- shim.run(ctx) }()
	lines := make(chan string, 4)
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"shim-test","version":"1"}}}`+"\n")
	select {
	case line := <-lines:
		if !strings.Contains(line, `"id":1`) || !strings.Contains(line, `"result"`) {
			t.Fatalf("unexpected initialize response: %s", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for initialize response")
	}
	if starts.Load() != 0 {
		t.Fatalf("startApp called %d times for a live endpoint", starts.Load())
	}
	inW.Close()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("shim run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shim did not exit after stdin closed")
	}
	_ = outW.Close()
}

func TestMCPShimReturnsJSONRPCErrorOnHTTPError(t *testing.T) {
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
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	shim := newMCPShim(inR, outW, io.Discard, discPath, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- shim.run(ctx) }()
	io.WriteString(inW, `{"jsonrpc":"2.0","id":7,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"shim-test","version":"1"}}}`+"\n")
	sc := bufio.NewScanner(outR)
	if !sc.Scan() {
		t.Fatalf("no error response: %v", sc.Err())
	}
	var msg map[string]any
	if err := json.Unmarshal(sc.Bytes(), &msg); err != nil {
		t.Fatalf("invalid JSON response %q: %v", sc.Text(), err)
	}
	if msg["id"] != float64(7) {
		t.Fatalf("id = %v, want 7", msg["id"])
	}
	errObj, _ := msg["error"].(map[string]any)
	if errObj == nil || !strings.Contains(fmt.Sprint(errObj["message"]), "HTTP 401") {
		t.Fatalf("error = %v, want HTTP 401", msg["error"])
	}
	inW.Close()
	select {
	case <-errCh:
	case <-time.After(5 * time.Second):
		t.Fatal("shim did not exit after stdin closed")
	}
	_ = outW.Close()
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

func TestMCPShimJSONResponseAndProtocolVersion(t *testing.T) {
	var sawProtocolHeader atomic.Bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.Error(w, "Accept must contain 'text/event-stream' for GET requests", http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		json.Unmarshal(body, &req)
		if req["id"] == float64(1) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`)
			return
		}
		if r.Header.Get("MCP-Protocol-Version") == "2025-06-18" {
			sawProtocolHeader.Store(true)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"jsonrpc":"2.0","id":2,"result":{}}`)
	}))
	defer ts.Close()
	discPath := filepath.Join(t.TempDir(), "mcp.json")
	writeTestDiscovery(t, discPath, ts.URL+"/mcp", "tok")
	input := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n"
	var out bytes.Buffer
	shim := newMCPShim(strings.NewReader(input), &out, io.Discard, discPath, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := shim.run(ctx); err != nil {
		t.Fatalf("shim run: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"protocolVersion":"2025-06-18"`) || !strings.Contains(lines[1], `"id":2`) {
		t.Fatalf("unexpected stdout lines: %q", out.String())
	}
	if !sawProtocolHeader.Load() {
		t.Fatal("subsequent request did not forward MCP-Protocol-Version")
	}
}

func TestCopySSEMessages(t *testing.T) {
	input := ": keepalive\r\n\r\nevent: message\r\ndata: {\"a\":1}\r\n\r\n" +
		"event: message\ndata: {\"b\":\ndata: 2}\n\n" +
		"data: {\"last\":true}\n"
	var got []string
	err := copySSEMessages(strings.NewReader(input), func(data []byte) error {
		got = append(got, string(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{`{"a":1}`, "{\"b\":\n2}", `{"last":true}`}
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d = %q, want %q", i, got[i], want[i])
		}
	}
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
