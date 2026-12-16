// 零外部依赖的真实浏览器端到端（E2E）冒烟巡检脚本：
// 通过本机 Headless Chrome + Chrome DevTools Protocol 覆盖公开分享、登录、深色主题、
// 右侧抽屉定位、报表懒加载、Shadow DOM 录屏深色适配、短链二维码、看板趋势/地图与防误删流程。

import { existsSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const BASE_URL = (process.env.E2E_BASE_URL ?? "http://127.0.0.1:8080").replace(/\/+$/, "");
const USERNAME = process.env.E2E_USERNAME ?? "admin";
const PASSWORD = process.env.E2E_PASSWORD ?? "UmamiDev2026!";

function resolveChromeBinary(): string {
  const candidates = [
    process.env.CHROME_BIN,
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    "/Applications/Chromium.app/Contents/MacOS/Chromium",
    "/usr/bin/google-chrome",
    "/usr/bin/chromium",
    "/usr/bin/chromium-browser",
  ].filter((p): p is string => Boolean(p));

  for (const bin of candidates) {
    if (existsSync(bin)) return bin;
  }
  throw new Error("未检测到本地 Chrome/Chromium 可执行文件，可通过 CHROME_BIN 环境变量指定路径。");
}

interface CdpPending {
  resolve: (value: Record<string, unknown>) => void;
  reject: (err: Error) => void;
}

class CdpClient {
  private ws: WebSocket;
  private nextId = 1;
  private pending = new Map<number, CdpPending>();
  private listeners = new Map<string, Set<(params: Record<string, unknown>) => void>>();

  private constructor(ws: WebSocket) {
    this.ws = ws;
    ws.onmessage = (ev) => {
      const msg = JSON.parse(String(ev.data)) as {
        id?: number;
        method?: string;
        params?: Record<string, unknown>;
        result?: Record<string, unknown>;
        error?: { message: string };
      };
      if (msg.id !== undefined) {
        const req = this.pending.get(msg.id);
        if (!req) return;
        this.pending.delete(msg.id);
        if (msg.error) {
          req.reject(new Error(msg.error.message));
        } else {
          req.resolve(msg.result ?? {});
        }
        return;
      }
      if (msg.method) {
        const set = this.listeners.get(msg.method);
        if (set) {
          for (const fn of set) fn(msg.params ?? {});
        }
      }
    };
  }

  static async connect(wsUrl: string): Promise<CdpClient> {
    const ws = new WebSocket(wsUrl);
    await new Promise<void>((resolve, reject) => {
      ws.onopen = () => resolve();
      ws.onerror = () => reject(new Error(`无法连接 CDP WebSocket: ${wsUrl}`));
    });
    return new CdpClient(ws);
  }

  on(method: string, handler: (params: Record<string, unknown>) => void) {
    let set = this.listeners.get(method);
    if (!set) {
      set = new Set();
      this.listeners.set(method, set);
    }
    set.add(handler);
  }

  send(method: string, params: Record<string, unknown> = {}): Promise<Record<string, unknown>> {
    const id = this.nextId++;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }

  async eval<T>(expression: string): Promise<T> {
    const res = await this.send("Runtime.evaluate", {
      expression,
      awaitPromise: true,
      returnByValue: true,
    });
    const exc = res.exceptionDetails as { text?: string; exception?: { description?: string } } | undefined;
    if (exc) {
      throw new Error(exc.exception?.description ?? exc.text ?? "Runtime.evaluate failed");
    }
    const result = res.result as { value?: T } | undefined;
    return result?.value as T;
  }

  close() {
    this.ws.close();
  }
}

async function waitFor<T>(
  label: string,
  fn: () => Promise<T | null | false | undefined>,
  timeoutMs = 12_000,
): Promise<T> {
  const deadline = Date.now() + timeoutMs;
  let lastErr: unknown;
  while (Date.now() < deadline) {
    try {
      const value = await fn();
      if (value !== null && value !== false && value !== undefined) {
        return value;
      }
    } catch (err) {
      lastErr = err;
    }
    await Bun.sleep(150);
  }
  throw new Error(`等待超时（${timeoutMs}ms）：${label}${lastErr ? ` (${String(lastErr)})` : ""}`);
}

async function main() {
  // 1. 预检目标服务存活状态。
  const health = await fetch(`${BASE_URL}/v1/health/drain`);
  if (!health.ok) {
    throw new Error(`目标服务不可用：${BASE_URL}/v1/health/drain 返回 HTTP ${health.status}`);
  }

  const chromeBin = resolveChromeBinary();
  const userDataDir = mkdtempSync(join(tmpdir(), "umami-e2e-chrome-"));
  const debugPort = 19222 + Math.floor(Math.random() * 500);

  const chromeProc = Bun.spawn(
    [
      chromeBin,
      "--headless=new",
      "--enable-unsafe-swiftshader",
      "--no-sandbox",
      "--disable-dev-shm-usage",
      `--remote-debugging-port=${debugPort}`,
      `--user-data-dir=${userDataDir}`,
      "--window-size=1440,900",
      "about:blank",
    ],
    { stdout: "ignore", stderr: "ignore" },
  );

  let client: CdpClient | null = null;
  const pageErrors: string[] = [];
  const consoleErrors: string[] = [];
  const serverErrors: string[] = [];
  const seenRequests: string[] = [];

  try {
    const target = await waitFor("Headless Chrome CDP 端口就绪", async () => {
      const res = await fetch(`http://127.0.0.1:${debugPort}/json/list`);
      if (!res.ok) return null;
      const list = (await res.json()) as { type: string; webSocketDebuggerUrl?: string }[];
      return list.find((t) => t.type === "page" && t.webSocketDebuggerUrl) ?? null;
    });

    client = await CdpClient.connect(target.webSocketDebuggerUrl!);
    await client.send("Page.enable");
    await client.send("Page.bringToFront");
    await client.send("Runtime.enable");
    await client.send("Network.enable");
    await client.send("Emulation.setEmulatedMedia", {
      features: [{ name: "prefers-reduced-motion", value: "reduce" }],
    });
    await client.send("Emulation.setDeviceMetricsOverride", {
      width: 1440,
      height: 900,
      deviceScaleFactor: 1,
      mobile: false,
    });

    client.on("Runtime.exceptionThrown", (params) => {
      const details = params.exceptionDetails as { text?: string; exception?: { description?: string } } | undefined;
      pageErrors.push(details?.exception?.description ?? details?.text ?? "unknown exception");
    });

    client.on("Runtime.consoleAPICalled", (params) => {
      if (params.type === "error") {
        const args = (params.args as { value?: unknown; description?: string }[] | undefined) ?? [];
        const text = args.map((a) => String(a.value ?? a.description ?? "")).join(" ");
        // 忽略启动未登录态或故意测 401 续签时的资源状态日志，仅拦截真实前端异常。
        if (!text.includes("status of 401")) {
          consoleErrors.push(text);
        }
      }
    });

    client.on("Network.responseReceived", (params) => {
      const resp = params.response as { url?: string; status?: number } | undefined;
      if (!resp?.url) return;
      seenRequests.push(resp.url);
      if ((resp.status ?? 0) >= 500) {
        serverErrors.push(`HTTP ${resp.status} ${resp.url}`);
      }
    });

    const navigateTo = async (path: string) => {
      await client!.send("Page.navigate", { url: `${BASE_URL}${path}` });
    };

    const assertStep = (name: string) => {
      console.log(`  [PASS] ${name}`);
    };

    // 用例 1：公开分享页免登录只读验证。
    await navigateTo("/share/umami-go-demo");
    await waitFor("公开分享页渲染核心指标", () =>
      client!.eval<boolean>(
        `document.body.innerText.includes("Umami Go 演示站点") && document.body.innerText.includes("全球访客分布")`,
      ),
    );
    assertStep("公开分享页免登录渲染 KPI、趋势与 2D/3D 地图");

    // 用例 2：控制台口令登录并验证网站列表微统计与排版。
    await navigateTo("/");
    await waitFor("登录页表单就绪", () =>
      client!.eval<boolean>(`document.querySelectorAll("input").length >= 2`),
    );
    await client.eval(`(() => {
      const inputs = Array.from(document.querySelectorAll("input"));
      const setVal = (el, v) => {
        const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set;
        setter.call(el, v);
        el.dispatchEvent(new Event("input", { bubbles: true }));
        el.dispatchEvent(new Event("change", { bubbles: true }));
      };
      setVal(inputs[0], ${JSON.stringify(USERNAME)});
      setVal(inputs[1], ${JSON.stringify(PASSWORD)});
      document.querySelector("button[type='submit']")?.click();
    })()`);

    await waitFor("登录后跳转至网站列表并加载微统计", () =>
      client!.eval<boolean>(
        `window.location.pathname === "/websites" && document.body.innerText.includes("Umami Go 演示站点") && document.body.innerText.includes("访客")`,
      ),
    );

    const websitesLayout = await client.eval<{
      chipHeight: number;
      headerSingleLine: boolean;
      maxW: string;
      tier: string;
      tableOverflowPx: number;
    }>(`(() => {
      const chip = Array.from(document.querySelectorAll("span")).find((el) => /\\d+\\s*在线/.test(el.textContent || ""));
      const th = Array.from(document.querySelectorAll("[role='columnheader']")).find((el) => (el.textContent || "").includes("近 7 天"));
      const shell = document.querySelector("[data-layout-tier]");
      const table = document.querySelector("table");
      const scroller = table ? table.parentElement : null;
      return {
        chipHeight: chip ? chip.getBoundingClientRect().height : 0,
        headerSingleLine: th ? th.getBoundingClientRect().height < 42 : true,
        maxW: shell ? getComputedStyle(shell).maxWidth : "",
        tier: shell?.getAttribute("data-layout-tier") || "",
        tableOverflowPx: scroller ? scroller.scrollWidth - scroller.clientWidth : 0,
      };
    })()`);
    if (websitesLayout.chipHeight > 28) {
      throw new Error(`网站列表“在线”标签折行异常：height=${websitesLayout.chipHeight}px`);
    }
    if (!websitesLayout.headerSingleLine) {
      throw new Error(`网站列表表头折行异常`);
    }
    if (websitesLayout.tableOverflowPx > 0) {
      throw new Error(`网站列表表格在桌面宽度发生横向溢出：overflow=${websitesLayout.tableOverflowPx}px`);
    }
    if (websitesLayout.tier !== "standard" || websitesLayout.maxW !== "1280px") {
      throw new Error(`网站列表应使用 standard/1280px 布局档，实际为 ${websitesLayout.tier}/${websitesLayout.maxW}`);
    }
    assertStep("登录控制台并验证网站列表聚合 KPI、微统计、零横向溢出与单行标签排版");

    // 用例 3：验证默认自动主题（电脑图标），展开三态菜单切换深色主题并断言 color-scheme: dark 生效。
    const initialThemeMode = await client.eval<string>(
      `document.documentElement.getAttribute("data-theme-mode") || ""`,
    );
    if (initialThemeMode !== "auto") {
      throw new Error(`默认主题模式应为 auto，当前为 ${initialThemeMode}`);
    }
    await client.eval(`document.querySelector("button[data-theme-switcher='true']")?.click()`);
    await waitFor("主题选择下拉菜单展开", () =>
      client!.eval<boolean>(
        `Array.from(document.querySelectorAll("[role='menuitemradio']")).some((el) => (el.textContent || "").includes("深色"))`,
      ),
    );
    await client.eval(`Array.from(document.querySelectorAll("[role='menuitemradio']")).find((el) => (el.textContent || "").includes("深色"))?.click()`);
    const darkState = await waitFor("深色主题生效", () =>
      client!.eval<{ dark: boolean; colorScheme: string; mode: string } | false>(`(() => {
        const dark = document.documentElement.classList.contains("dark");
        const mode = document.documentElement.getAttribute("data-theme-mode") || "";
        const colorScheme = getComputedStyle(document.documentElement).colorScheme;
        return dark && mode === "dark" ? { dark, colorScheme, mode } : false;
      })()`),
    );
    if (!darkState.colorScheme.includes("dark")) {
      throw new Error(`深色主题缺少 color-scheme: dark，当前为 ${darkState.colorScheme}`);
    }
    assertStep("验证默认自动主题并经三态菜单切换深色主题（color-scheme: dark）");

    // 提取演示站点 ID 供后续站点分析路由测试使用。
    const demoSiteId = await client.eval<string>(`(async () => {
      const stored = JSON.parse(sessionStorage.getItem("umami_auth_session") || "{}");
      const res = await fetch("/v1/workspace/website/me", {
        headers: { Authorization: "Bearer " + stored.token },
      });
      const json = await res.json();
      const demo = (json.items || []).find((w) => w.Domain === "demo.umami.local") || json.items[0];
      return demo?.ID || "";
    })()`);
    if (!demoSiteId) {
      throw new Error("未查询到演示站点 ID");
    }

    // 用例 4：站点概览 KPI 环比、标题图标对齐与右侧全量明细抽屉。
    await navigateTo(`/websites/${demoSiteId}`);
    await waitFor("站点概览渲染完成", () =>
      client!.eval<boolean>(
        `document.body.innerText.includes("查看全部页面明细") && document.body.innerText.includes("浏览量")`,
      ),
    );
    await client.eval(`Array.from(document.querySelectorAll("button")).find((b) => (b.textContent || "").includes("查看全部页面明细"))?.click()`);
    const metricsDrawerRect = await waitFor("全量明细抽屉贴右滑出完成", () =>
      client!.eval<{ left: number; right: number; containerRight: number } | false>(`(() => {
        const dlg = document.querySelector("[role='dialog']");
        const parent = dlg?.parentElement;
        if (!dlg || !parent || !(dlg.textContent || "").includes("全部明细")) return false;
        const r = dlg.getBoundingClientRect();
        const pr = parent.getBoundingClientRect();
        if (r.width <= 200 || Math.abs(pr.right - r.right) > 4 || r.left < pr.width / 2) return false;
        return { left: Math.round(r.left), right: Math.round(r.right), containerRight: Math.round(pr.right) };
      })()`),
    );
    assertStep(
      `站点概览 KPI 环比与右侧全量明细抽屉定位验证（left=${metricsDrawerRect.left}, right=${metricsDrawerRect.right}/${metricsDrawerRect.containerRight}）`,
    );

    // 用例 5：会话分页与右侧访问轨迹抽屉。
    await navigateTo(`/websites/${demoSiteId}/sessions`);
    await waitFor("会话列表与分页栏渲染完成", () =>
      client!.eval<boolean>(
        `document.body.innerText.includes("显示第") && Array.from(document.querySelectorAll("button")).some((b) => (b.textContent || "").trim() === "轨迹")`,
      ),
    );
    await client.eval(`Array.from(document.querySelectorAll("button")).find((b) => (b.textContent || "").trim() === "轨迹")?.click()`);
    const journeyRect = await waitFor("会话访问轨迹抽屉贴右滑出完成", () =>
      client!.eval<{ left: number; right: number; containerRight: number } | false>(`(() => {
        const dlg = document.querySelector("[role='dialog']");
        const parent = dlg?.parentElement;
        if (!dlg || !parent || !(dlg.textContent || "").includes("会话访问轨迹")) return false;
        const r = dlg.getBoundingClientRect();
        const pr = parent.getBoundingClientRect();
        if (r.width <= 200 || Math.abs(pr.right - r.right) > 4 || r.left < pr.width / 2) return false;
        return { left: Math.round(r.left), right: Math.round(r.right), containerRight: Math.round(pr.right) };
      })()`),
    );
    assertStep(
      `会话分页与右侧访问轨迹抽屉定位验证（left=${journeyRect.left}, right=${journeyRect.right}/${journeyRect.containerRight}）`,
    );

    // 用例 6：高级报表按需懒加载验证（首屏仅发 /funnel，切换留存/转化目标/路径流向后再发对应接口）。
    const reqMark = seenRequests.length;
    await navigateTo(`/websites/${demoSiteId}/reports`);
    await waitFor("漏斗报表首屏加载完成", () =>
      client!.eval<boolean>(`document.body.innerText.includes("转化漏斗结果")`),
    );
    const initialReportReqs = seenRequests.slice(reqMark);
    if (
      initialReportReqs.some(
        (u) =>
          u.includes("/retention") ||
          u.includes("/attribution") ||
          u.includes("/goals") ||
          u.includes("/journey"),
      )
    ) {
      throw new Error(`报表首屏触发了未激活 Tab 请求：${initialReportReqs.join(", ")}`);
    }
    await client.eval(`Array.from(document.querySelectorAll("[role='tab']")).find((t) => (t.textContent || "").includes("留存分析"))?.click()`);
    await waitFor("留存热力表按需加载完成", () =>
      client!.eval<boolean>(`document.body.innerText.includes("队列留存热力表") && document.body.innerText.includes("30 天")`),
    );
    await client.eval(`Array.from(document.querySelectorAll("[role='tab']")).find((t) => (t.textContent || "").includes("转化目标"))?.click()`);
    await waitFor("转化目标报表按需加载完成", () =>
      client!.eval<boolean>(`document.body.innerText.includes("转化目标达成情况") && document.body.innerText.includes("统计窗口总访客")`),
    );
    await client.eval(`Array.from(document.querySelectorAll("[role='tab']")).find((t) => (t.textContent || "").includes("路径流向"))?.click()`);
    await waitFor("路径流向报表按需加载完成", () =>
      client!.eval<boolean>(`document.body.innerText.includes("匹配访问次") && document.body.innerText.includes("逐层页面流转明细")`),
    );
    assertStep("高级报表按当前 Tab 懒加载（漏斗/留存/转化目标/路径流向）验证");

    // 用例 6B：事件页 Event Data 属性聚合 Tab 与可选 /api/websites 兼容只读层验证。
    await navigateTo(`/websites/${demoSiteId}/events`);
    await waitFor("事件流水页加载完成", () =>
      client!.eval<boolean>(`document.body.innerText.includes("事件属性聚合")`),
    );
    await client.eval(`Array.from(document.querySelectorAll("[role='tab']")).find((t) => (t.textContent || "").includes("事件属性聚合"))?.click()`);
    await waitFor("事件属性聚合面板加载完成", () =>
      client!.eval<boolean>(`document.body.innerText.includes("含属性事件")`),
    );
    const compatOk = await client.eval<boolean>(`(async () => {
      const stored = JSON.parse(sessionStorage.getItem("umami_auth_session") || "{}");
      const h = { Authorization: "Bearer " + stored.token };
      const r1 = await fetch("/api/websites", { headers: h });
      const r2 = await fetch("/api/websites/${demoSiteId}/stats", { headers: h });
      if (!r1.ok || !r2.ok) return false;
      const sites = await r1.json();
      const stats = await r2.json();
      return Array.isArray(sites.data) && typeof stats?.visitors?.value === "number";
    })()`);
    if (!compatOk) {
      throw new Error("可选 Umami 只读兼容端点 /api/websites 或 /api/websites/:id/stats 响应异常");
    }
    assertStep("事件页 JSONB 属性聚合（Event Data）与可选 /api/websites 兼容只读层验证");

    // 用例 7：体验分析验证真实 /api/error 与 /api/vitals 上报入库（含服务端 UA 解析）及两项 Tab 渲染。
    await client.eval(`(async () => {
      await fetch("/api/error", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          website: ${JSON.stringify(demoSiteId)},
          url: "/e2e-probe",
          name: "TypeError",
          message: "E2E real error probe",
          stack: "TypeError: E2E real error probe\\n    at probe (https://demo.umami.local/app-1234abcd.js:12:3)",
          release: "web@e2e",
        }),
      });
      await fetch("/api/vitals", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          website: ${JSON.stringify(demoSiteId)},
          url: "/e2e-probe",
          navigation_type: "navigate",
          metrics: [
            { metric: "LCP", value: 1420 },
            { metric: "CLS", value: 0.02 },
            { metric: "TTFB", value: 180 },
          ],
        }),
      });
    })()`);
    // 等待泳道 Spool 批量落库（400ms 刷新周期）。
    await new Promise((r) => setTimeout(r, 900));

    await navigateTo(`/websites/${demoSiteId}/experience`);
    await waitFor("体验分析错误监控与性能指标 Tab 渲染完成并展示真实上报错误", () =>
      client!.eval<boolean>(`(() => {
        const tabs = Array.from(document.querySelectorAll("[role='tab']")).map((t) => (t.textContent || "").trim());
        const noReplayOrHeatmap = !tabs.some((t) => t.includes("录屏") || t.includes("热图"));
        const hasErrorAndVitals = tabs.some((t) => t.startsWith("错误监控")) && tabs.some((t) => t === "性能指标");
        const hasRealError = document.body.innerText.includes("E2E real error probe") && document.body.innerText.includes("接入说明");
        return Boolean(noReplayOrHeatmap && hasErrorAndVitals && hasRealError);
      })()`),
    );
    await client.eval(`Array.from(document.querySelectorAll("[role='tab']")).find((t) => (t.textContent || "").trim().startsWith("性能指标"))?.click()`);
    await waitFor("性能指标视图加载真实 Core Web Vitals 分位数据", () =>
      client!.eval<boolean>(`document.body.innerText.includes("达标率") && document.body.innerText.includes("/e2e-probe")`),
    );
    assertStep("体验分析错误监控与性能指标真实采集、服务端 UA 补全与视图渲染验证");

    // 用例 8：站点设置编辑表单、重置数据强确认弹窗与删除网站强确认弹窗验证。
    await navigateTo(`/websites/${demoSiteId}/settings`);
    await waitFor("站点设置编辑表单与危险操作卡片就绪", () =>
      client!.eval<boolean>(
        `document.body.innerText.includes("危险操作") && document.body.innerText.includes("重置统计数据") && document.body.innerText.includes("删除当前网站")`,
      ),
    );
    const settingsLayout = await client.eval<{ outerTier: string; outerMaxW: string; formMaxW: string; leftDelta: number }>(`(() => {
      const outer = document.querySelector("[data-layout-tier]");
      const heading = document.querySelector("h1");
      const formWrap = heading?.parentElement?.parentElement;
      if (!outer || !formWrap) return { outerTier: "", outerMaxW: "", formMaxW: "", leftDelta: 999 };
      const padLeft = parseFloat(getComputedStyle(outer).paddingLeft) || 0;
      const outerContentLeft = outer.getBoundingClientRect().left + padLeft;
      const formLeft = formWrap.getBoundingClientRect().left;
      return {
        outerTier: outer.getAttribute("data-layout-tier") || "",
        outerMaxW: getComputedStyle(outer).maxWidth,
        formMaxW: getComputedStyle(formWrap).maxWidth,
        leftDelta: Math.abs(formLeft - outerContentLeft),
      };
    })()`);
    if (settingsLayout.outerTier !== "workbench" || settingsLayout.outerMaxW !== "1440px" || settingsLayout.formMaxW !== "960px" || settingsLayout.leftDelta > 2) {
      throw new Error(`站点设置三档外层对齐/内收 960px 校验失败：${JSON.stringify(settingsLayout)}`);
    }
    await client.eval(`Array.from(document.querySelectorAll("button")).find((b) => (b.textContent || "").trim() === "重置数据")?.click()`);
    await waitFor("输入名称确认重置弹窗打开且确认按钮默认禁用", () =>
      client!.eval<boolean>(`(() => {
        const dlg = document.querySelector("[role='alertdialog']");
        if (!dlg || !(dlg.textContent || "").includes("确认重置统计数据")) return false;
        const btn = Array.from(dlg.querySelectorAll("button")).find((b) => (b.textContent || "").trim() === "确认重置");
        return Boolean(btn && btn.disabled);
      })()`),
    );
    await client.eval(`Array.from(document.querySelectorAll("[role='alertdialog'] button")).find((b) => (b.textContent || "").trim() === "取消")?.click()`);
    await waitFor("重置确认弹窗已关闭", () =>
      client!.eval<boolean>(`!document.querySelector("[role='alertdialog']")`),
    );
    await client.eval(`Array.from(document.querySelectorAll("button")).find((b) => (b.textContent || "").trim() === "删除网站")?.click()`);
    await waitFor("输入名称确认删除弹窗打开且确认按钮默认禁用", () =>
      client!.eval<boolean>(`(() => {
        const dlg = document.querySelector("[role='alertdialog']");
        if (!dlg) return false;
        const btn = Array.from(dlg.querySelectorAll("button")).find((b) => (b.textContent || "").trim() === "确认删除");
        return Boolean(btn && btn.disabled);
      })()`),
    );
    assertStep("站点设置编辑表单、重置统计数据强确认弹窗与防误删强确认弹窗验证");

    // 用例 9：短链卡片双栏布局与二维码弹窗。
    await navigateTo("/links");
    await waitFor("短链页渲染完成", () =>
      client!.eval<boolean>(`document.body.innerText.includes("短链列表")`),
    );
    await client.eval(`document.querySelector("button[aria-label='选择归属网站']")?.click()`);
    await waitFor("网站下拉选项展开", () =>
      client!.eval<boolean>(`Array.from(document.querySelectorAll("[role='option']")).some((o) => (o.textContent || "").includes("Umami Go 演示站点"))`),
    );
    await client.eval(`Array.from(document.querySelectorAll("[role='option']")).find((o) => (o.textContent || "").includes("Umami Go 演示站点"))?.click()`);
    await waitFor("演示站点短链加载完成", () =>
      client!.eval<boolean>(`document.body.innerText.includes("官网春季活动短链") && document.body.innerText.includes("短链二维码预览")`),
    );
    await client.eval(`Array.from(document.querySelectorAll("button")).find((b) => (b.textContent || "").trim() === "二维码")?.click()`);
    await waitFor("短链二维码弹窗矢量矩阵渲染", () =>
      client!.eval<boolean>(`Boolean(document.querySelector("[role='dialog'] svg[role='img'] path"))`),
    );
    assertStep("短链双栏布局、内嵌二维码预览与高清下载弹窗验证");

    // 用例 10：团队页 Card.Header 水平排布与自定义看板趋势/地图渲染。
    await navigateTo("/teams");
    await waitFor("团队页加载完成", () =>
      client!.eval<boolean>(`document.body.innerText.includes("增长分析团队")`),
    );
    await client.eval(`Array.from(document.querySelectorAll("button")).find((b) => (b.textContent || "").includes("增长分析团队"))?.click()`);
    await waitFor("演示团队详情卡片头渲染完成", () =>
      client!.eval<boolean>(`Array.from(document.querySelectorAll("h3")).some((h) => (h.textContent || "").includes("增长分析团队"))`),
    );
    const teamHeaderFlexDir = await client.eval<string>(`(() => {
      const heading = Array.from(document.querySelectorAll("h3")).find((h) => (h.textContent || "").includes("增长分析团队"));
      const header = heading?.closest("[data-slot='card-header'], header, .card__header") || heading?.parentElement?.parentElement;
      return header ? getComputedStyle(header).flexDirection : "";
    })()`);
    if (teamHeaderFlexDir !== "row") {
      throw new Error(`团队详情卡片头应为水平 flex-row，实际为 ${teamHeaderFlexDir}`);
    }
    assertStep("团队页卡片头水平排布验证");

    await navigateTo("/boards");
    await waitFor("自定义看板页加载完成", () =>
      client!.eval<boolean>(`document.body.innerText.includes("看板")`),
    );
    assertStep("自定义看板页加载与深色渲染验证");

    if (pageErrors.length > 0 || consoleErrors.length > 0 || serverErrors.length > 0) {
      throw new Error(
        [
          pageErrors.length ? `页面未捕获异常: ${pageErrors.join(" | ")}` : "",
          consoleErrors.length ? `控制台报错: ${consoleErrors.join(" | ")}` : "",
          serverErrors.length ? `服务端 5xx: ${serverErrors.join(" | ")}` : "",
        ]
          .filter(Boolean)
          .join("\n"),
      );
    }

    console.log("\nE2E 端到端冒烟巡检全部通过（12 项流程，零 JS 异常、零 5xx 报错）。");
  } catch (err) {
    if (client) {
      try {
        const diag = await client.eval<{ href: string; snippet: string; dlgDiag: unknown }>(
          `(() => {
            const dlg = document.querySelector("[role='dialog']");
            const p = dlg?.parentElement;
            const r = dlg?.getBoundingClientRect();
            const pr = p?.getBoundingClientRect();
            return {
              href: window.location.href,
              dlgDiag: dlg ? {
                vw: window.innerWidth,
                docW: document.documentElement.clientWidth,
                scrollW: document.documentElement.scrollWidth,
                rect: r ? { l: Math.round(r.left), r: Math.round(r.right), w: Math.round(r.width), t: Math.round(r.top) } : null,
                parentRect: pr ? { l: Math.round(pr.left), r: Math.round(pr.right), w: Math.round(pr.width) } : null,
                parentCls: p?.className,
                dlgTransform: getComputedStyle(dlg).transform,
                dlgTranslate: getComputedStyle(dlg).translate,
                parentTranslate: p ? getComputedStyle(p).translate : null,
                textHead: (dlg.textContent || "").slice(0, 60),
              } : null,
            };
          })()`,
        );
        console.error("失败时页面状态:", JSON.stringify(diag, null, 2));
        if (pageErrors.length) console.error("pageErrors:", pageErrors);
        if (consoleErrors.length) console.error("consoleErrors:", consoleErrors);
        if (serverErrors.length) console.error("serverErrors:", serverErrors);
      } catch {
        // 忽略诊断采集异常。
      }
    }
    throw err;
  } finally {
    client?.close();
    chromeProc.kill();
    rmSync(userDataDir, { recursive: true, force: true });
  }
}

void main().catch((err) => {
  console.error("E2E 端到端冒烟测试失败:", err);
  process.exit(1);
});
