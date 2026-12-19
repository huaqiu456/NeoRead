import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { expect, test, vi } from "vitest";
import { connectionProvider, loginConnection } from "./connections";
import { loginInteraction } from "./login-interaction";
import { runTranslation } from "./runtime";
import { RunDiagnostics } from "./run-diagnostics";
import type { AgentRequest } from "./protocol";

test.each(["opencode", "opencode-go"] as const)(
  "uses the native %s API key and routing session",
  async (provider) => {
    const dir = await mkdtemp(join(tmpdir(), "neoread-opencode-"));
    const connection = { provider, authPath: join(dir, "auth.json") };
    const signal = new AbortController().signal;
    try {
      await loginConnection(
        connection,
        "test-device",
        loginInteraction(signal, () => {}),
        "fixture-key",
      );
      const model = connectionProvider(connection)
        .getModels()
        .find((m) => m.api === "openai-completions" && m.cost.input > 0)!;
      const baseUrl =
        "https://opencode.ai/inference" +
        (provider === "opencode-go" ? "/go" : "") +
        "/openai/v1";
      const input: AgentRequest = {
        runId: "test-session",
        prompt: "test",
        system: "",
        connection,
        key: "",
        model: { ...model, api: "openai-completions", baseUrl },
        effort: "off",
        payload: null,
        tools: [],
      };
      const fetch = vi.fn(
        async (url: RequestInfo | URL, options?: RequestInit) => {
          expect(String(url)).toBe(baseUrl + "/chat/completions");
          const headers = new Headers(options?.headers);
          expect(headers.get("authorization")).toBe("Bearer fixture-key");
          expect(headers.get("x-opencode-session")).toBe("test-session");
          const choices = [
            { delta: { content: "answer" }, finish_reason: null },
            { delta: {}, finish_reason: "stop" },
          ];
          const body =
            choices
              .map(
                (
                  choice,
                ) => `data: ${JSON.stringify({ id: "completion", object: "chat.completion.chunk", model: model.id, choices: [{ index: 0, ...choice }] })}

`,
              )
              .join("") +
            `data: [DONE]

`;
          return new Response(body, {
            headers: { "Content-Type": "text/event-stream" },
          });
        },
      );
      vi.stubGlobal("fetch", fetch);
      const result = await runTranslation(
        input,
        () => {},
        signal,
        new RunDiagnostics(),
      );
      expect(result.text).toBe("answer");
      expect(fetch).toHaveBeenCalledTimes(1);
    } finally {
      vi.unstubAllGlobals();
      await rm(dir, { recursive: true, force: true });
    }
  },
);
