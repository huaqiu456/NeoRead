package neoread

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"neoread.local/server/internal/runtimeenv"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// opencodeAdapter talks to the user's own OpenCode CLI as an ACP agent. It is
// a standalone provider: it does not import or copy OpenCode credentials, and
// it does not go through the Pi OAuth connections. Each run uses a private
// temporary directory and rejects every tool/permission request from the
// agent so OpenCode cannot read or write files on NeoRead's behalf.
type opencodeAdapter struct {
	root  string
	model string
}

// npm/pnpm on Windows can expose OpenCode only through a command shim.
// Prefer the native executable when it is installed beside that shim.
func openCodePath() (string, error) {
	path, err := exec.LookPath("opencode")
	if err != nil || runtime.GOOS != "windows" {
		return path, err
	}
	if strings.EqualFold(filepath.Ext(path), ".cmd") {
		native := filepath.Join(filepath.Dir(path), "node_modules", "@opencode", "cli", "bin", "opencode.exe")
		if info, err := os.Stat(native); err == nil && !info.IsDir() {
			return native, nil
		}
	}
	return path, nil
}

// The only arguments passed here are NeoRead's fixed ACP, models and version commands.
func openCodeCommand(ctx context.Context, action string) *exec.Cmd {
	path, err := openCodePath()
	if err != nil {
		return runtimeenv.CommandContext(ctx, "opencode", action)
	}
	if runtime.GOOS == "windows" && (strings.EqualFold(filepath.Ext(path), ".cmd") || strings.EqualFold(filepath.Ext(path), ".bat")) {
		return runtimeenv.CommandContext(ctx, "cmd.exe", "/d", "/c", filepath.Base(path), action)
	}
	return runtimeenv.CommandContext(ctx, path, action)
}

type opencodeRPC struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    io.ReadCloser
	scan      *bufio.Scanner
	mu        sync.Mutex
	cancelMsg map[string]any
}

func (r *opencodeRPC) send(msg map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return json.NewEncoder(r.stdin).Encode(msg)
}

func (r *opencodeRPC) requestCancel() {
	if r.cancelMsg == nil {
		return
	}
	_ = r.send(r.cancelMsg)
}

func (a opencodeAdapter) Stream(ctx context.Context, req GenerateRequest, emit func(ProviderEvent) error) (GenerateResult, error) {
	work, err := os.MkdirTemp(filepath.Join(a.root, "ai-work"), "opencode-")
	if err != nil {
		return GenerateResult{}, generationError(ErrorConfiguration, "无法创建隔离的 Agent 工作目录")
	}
	defer os.RemoveAll(work)

	child, cancel := context.WithCancel(context.WithoutCancel(ctx))
	cmd := openCodeCommand(child, "acp")
	cmd.Dir = work
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 3 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return GenerateResult{}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		_ = stdin.Close()
		return GenerateResult{}, err
	}
	if err = cmd.Start(); err != nil {
		cancel()
		_ = stdin.Close()
		_ = stdout.Close()
		return GenerateResult{}, generationError(ErrorConfiguration, "无法启动 OpenCode ACP，请检查 CLI 安装与登录")
	}
	scan := bufio.NewScanner(stdout)
	scan.Buffer(make([]byte, 4096), 8<<20)
	rpc := &opencodeRPC{cmd: cmd, stdin: stdin, stdout: stdout, scan: scan}
	stop := context.AfterFunc(ctx, func() {
		rpc.requestCancel()
		cancel()
	})
	defer func() {
		stop()
		cancel()
		_ = stdin.Close()
		_ = stdout.Close()
		_ = cmd.Wait()
	}()

	var text strings.Builder
	sessionID := ""
	request := func(id int, method string, params any) (json.RawMessage, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err := rpc.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
			return nil, err
		}
		for scan.Scan() {
			var msg struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			if !utf8.Valid(scan.Bytes()) || json.Unmarshal(scan.Bytes(), &msg) != nil {
				return nil, generationError(ErrorProtocol, "OpenCode ACP 输出协议无效")
			}
			// Deny all agent-side requests (tools, permissions) and unsolicited
			// client operations. NeoRead exposes no filesystem or shell tools.
			if msg.Method != "" && len(msg.ID) > 0 {
				response := map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32601, "message": "NeoRead does not expose this operation"}}
				if msg.Method == "session/request_permission" {
					delete(response, "error")
					response["result"] = map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}
				}
				_ = rpc.send(response)
				continue
			}
			if msg.Method == "session/update" {
				var update struct {
					SessionID string `json:"sessionId"`
					Update    struct {
						Type    string `json:"sessionUpdate"`
						Content struct {
							Type string `json:"type"`
							Text string `json:"text"`
						} `json:"content"`
					} `json:"update"`
				}
				_ = json.Unmarshal(msg.Params, &update)
				if ctx.Err() == nil && id == 3 && sessionID != "" && update.SessionID == sessionID && update.Update.Type == "agent_message_chunk" && update.Update.Content.Type == "text" {
					if text.Len()+len(update.Update.Content.Text) > 1<<20 {
						return nil, generationError(ErrorLimit, "OpenCode 回答过长")
					}
					text.WriteString(update.Update.Content.Text)
					if emit != nil {
						if err := emit(ProviderEvent{Text: update.Update.Content.Text}); err != nil {
							return nil, err
						}
					}
				}
			}
			if string(msg.ID) == fmt.Sprint(id) {
				if len(msg.Error) > 0 && string(msg.Error) != "null" {
					var rpcError struct {
						Code    int    `json:"code"`
						Message string `json:"message"`
					}
					if json.Unmarshal(msg.Error, &rpcError) == nil && (rpcError.Code == -32000 || strings.EqualFold(rpcError.Message, "auth_required")) {
						return nil, generationError(ErrorAuthentication, "请运行 opencode auth login 完成登录，再重新检测")
					}
					return nil, generationError(ErrorUpstream, "OpenCode 请求失败，请检查登录、网络、模型或额度")
				}
				return msg.Result, nil
			}
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, generationError(ErrorNetwork, "OpenCode ACP 连接中断")
	}

	init, err := request(1, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]string{"name": "neoread", "version": "1"},
	})
	if err != nil {
		return GenerateResult{}, err
	}
	var version struct {
		ProtocolVersion int `json:"protocolVersion"`
	}
	if json.Unmarshal(init, &version) != nil || version.ProtocolVersion != 1 {
		return GenerateResult{}, generationError(ErrorProtocol, "OpenCode ACP 协商版本不支持")
	}
	if len(req.Input.images()) > 0 {
		var caps struct {
			AgentCapabilities struct {
				Prompt struct {
					Image bool `json:"image"`
				} `json:"promptCapabilities"`
			} `json:"agentCapabilities"`
		}
		_ = json.Unmarshal(init, &caps)
		if !caps.AgentCapabilities.Prompt.Image {
			return GenerateResult{}, generationError(ErrorCapability, "当前 OpenCode 模型不支持图片输入")
		}
	}

	raw, err := request(2, "session/new", map[string]any{"cwd": work, "mcpServers": []any{}})
	if err != nil {
		return GenerateResult{}, err
	}
	var session struct {
		ID string `json:"sessionId"`
	}
	_ = json.Unmarshal(raw, &session)
	if session.ID == "" {
		return GenerateResult{}, generationError(ErrorProtocol, "OpenCode 会话无效")
	}
	sessionID = session.ID
	rpc.cancelMsg = map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]string{"sessionId": sessionID}}
	if a.model != "" {
		if _, err = request(4, "session/set_config_option", map[string]any{"sessionId": sessionID, "configId": "model", "value": a.model}); err != nil {
			return GenerateResult{}, err
		}
	}

	parts := []any{map[string]string{"type": "text", "text": req.Input.Prompt}}
	for _, image := range req.Input.images() {
		parts = append(parts, map[string]string{"type": "image", "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(image)})
	}
	raw, err = request(3, "session/prompt", map[string]any{"sessionId": sessionID, "prompt": parts})
	if err != nil {
		return GenerateResult{}, err
	}
	var stopped struct {
		Reason string `json:"stopReason"`
	}
	_ = json.Unmarshal(raw, &stopped)
	if ctx.Err() != nil {
		return GenerateResult{}, ctx.Err()
	}
	if stopped.Reason != "end_turn" || text.Len() == 0 {
		kind := ErrorUpstream
		if stopped.Reason == "max_tokens" || stopped.Reason == "max_turn_requests" {
			kind = ErrorLimit
		}
		if stopped.Reason == "cancelled" {
			kind = ErrorCanceled
		}
		return GenerateResult{}, generationError(kind, "OpenCode 未完成回答")
	}
	return GenerateResult{Text: text.String(), FinishReason: "stop"}, nil
}

// discoverOpenCodeModels uses `opencode models`, which lists models from the
// user's OpenCode configuration without reading credential files or sending a
// model turn.
func discoverOpenCodeModels(ctx context.Context, root string) ([]AgentModel, error) {
	work, err := os.MkdirTemp(filepath.Join(root, "ai-work"), "models-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	child, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := openCodeCommand(child, "models")
	cmd.Dir, cmd.Stderr = work, io.Discard
	output, err := cmd.Output()
	if err != nil {
		return nil, generationError(ErrorConfiguration, "无法获取 OpenCode 模型列表，请检查 CLI 安装与登录")
	}
	models := []AgentModel{}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		id := strings.TrimSpace(line)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		models = append(models, AgentModel{ID: id, Name: id, Default: len(models) == 0})
	}
	if len(models) == 0 {
		return nil, errors.New("OpenCode 未返回模型")
	}
	return taskRecommendations("opencode", models), nil
}
