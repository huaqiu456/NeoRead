import { t } from "./i18n";
import { api } from "@neoread/api";
import type { Provider } from "@neoread/core";
import { Button } from "@neoread/ui/components/button";
import { Input } from "@neoread/ui/components/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@neoread/ui/components/select";
import { ChevronLeft, LoaderCircle } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { CopyButton } from "./CopyButton";
import { copyText } from "./chat/clipboard";
import { ProviderIcon } from "./ProviderIdentity";
import { openExternalLink } from "./reading-links";

const loginCommand = "opencode auth login";
const installCommand = "npm install -g @opencode/cli";

function Command({ command }: { command: string }) {
  return (
    <div className="flex items-center gap-2">
      <code className="min-w-0 flex-1 rounded-md border bg-muted px-3 py-2 text-sm break-all select-all">
        {command}
      </code>
      <CopyButton
        onCopy={() => copyText(command)}
        size="icon-sm"
        variant="outline"
      />
    </div>
  );
}

export function OpenCodeConnectionPanel({
  provider,
  connected,
  checking,
  error,
  onBack,
  onCheck,
  onProvider,
}: {
  provider?: Provider;
  connected: boolean;
  checking: boolean;
  error?: string;
  onBack: () => void;
  onCheck: () => void;
  onProvider: (provider: Provider) => void;
}) {
  const [busy, setBusy] = useState<
    "mode" | "install" | "login" | "save" | "disconnect" | ""
  >("");
  const [failure, setFailure] = useState("");
  const [plan, setPlan] = useState<"go" | "zen">(
    provider?.openCodePlan ?? "go",
  );
  const [key, setKey] = useState("");
  const operation = useRef<AbortController | undefined>(undefined);
  useEffect(() => () => operation.current?.abort(), []);
  const mode = provider?.openCodeMode ?? "cli";
  const installed = provider?.cliInstalled ?? provider?.installed ?? false;
  const login = window.neoreadDesktop?.openOpenCodeLogin;
  const perform = async (
    action: typeof busy,
    run: (signal: AbortSignal) => Promise<void>,
  ) => {
    const controller = new AbortController();
    operation.current = controller;
    setBusy(action);
    setFailure("");
    try {
      await run(controller.signal);
    } catch (error) {
      if (!controller.signal.aborted)
        setFailure(error instanceof Error ? error.message : String(error));
    } finally {
      if (operation.current === controller) {
        operation.current = undefined;
        if (!controller.signal.aborted) setBusy("");
      }
    }
  };
  const changeMode = (mode: "cli" | "native") =>
    void perform("mode", async () => {
      const next = await api.setOpenCodeMode(mode);
      onProvider(next);
      setPlan(next.openCodePlan ?? "go");
      setKey("");
      onCheck();
    });
  const reload = async () => {
    const next = (await api.providers()).find((p) => p.id === "opencode");
    if (next) onProvider(next);
    onCheck();
  };
  return (
    <div>
      <div className="flex items-center gap-2 border-b px-3 py-3">
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={t("返回 Agent 设置")}
          onClick={onBack}
          disabled={!!busy}
        >
          <ChevronLeft />
        </Button>
        <ProviderIcon provider="opencode" size={24} />
        <h3 className="text-sm font-medium">OpenCode</h3>
        <span className="ml-auto pr-2 text-xs text-muted-foreground">
          {connected
            ? t("已连接")
            : mode === "cli" && !installed
              ? t("未安装")
              : t("未连接")}
        </span>
      </div>
      <div className="space-y-4 p-5">
        <div
          className="flex flex-wrap gap-2"
          role="group"
          aria-label={t("接入方式")}
        >
          <Button
            variant={mode === "cli" ? "default" : "outline"}
            disabled={!!busy}
            aria-pressed={mode === "cli"}
            onClick={() => mode !== "cli" && changeMode("cli")}
          >
            CLI (ACP)
          </Button>
          <Button
            variant={mode === "native" ? "default" : "outline"}
            disabled={!!busy}
            aria-pressed={mode === "native"}
            onClick={() => mode !== "native" && changeMode("native")}
          >
            {t("原生 API Key")}
          </Button>
        </div>
        {mode === "cli" ? (
          <>
            {!installed ? (
              <>
                <p className="text-sm text-muted-foreground">
                  {t(
                    "可自行安装 OpenCode CLI，或使用 npm 一键安装（需要 Node.js/npm）。",
                  )}
                </p>
                <Command command={installCommand} />
                <div className="flex flex-wrap gap-2">
                  <Button
                    disabled={!!busy}
                    onClick={() =>
                      void perform("install", async (signal) => {
                        onProvider(await api.installOpenCode(signal));
                        onCheck();
                      })
                    }
                  >
                    {busy === "install" && (
                      <LoaderCircle className="animate-spin" />
                    )}
                    {busy === "install"
                      ? t("正在安装 OpenCode")
                      : t("通过 npm 安装")}
                  </Button>
                  <Button
                    variant="outline"
                    onClick={() =>
                      openExternalLink("https://opencode.ai/docs/")
                    }
                  >
                    {t("打开 OpenCode 安装说明")}
                  </Button>
                </div>
              </>
            ) : (
              <>
                <p className="text-sm text-muted-foreground">
                  {t(
                    "在 OpenCode 终端中选择模型服务和登录方式，按提示完成浏览器授权或输入密钥。",
                  )}
                </p>
                <Command command={loginCommand} />
                {login && (
                  <Button
                    disabled={!!busy}
                    onClick={() =>
                      void perform("login", async () => {
                        try {
                          await login();
                        } catch {
                          throw new Error(
                            t("无法打开终端，请复制登录命令后手动运行。"),
                          );
                        }
                      })
                    }
                  >
                    {busy === "login" && (
                      <LoaderCircle className="animate-spin" />
                    )}
                    {t("打开终端登录")}
                  </Button>
                )}
              </>
            )}
          </>
        ) : (
          <div className="space-y-3">
            <p className="text-sm text-muted-foreground">
              {t("通过内置 Pi SDK 直接调用 OpenCode Go 或 Zen，无需安装 CLI。")}
            </p>
            <Select
              value={plan}
              disabled={!!busy}
              onValueChange={(value) => {
                if (value === "go" || value === "zen") setPlan(value);
              }}
            >
              <SelectTrigger aria-label={t("OpenCode 服务")}>
                <SelectValue>
                  {plan === "go" ? "OpenCode Go" : "OpenCode Zen"}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="go">OpenCode Go</SelectItem>
                <SelectItem value="zen">OpenCode Zen</SelectItem>
              </SelectContent>
            </Select>
            <Input
              type="password"
              autoComplete="off"
              aria-label="API Key"
              placeholder={
                provider?.nativeConnected && provider.openCodePlan === plan
                  ? t("已保存 API Key，输入新密钥可替换")
                  : "API Key"
              }
              value={key}
              onChange={(event) => setKey(event.target.value)}
              disabled={!!busy}
            />
            <div className="flex flex-wrap gap-2">
              <Button
                disabled={!!busy || !key.trim()}
                onClick={() =>
                  void perform("save", async (signal) => {
                    await api.connectPiProvider("opencode", signal, () => {}, {
                      key: key.trim(),
                      plan,
                    });
                    setKey("");
                    await reload();
                  })
                }
              >
                {busy === "save" && <LoaderCircle className="animate-spin" />}
                {t("保存并连接")}
              </Button>
              <Button
                variant="outline"
                onClick={() => openExternalLink("https://opencode.ai/console")}
              >
                {t("获取 API Key")}
              </Button>
              {provider?.nativeConnected && (
                <Button
                  variant="ghost"
                  disabled={!!busy}
                  onClick={() =>
                    void perform("disconnect", async () => {
                      await api.disconnectPiProvider("opencode");
                      await reload();
                    })
                  }
                >
                  {t("断开连接")}
                </Button>
              )}
            </div>
          </div>
        )}
        {failure && (
          <p role="alert" className="text-sm text-destructive break-words">
            {failure}
          </p>
        )}
        {error && !checking && !failure && (
          <p role="status" className="text-sm text-muted-foreground">
            {error}
          </p>
        )}
        <Button
          variant="outline"
          disabled={checking || !!busy}
          onClick={onCheck}
        >
          {checking && <LoaderCircle className="animate-spin" />}
          {t("重新检测")}
        </Button>
      </div>
    </div>
  );
}
