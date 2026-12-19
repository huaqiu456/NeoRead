// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { OpenCodeConnectionPanel } from "./OpenCodeConnectionPanel";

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
          installed
          connected={false}
          checking={false}
          onBack={vi.fn()}
          onCheck={onCheck}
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
