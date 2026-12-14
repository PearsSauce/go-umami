import { Button, Card, Chip, Tabs } from "@heroui/react";
import { lazy, Suspense, useEffect, useState } from "react";

import { HeatmapSandboxPoc } from "./feature/analytics/experience/HeatmapSandboxPoc";
import { LiveDashboard } from "./feature/analytics/overview/LiveDashboard";
import { VirtualMetricsTable } from "./feature/analytics/overview/VirtualMetricsTable";

// 按规范 §10.2 门禁：将含 Svelte 运行时的 rrweb-player 与公开分享页延迟拆包，确保 SPA 首屏 Entry <= 150 KB gz。
const ReplaySandboxPoc = lazy(() =>
  import("./feature/analytics/experience/ReplaySandboxPoc").then((m) => ({
    default: m.ReplaySandboxPoc,
  })),
);

const SharePublicPage = lazy(() =>
  import("./feature/analytics/overview/SharePublicPage").then((m) => ({
    default: m.SharePublicPage,
  })),
);

function extractShareSlug(pathname: string): string | null {
  const match = /^\/share\/([^/]+)/.exec(pathname);
  return match ? decodeURIComponent(match[1]) : null;
}

export function App() {
  const [dark, setDark] = useState(true);
  const shareSlug = extractShareSlug(window.location.pathname);

  useEffect(() => {
    const root = document.documentElement;
    root.classList.toggle("dark", dark);
    root.setAttribute("data-theme", dark ? "dark" : "light");
  }, [dark]);

  if (shareSlug) {
    return (
      <Suspense
        fallback={
          <div className="mx-auto max-w-6xl px-4 py-12 text-center text-sm text-muted">
            正在加载公开统计页面...
          </div>
        }
      >
        <SharePublicPage slug={shareSlug} dark={dark} onToggleDark={() => setDark((d) => !d)} />
      </Suspense>
    );
  }

  return (
    <div className="mx-auto flex min-h-screen max-w-6xl flex-col gap-6 px-4 py-8 sm:px-6">
      <header className="flex flex-col gap-4 border-b border-border pb-6 sm:flex-row sm:items-end sm:justify-between">
        <div>
          <div className="flex flex-wrap items-center gap-2">
            <Chip color="accent" variant="soft" size="sm">
              <Chip.Label>Phase 1 · 全链路联调</Chip.Label>
            </Chip>
            <Chip color="success" variant="soft" size="sm">
              <Chip.Label>@heroui/react 3.2.9 OSS</Chip.Label>
            </Chip>
            <Chip color="default" variant="secondary" size="sm">
              <Chip.Label>Go 1.27 + Echo v5 + PG 18</Chip.Label>
            </Chip>
          </div>
          <h1 className="mt-2 text-2xl font-semibold tracking-tight text-foreground">
            Umami Go 自托管分析控制台
          </h1>
          <p className="mt-1 text-sm text-muted">
            实机贯通 ES256 鉴权、泳道 1 本地 WAL 采集、xid8 安全水位 Rollup 与全时区 100% 精确 UV 概览查询。
          </p>
        </div>

        <Button size="sm" variant="secondary" onPress={() => setDark((d) => !d)}>
          切换为{dark ? "浅色" : "暗黑"} oklch 主题
        </Button>
      </header>

      <Tabs defaultSelectedKey="live" className="w-full">
        <Tabs.ListContainer>
          <Tabs.List aria-label="控制台工作区切换">
            <Tabs.Tab id="live">
              实时大盘联调（Phase 1）
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="poc">
              Phase 0 硬门禁原型
              <Tabs.Indicator />
            </Tabs.Tab>
          </Tabs.List>
        </Tabs.ListContainer>

        <Tabs.Panel id="live" className="pt-4">
          <LiveDashboard />
        </Tabs.Panel>

        <Tabs.Panel id="poc" className="pt-4">
          <div className="flex flex-col gap-5">
            <section className="grid grid-cols-1 gap-3 md:grid-cols-3">
              <Card className="border border-border">
                <Card.Header>
                  <Card.Title className="text-sm">门禁 1：HeroUI v3 虚拟表</Card.Title>
                  <Card.Description>10,000 行指标明细，锁定实际 DOM 节点 ≤ 25 行</Card.Description>
                </Card.Header>
              </Card>
              <Card className="border border-border">
                <Card.Header>
                  <Card.Title className="text-sm">门禁 2：Replay XSS 防线</Card.Title>
                  <Card.Description>Shadow DOM 样式隔离 + 6 向量攻击流零执行</Card.Description>
                </Card.Header>
              </Card>
              <Card className="border border-border">
                <Card.Header>
                  <Card.Title className="text-sm">门禁 3：Heatmap 沙箱坐标</Card.Title>
                  <Card.Description>sandbox=&quot;&quot; + 首屏 CTA ≤ 12px / 长页尾部 ≤ 2%</Card.Description>
                </Card.Header>
              </Card>
            </section>

            <Tabs defaultSelectedKey="table" className="w-full">
              <Tabs.ListContainer>
                <Tabs.List aria-label="Phase 0 原型切换">
                  <Tabs.Tab id="table">
                    原型 1：万行虚拟表
                    <Tabs.Indicator />
                  </Tabs.Tab>
                  <Tabs.Tab id="replay">
                    原型 2：Replay 安全沙箱
                    <Tabs.Indicator />
                  </Tabs.Tab>
                  <Tabs.Tab id="heatmap">
                    原型 3：Heatmap 坐标对齐
                    <Tabs.Indicator />
                  </Tabs.Tab>
                </Tabs.List>
              </Tabs.ListContainer>

              <Tabs.Panel id="table" className="pt-4">
                <VirtualMetricsTable />
              </Tabs.Panel>
              <Tabs.Panel id="replay" className="pt-4">
                <Suspense
                  fallback={
                    <div className="rounded-xl border border-border p-8 text-center text-sm text-muted">
                      正在按需加载 rrweb-player 独立分包...
                    </div>
                  }
                >
                  <ReplaySandboxPoc />
                </Suspense>
              </Tabs.Panel>
              <Tabs.Panel id="heatmap" className="pt-4">
                <HeatmapSandboxPoc />
              </Tabs.Panel>
            </Tabs>
          </div>
        </Tabs.Panel>
      </Tabs>
    </div>
  );
}
