import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ErrorBoundary } from "./ErrorBoundary";

function Boom({ shouldThrow, message }: { shouldThrow: boolean; message?: string }) {
  if (shouldThrow) {
    throw new Error(message ?? "synthetic render crash");
  }
  return <div data-testid="healthy-view">normal content</div>;
}

describe("ErrorBoundary fallback and recovery", () => {
  let container: HTMLDivElement;
  let root: Root;
  let consoleErrorSpy: ReturnType<typeof vi.spyOn>;

  beforeEach(() => {
    (globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
    consoleErrorSpy = vi.spyOn(console, "error").mockImplementation(() => {});
  });

  afterEach(async () => {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    consoleErrorSpy.mockRestore();
  });

  it("renders children normally when no error is thrown", async () => {
    await act(async () => {
      root.render(
        <ErrorBoundary resetKey="route-a">
          <Boom shouldThrow={false} />
        </ErrorBoundary>,
      );
    });
    expect(container.textContent).toContain("normal content");
  });

  it("catches render error, displays chunk-update guidance, and resets when resetKey changes", async () => {
    await act(async () => {
      root.render(
        <ErrorBoundary resetKey="route-a">
          <Boom shouldThrow message="Failed to fetch dynamically imported module: /assets/Report.js" />
        </ErrorBoundary>,
      );
    });
    expect(container.textContent).toContain("页面资源已更新");
    expect(container.textContent).toContain("重试渲染");

    await act(async () => {
      root.render(
        <ErrorBoundary resetKey="route-b">
          <Boom shouldThrow={false} />
        </ErrorBoundary>,
      );
    });
    expect(container.textContent).toContain("normal content");
  });
});
