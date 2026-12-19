package neoread

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"neoread.local/server/internal/runtimeenv"
)

func openCodeSpec(plan string) (piProviderSpec, bool) {
	switch plan {
	case "go":
		return piProviderSpec{"opencode-go", "https://opencode.ai/inference/go", "openai"}, true
	case "zen":
		return piProviderSpec{"opencode", "https://opencode.ai/inference", "openai"}, true
	default:
		return piProviderSpec{}, false
	}
}

// The Pi catalog identifies each model's API family. Use OpenCode's documented
// family-specific inference routes for the selected subscription.
func openCodeEndpoint(provider, api string) (base, protocol string, ok bool) {
	base = "https://opencode.ai/inference"
	if provider == "opencode-go" {
		base += "/go"
	} else if provider != "opencode" {
		return "", "", false
	}
	switch api {
	case "openai-completions":
		return base + "/openai/v1", "openai", true
	case "openai-responses":
		return base + "/openai/v1", "responses", true
	case "anthropic-messages":
		return base + "/anthropic/v1", "anthropic", true
	case "google-generative-ai":
		return base + "/google/v1beta", "gemini", true
	default:
		return "", "", false
	}
}

func (s *Server) openCodeMode() string {
	value, _ := os.ReadFile(filepath.Join(s.piAuthDir("opencode"), "mode"))
	if string(value) == "native" {
		return "native"
	}
	return "cli"
}

func openCodeSelection(c AIConfig) string {
	if c.openCodeMode != "native" {
		return "cli"
	}
	connection := c.piConnections["opencode"]
	if connection.pi == nil {
		return "native"
	}
	return "native:" + connection.pi.Provider
}

func (s *Server) setOpenCodeMode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode string `json:"mode"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Mode != "cli" && body.Mode != "native" {
		fail(w, 400, "无效的 OpenCode 接入方式")
		return
	}
	if _, busy := s.piLogins.LoadOrStore("opencode", true); busy {
		fail(w, 409, "OpenCode 正在连接或安装，请稍后再试")
		return
	}
	defer s.piLogins.Delete("opencode")
	s.configMu.Lock()
	err := atomicFile(filepath.Join(s.piAuthDir("opencode"), "mode"), []byte(body.Mode))
	s.configMu.Unlock()
	if err != nil {
		fail(w, 500, "无法保存 OpenCode 接入方式")
		return
	}
	s.modelMu.Lock()
	delete(s.modelCache, "opencode")
	s.modelMu.Unlock()
	s.diagnosticEvent(slog.LevelInfo, "agent.opencode.mode", "requestId", requestID(r.Context()), "mode", body.Mode)
	respond(w, 200, s.openCodeProvider(s.aiConfig()))
}

const openCodePackage = "@opencode/cli"

// Keep only a bounded tail of npm output. Raw npm output can contain private
// registry URLs or credentials, so only controlled failure categories leave the server.
type npmOutput struct{ tail []byte }

func (b *npmOutput) Write(p []byte) (int, error) {
	const limit = 16 << 10
	n := len(p)
	if n >= limit {
		b.tail = append(b.tail[:0], p[n-limit:]...)
		return n, nil
	}
	if len(b.tail)+n > limit {
		b.tail = append(b.tail[:0], b.tail[len(b.tail)+n-limit:]...)
	}
	b.tail = append(b.tail, p...)
	return n, nil
}
func npmInstallFailure(err error, output string) (code, message string) {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout", "安装超时，请检查 npm 网络连接后重试"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled", "安装已取消"
	}
	for _, item := range []struct {
		codes         []string
		code, message string
	}{
		{[]string{"EACCES", "EPERM"}, "permission", "npm 没有全局安装权限，请检查 npm 全局目录权限"},
		{[]string{"ENOTFOUND", "EAI_AGAIN", "ECONNRESET", "ETIMEDOUT", "ECONNREFUSED", "CERT_"}, "network", "npm 下载失败，请检查网络、代理或 npm registry"},
		{[]string{"E401", "E403"}, "registry_auth", "npm registry 拒绝下载，请检查 registry 认证或权限"},
		{[]string{"E404"}, "package_not_found", "npm registry 未找到 OpenCode 软件包，请检查 registry"},
		{[]string{"ENOSPC"}, "disk_space", "磁盘空间不足"},
		{[]string{"EBADPLATFORM", "EBADENGINE"}, "platform", "当前系统架构或 Node.js 版本不受支持"},
	} {
		for _, value := range item.codes {
			if strings.Contains(output, value) {
				return item.code, item.message
			}
		}
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return "npm_exit", fmt.Sprintf("npm 安装失败（退出码 %d），请在终端手动运行安装命令查看详情", exit.ExitCode())
	}
	return "npm_start", "无法启动 npm，请确认已安装 Node.js 和 npm"
}

func (s *Server) installOpenCode(w http.ResponseWriter, r *http.Request) {
	if _, err := openCodePath(); err == nil {
		respond(w, 200, s.openCodeProvider(s.aiConfig()))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	if _, busy := s.piLogins.LoadOrStore("opencode", &piLoginSession{cancel: cancel}); busy {
		fail(w, 409, "OpenCode 正在连接或安装，请稍后再试")
		return
	}
	defer s.piLogins.Delete("opencode")
	started := time.Now()
	s.diagnosticEvent(slog.LevelInfo, "agent.opencode.install_start", "requestId", requestID(ctx))
	code := ""
	defer func() {
		level := slog.LevelInfo
		if code != "" && code != "cancelled" {
			level = slog.LevelError
		}
		s.diagnosticEvent(level, "agent.opencode.install_finish", "requestId", requestID(ctx), "errorCode", code, "durationMs", time.Since(started).Milliseconds())
	}()
	npm, err := exec.LookPath("npm")
	if err != nil {
		code = "npm_missing"
		fail(w, 400, "未找到 npm，请先安装 Node.js 和 npm，或手动安装 OpenCode")
		return
	}
	args := []string{"install", "-g", openCodePackage, "--no-audit", "--no-fund"}
	if runtime.GOOS == "windows" && strings.EqualFold(filepath.Ext(npm), ".cmd") {
		args = append([]string{"/d", "/c", "npm.cmd"}, args...)
		npm = "cmd.exe"
	}
	cmd := runtimeenv.CommandContext(ctx, npm, args...)
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	output := &npmOutput{}
	cmd.Stdout, cmd.Stderr = output, output
	cmd.WaitDelay = 3 * time.Second
	isolatePiProcess(cmd)
	err = cmd.Start()
	if err == nil {
		group, attachErr := attachPiProcessGroup(cmd)
		if attachErr != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			err = attachErr
		} else {
			var once sync.Once
			cleanup := func() { once.Do(group.kill) }
			stop := context.AfterFunc(ctx, cleanup)
			err = cmd.Wait()
			stop()
			cleanup()
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		var message string
		code, message = npmInstallFailure(err, string(output.tail))
		if r.Context().Err() == nil {
			fail(w, 502, message)
		}
		return
	}
	if _, err := openCodePath(); err != nil {
		code = "path_missing"
		fail(w, 502, "npm 安装已完成，但 NeoRead 未找到 OpenCode CLI，请将 npm 全局目录加入 PATH 后重新启动")
		return
	}
	// npm can create a shell shim even when the native postinstall failed.
	verifyCtx, stopVerify := context.WithTimeout(ctx, 15*time.Second)
	defer stopVerify()
	version := openCodeCommand(verifyCtx, "--version")
	if err := version.Run(); err != nil {
		code = "cli_start_failed"
		fail(w, 502, "npm 安装已完成，但 OpenCode 无法启动，请确认 npm 允许安装脚本并检查 Node.js 版本")
		return
	}
	s.modelMu.Lock()
	delete(s.modelCache, "opencode")
	s.modelMu.Unlock()
	respond(w, 200, s.openCodeProvider(s.aiConfig()))
}
