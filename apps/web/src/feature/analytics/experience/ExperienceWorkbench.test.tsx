import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ExperienceWorkbench } from "./ExperienceWorkbench";

const listErrorIssuesMock = vi.fn().mockResolvedValue({ items: [] });
const listErrorEventsMock = vi.fn().mockResolvedValue({ items: [] });
const fetchVitalsReportMock = vi.fn().mockResolvedValue({ total_samples: 0, metrics: [], paths: [] });

vi.mock("../../../shared/apiClient", () => ({
  listErrorIssues: (...args: unknown[]) => listErrorIssuesMock(...args),
  listErrorEvents: (...args: unknown[]) => listErrorEventsMock(...args),
  fetchVitalsReport: (...args: unknown[]) => fetchVitalsReportMock(...args),
  postErrorReport: vi.fn(),
  postVitalsReport: vi.fn(),
  updateErrorIssueStatus: vi.fn(),
}));

describe("ExperienceWorkbench 生产模式与演示模式隔离", () => {
  let container: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    (globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    if (typeof globalThis.ResizeObserver === "undefined") {
      globalThis.ResizeObserver = class {
        observe() {}
        unobserve() {}
        disconnect() {}
      };
    }
    Object.defineProperty(window, "matchMedia", {
      writable: true,
      value: vi.fn().mockImplementation((query: string) => ({
        matches: false,
        media: query,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      })),
    });
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(async () => {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    vi.clearAllMocks();
  });

  it("生产模式（demoMode=false）不渲染任何载入演示样本入口，仅展示真实接入与刷新能力", async () => {
    await act(async () => {
      root.render(
        <ExperienceWorkbench
          token="tok"
          websiteId="227fe340-7b48-4e13-9458-68f9e08d850d"
          websiteName="博客站点"
          demoMode={false}
          siteUrl="https://tj.tqq.me"
        />,
      );
    });

    expect(listErrorIssuesMock).toHaveBeenCalledTimes(1);
    expect(container.textContent).not.toContain("载入样本");
    expect(container.textContent).toContain("接入说明");
    expect(container.textContent).toContain("刷新");
    expect(container.textContent).toContain("暂无前端错误记录");
  });

  it("开发模式（demoMode=true）允许渲染开发联调样本按钮", async () => {
    await act(async () => {
      root.render(
        <ExperienceWorkbench
          token="tok"
          websiteId="227fe340-7b48-4e13-9458-68f9e08d850d"
          websiteName="本地开发站"
          demoMode={true}
        />,
      );
    });

    expect(listErrorIssuesMock).toHaveBeenCalledTimes(1);
    expect(container.textContent).toContain("载入样本");
  });
});
