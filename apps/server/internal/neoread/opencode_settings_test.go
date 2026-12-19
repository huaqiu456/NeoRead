package neoread

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestOpenCodeModesAndNativeKey(t *testing.T) {
	s := testServer(t)
	if mode := s.openCodeMode(); mode != "cli" {
		t.Fatalf("default mode %q", mode)
	}
	setMode := func(mode string) {
		t.Helper()
		res := request(t, s, "PUT", "/api/ai/opencode/mode", strings.NewReader(`{"mode":"`+mode+`"}`))
		if res.Code != http.StatusOK {
			t.Fatalf("switch: %d %s", res.Code, res.Body.String())
		}
	}
	setMode("native")
	res := request(t, s, "POST", "/api/ai/auth/opencode", strings.NewReader(`{"plan":"go","key":"fixture-opencode-key"}`))
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"type":"complete"`) {
		t.Fatalf("native login: %d %s", res.Code, res.Body.String())
	}
	config := s.aiConfig()
	connection := config.piConnections["opencode"]
	if connection.pi == nil || connection.pi.Provider != "opencode-go" {
		t.Fatal("native Go connection missing")
	}
	var provider Provider
	meta := request(t, s, "GET", "/api/providers", nil)
	var entries []Provider
	if err := json.Unmarshal(meta.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.ID == "opencode" {
			provider = entry
		}
	}
	if provider.OpenCodePlan != "go" || provider.AuthMethod != "api_key" || !provider.Installed || strings.Contains(meta.Body.String(), "fixture-opencode-key") {
		t.Fatalf("unexpected provider metadata: %+v", provider)
	}
	models, err := s.modelCatalog(t.Context(), "opencode")
	if err != nil || len(models) == 0 || models[0].nativeAPI == "" {
		t.Fatalf("native catalog: %v, %d models", err, len(models))
	}
	adapter := s.taskGenerationService(config, taskChat).connections["opencode"].Adapter
	if _, ok := adapter.(piProviderAdapter); !ok {
		t.Fatal("native mode did not use Pi")
	}
	resolved, req, err := adapter.(piProviderAdapter).resolve(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	piReq, _, _ := newPiRequest(resolved, req)
	if piReq.Payload != nil || !strings.HasPrefix(piReq.Endpoint, "https://opencode.ai/inference/go/") {
		t.Fatalf("unexpected native endpoint %q", piReq.Endpoint)
	}
	setMode("cli")
	if _, ok := s.aiConfig().piConnections["opencode"]; ok {
		t.Fatal("CLI mode used native credentials")
	}
	if _, ok := s.generationService(s.aiConfig()).connections["opencode"].Adapter.(opencodeAdapter); !ok {
		t.Fatal("CLI mode missing ACP")
	}
	setMode("native")
	if c := s.aiConfig().piConnections["opencode"]; c.pi == nil || c.pi.AuthPath != connection.pi.AuthPath {
		t.Fatal("switch discarded native credentials")
	}
}
func TestOpenCodeNPMFailureReason(t *testing.T) {
	code, message := npmInstallFailure(context.DeadlineExceeded, "")
	if code != "timeout" || message == "" {
		t.Fatal("timeout not classified")
	}
	code, message = npmInstallFailure(context.Canceled, "secret-token")
	if code != "cancelled" || strings.Contains(message, "secret-token") {
		t.Fatal("cancelled not safely classified")
	}
	code, message = npmInstallFailure(nil, "npm error code EACCES registry-secret")
	if code != "permission" || strings.Contains(message, "registry-secret") {
		t.Fatal("permission not safely classified")
	}
}

func TestOpenCodeInstallMissingNPM(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	s := testServer(t)
	result := request(t, s, "POST", "/api/ai/opencode/install", nil)
	if result.Code != http.StatusBadRequest || !strings.Contains(result.Body.String(), "未找到 npm") {
		t.Fatalf("unexpected missing npm response: %d %s", result.Code, result.Body.String())
	}
}
