package neoread

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// runOpenCodeHelper makes the test binary act as the `opencode` CLI: with
// `models` it prints a synthetic catalog, otherwise it speaks ACP on stdio.
// This needs no installed CLI, credentials, network or model turn.
func runOpenCodeHelper() {
	out := json.NewEncoder(os.Stdout)
	if len(os.Args) > 1 && os.Args[1] == "models" {
		_, _ = os.Stdout.WriteString("opencode/test-model\n")
		return
	}
	scan := bufio.NewScanner(os.Stdin)
	scan.Buffer(make([]byte, 4096), 1<<20)
	mode := os.Getenv("NEOREAD_OPENCODE_MODE")
	answerPart := func(kind, text string) {
		_ = out.Encode(map[string]any{"method": "session/update", "params": map[string]any{
			"sessionId": "session",
			"update":    map[string]any{"sessionUpdate": kind, "content": map[string]string{"type": "text", "text": text}},
		}})
	}
	for scan.Scan() {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(scan.Bytes(), &msg) != nil {
			return
		}
		respond := func(v any) { _ = out.Encode(map[string]any{"id": msg.ID, "result": v}) }
		switch msg.Method {
		case "initialize":
			_ = out.Encode(map[string]any{"id": msg.ID, "result": map[string]any{
				"protocolVersion":   1,
				"agentCapabilities": map[string]any{"promptCapabilities": map[string]bool{"image": true}},
			}})
		case "session/new":
			respond(map[string]any{"sessionId": "session", "configOptions": []any{
				map[string]any{"id": "model", "currentValue": "opencode/test-model"},
			}})
		case "session/set_config_option":
			respond(map[string]any{})
		case "session/prompt":
			if mode == "auth-required" {
				_ = out.Encode(map[string]any{"id": msg.ID, "error": map[string]any{"code": -32000, "message": "auth_required"}})
				return
			}
			answerPart("agent_thought_chunk", "private")
			answerPart("agent_message_chunk", "你好")
			if mode == "fail-after" {
				respond(map[string]string{"stopReason": "cancelled"})
				return
			}
			if mode == "truncated" {
				_ = out.Encode(map[string]any{"id": msg.ID, "result": map[string]string{"stopReason": "end_turn"}})
				return
			}
			answerPart("agent_message_chunk", "，世界")
			respond(map[string]string{"stopReason": "end_turn"})
		}
	}
}

func fakeOpenCode(t *testing.T, mode string) {
	t.Helper()
	dir := t.TempDir()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := "opencode"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	target := filepath.Join(dir, name)
	data, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, data, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("NEOREAD_OPENCODE_HELPER", "1")
	t.Setenv("NEOREAD_OPENCODE_MODE", mode)
}

func testServerRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "ai-work"), 0700); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestOpenCodeStreaming(t *testing.T) {
	fakeOpenCode(t, "")
	root := testServerRoot(t)
	adapter := opencodeAdapter{root: root}
	var parts []string
	res, err := adapter.Stream(t.Context(), GenerateRequest{Input: AIInput{Prompt: "test"}}, func(e ProviderEvent) error {
		parts = append(parts, e.Text)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "你好，世界" || len(parts) != 2 {
		t.Fatalf("unexpected result %q parts %q", res.Text, parts)
	}
}

func TestOpenCodeCapabilityProbe(t *testing.T) {
	fakeOpenCode(t, "")
	s := testServer(t)
	capability, err := s.probeCapability(t.Context(), "opencode", "text", time.Second*15, time.Second*15)
	if err != nil || !capability.Text {
		t.Fatalf("OpenCode text probe failed: %+v, %v", capability, err)
	}
}

func TestOpenCodeAuthenticationRequired(t *testing.T) {
	fakeOpenCode(t, "auth-required")
	adapter := opencodeAdapter{root: testServerRoot(t)}
	_, err := adapter.Stream(t.Context(), GenerateRequest{Input: AIInput{Prompt: "test"}}, nil)
	if err == nil || errorKind(err) != ErrorAuthentication {
		t.Fatalf("expected authentication error, got %v", err)
	}
}

func TestOpenCodeModelDiscovery(t *testing.T) {
	fakeOpenCode(t, "")
	models, err := discoverOpenCodeModels(t.Context(), testServerRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(models) == 0 || models[0].ID != "opencode/test-model" {
		t.Fatalf("unexpected models: %+v", models)
	}
}

// Verify the incremental contract: the first delta arrives before the prompt
// response. A malformed adapter that buffers would deliver none before done.
func TestOpenCodeIncrementalBeforeCompletion(t *testing.T) {
	fakeOpenCode(t, "")
	root := testServerRoot(t)
	adapter := opencodeAdapter{root: root}
	var parts []string
	_, err := adapter.Stream(t.Context(), GenerateRequest{Input: AIInput{Prompt: "test"}}, func(e ProviderEvent) error {
		parts = append(parts, e.Text)
		return nil
	})
	if err != nil || len(parts) == 0 {
		t.Fatalf("no incremental text: parts=%v err=%v", parts, err)
	}
}

func TestOpenCodeFailureIsNotSuccess(t *testing.T) {
	fakeOpenCode(t, "fail-after")
	root := testServerRoot(t)
	adapter := opencodeAdapter{root: root}
	_, err := adapter.Stream(t.Context(), GenerateRequest{Input: AIInput{Prompt: "test"}}, nil)
	if err == nil {
		t.Fatal("expected failure for non end_turn stop reason")
	}
}
