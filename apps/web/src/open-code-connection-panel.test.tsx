// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { api } from "@neoread/api";
import { OpenCodeConnectionPanel } from "./OpenCodeConnectionPanel";
vi.mock("@neoread/api", () => ({
  api: { installOpenCode: vi.fn(), setOpenCodeMode: vi.fn() },
}));

it("opens the CLI login and lets the user recheck afterwards", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const login = vi.fn(async () => {});
  vi.stubGlobal("neoreadDesktop", { openOpenCodeLogin: login });
  const onCheck = vi.fn();
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  try {
    await act(async () =>
      root.render(
        <OpenCodeConnectionPanel
          provider={{
            id: "opencode",
            installed: true,
            authenticated: false,
            status: "请测试可用性",
            openCodeMode: "cli",
            cliInstalled: true,
          }}
          connected={false}
          checking={false}
          onBack={vi.fn()}
          onCheck={onCheck}
          onProvider={vi.fn()}
        />,
      ),
    );
    const button = (label: string) =>
      [...host.querySelectorAll("button")].find(
        (element) => element.textContent?.trim() === label,
      )!;
    await act(async () => button("打开终端登录").click());
    expect(login).toHaveBeenCalledTimes(1);
    expect(onCheck).not.toHaveBeenCalled();
    await act(async () => button("重新检测").click());
    expect(onCheck).toHaveBeenCalledTimes(1);
  } finally {
    act(() => root.unmount());
    host.remove();
    vi.unstubAllGlobals();
  }
});

it("offers npm installation and displays the failure reason", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const install = vi
    .spyOn(api, "installOpenCode")
    .mockRejectedValue(new Error("npm registry 拒绝下载"));
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  try {
    await act(async () =>
      root.render(
        <OpenCodeConnectionPanel
          provider={{
            id: "opencode",
            installed: false,
            authenticated: false,
            status: "未安装",
            openCodeMode: "cli",
            cliInstalled: false,
          }}
          connected={false}
          checking={false}
          onBack={vi.fn()}
          onCheck={vi.fn()}
          onProvider={vi.fn()}
        />,
      ),
    );
    expect(host.textContent).toContain("npm install -g @opencode/cli");
    const button = [...host.querySelectorAll("button")].find(
      (button) => button.textContent?.trim() === "通过 npm 安装",
    )!;
    await act(async () => button.click());
    expect(install).toHaveBeenCalledTimes(1);
    expect(host.querySelector('[role="alert"]')?.textContent).toContain(
      "npm registry 拒绝下载",
    );
  } finally {
    act(() => root.unmount());
    host.remove();
    install.mockRestore();
    vi.unstubAllGlobals();
  }
});

it("can select native API key mode without a CLI", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const onProvider = vi.fn();
  const check = vi.fn();
  const native = {
    id: "opencode",
    installed: false,
    authenticated: false,
    status: "未连接",
    openCodeMode: "native",
    cliInstalled: false,
  } as const;
  const switchMode = vi.spyOn(api, "setOpenCodeMode").mockResolvedValue(native);
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  try {
    const render = async (
      provider: Parameters<typeof OpenCodeConnectionPanel>[0]["provider"],
    ) =>
      act(async () =>
        root.render(
          <OpenCodeConnectionPanel
            provider={provider}
            connected={false}
            checking={false}
            onBack={vi.fn()}
            onCheck={check}
            onProvider={onProvider}
          />,
        ),
      );
    await render({ ...native, openCodeMode: "cli" });
    const button = [...host.querySelectorAll("button")].find(
      (button) => button.textContent?.trim() === "原生 API Key",
    )!;
    await act(async () => button.click());
    expect(switchMode).toHaveBeenCalledWith("native");
    expect(onProvider).toHaveBeenCalledWith(native);
    await render(native);
    expect(host.querySelector('input[type="password"]')).not.toBeNull();
    expect(host.textContent).not.toContain("通过 npm 安装");
  } finally {
    act(() => root.unmount());
    host.remove();
    switchMode.mockRestore();
    vi.unstubAllGlobals();
  }
});
