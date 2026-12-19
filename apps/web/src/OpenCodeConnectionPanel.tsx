import { t } from "./i18n";
import { Button } from "@neoread/ui/components/button";
import { ChevronLeft, LoaderCircle } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { CopyButton } from "./CopyButton";
import { copyText } from "./chat/clipboard";
import { ProviderIcon } from "./ProviderIdentity";
import { openExternalLink } from "./reading-links";

const loginCommand = "opencode auth login";

export function OpenCodeConnectionPanel({
  installed,
  connected,
  checking,
  error,
  onBack,
  onCheck,
}: {
  installed: boolean;
  connected: boolean;
  checking: boolean;
  error?: string;
  onBack: () => void;
  onCheck: () => void;
}) {
  const [opening, setOpening] = useState(false);
  const login = window.neoreadDesktop?.openOpenCodeLogin;
  return (
    <div>
      <div className="flex items-center gap-2 border-b px-3 py-3">
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={t("返回 Agent 设置")}
          onClick={onBack}
        >
          <ChevronLeft />
        </Button>
        <ProviderIcon provider="opencode" size={24} />
        <h3 className="text-sm font-medium">OpenCode</h3>
        <span className="ml-auto pr-2 text-xs text-muted-foreground">
          {connected ? t("已连接") : installed ? t("未连接") : t("未安装")}
        </span>
      </div>
      <div className="space-y-4 p-5">
        <p className="text-sm text-muted-foreground">
          {installed
            ? t(
                "在 OpenCode 终端中选择模型服务和登录方式，按提示完成浏览器授权或输入密钥。",
              )
            : t("请先安装 OpenCode CLI，然后完成登录。")}
        </p>
        {!installed && (
          <Button
            variant="outline"
            onClick={() => openExternalLink("https://opencode.ai/docs/")}
          >
            {t("打开 OpenCode 安装说明")}
          </Button>
        )}
        <div className="flex items-center gap-2">
          <code className="min-w-0 flex-1 rounded-md border bg-muted px-3 py-2 text-sm select-all">
            {loginCommand}
          </code>
          <CopyButton
            onCopy={() => copyText(loginCommand)}
            size="icon-sm"
            variant="outline"
          />
        </div>
        {error && !checking && (
          <p role="status" className="text-sm text-muted-foreground">
            {error}
          </p>
        )}
        <div className="flex flex-wrap gap-2">
          {login && installed && (
            <Button
              disabled={opening}
              onClick={async () => {
                setOpening(true);
                try {
                  await login();
                } catch {
                  toast.error(t("无法打开终端，请复制登录命令后手动运行。"));
                } finally {
                  setOpening(false);
                }
              }}
            >
              {opening && <LoaderCircle className="animate-spin" />}
              {t("打开终端登录")}
            </Button>
          )}
          <Button variant="outline" disabled={checking} onClick={onCheck}>
            {checking && <LoaderCircle className="animate-spin" />}
            {t("重新检测")}
          </Button>
        </div>
      </div>
    </div>
  );
}
