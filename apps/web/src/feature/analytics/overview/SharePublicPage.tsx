import { Button, Card, Chip } from "@heroui/react";
import { useCallback, useEffect, useMemo, useState } from "react";

import { fetchSharedOverview, type SharedOverviewResponse } from "../../../shared/apiClient";

const TIMEZONE_OPTIONS = [
  { id: "Asia/Shanghai", label: "Asia/Shanghai (主时区)" },
  { id: "America/New_York", label: "America/New_York (跨整点/DST)" },
  { id: "Asia/Kolkata", label: "Asia/Kolkata (+05:30 回落)" },
  { id: "UTC", label: "UTC" },
] as const;

// 构造严格对齐站点主时区（UTC+8）自然日边界的近 8 天窗口，确保无筛选主时区直接命中 site_tz_bitmap。
function buildAligned7dWindow(): { startAt: string; endAt: string } {
  const now = new Date();
  const shOffsetMs = 8 * 3600 * 1000;
  const shNow = new Date(now.getTime() + shOffsetMs);
  const shTomorrowMidnightUTC = Date.UTC(shNow.getUTCFullYear(), shNow.getUTCMonth(), shNow.getUTCDate() + 1) - shOffsetMs;
  const shStartUTC = shTomorrowMidnightUTC - 8 * 24 * 3600 * 1000;
  return {
    startAt: new Date(shStartUTC).toISOString(),
    endAt: new Date(shTomorrowMidnightUTC).toISOString(),
  };
}

export interface SharePublicPageProps {
  slug: string;
  dark: boolean;
  onToggleDark: () => void;
}

export function SharePublicPage({ slug, dark, onToggleDark }: SharePublicPageProps) {
  const [timezone, setTimezone] = useState<string>("");
  const [data, setData] = useState<SharedOverviewResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const windowBounds = useMemo(() => buildAligned7dWindow(), []);

  const loadShare = useCallback(
    async (tz: string) => {
      setLoading(true);
      setError(null);
      try {
        const res = await fetchSharedOverview(slug, {
          ...windowBounds,
          tz: tz || undefined,
        });
        setData(res);
        if (!tz && res.stats.timezone) {
          setTimezone(res.stats.timezone);
        }
      } catch (err) {
        setData(null);
        setError(err instanceof Error ? err.message : "分享链接不可用或已关闭");
      } finally {
        setLoading(false);
      }
    },
    [slug, windowBounds],
  );

  useEffect(() => {
    void loadShare(timezone);
  }, [timezone, loadShare]);

  const activeTZ = timezone || data?.stats.timezone || "Asia/Shanghai";
  const maxSeriesPV = Math.max(1, ...(data?.series.map((s) => s.pageviews) ?? [1]));
  const routeBadgeColor =
    data?.stats.route_used === "site_tz_bitmap"
      ? "success"
      : data?.stats.route_used === "utc_hourly_splice"
        ? "accent"
        : "warning";

  return (
    <div className="mx-auto flex min-h-screen max-w-6xl flex-col gap-6 px-4 py-8 sm:px-6">
      <header className="flex flex-col gap-4 border-b border-border pb-6 sm:flex-row sm:items-end sm:justify-between">
        <div>
          <div className="flex flex-wrap items-center gap-2">
            <Chip color="accent" variant="soft" size="sm">
              <Chip.Label>公开只读分享</Chip.Label>
            </Chip>
            <Chip color="default" variant="secondary" size="sm">
              <Chip.Label>slug: {slug}</Chip.Label>
            </Chip>
            {data && (
              <Chip color={routeBadgeColor} variant="soft" size="sm">
                <Chip.Label>路由层：{data.stats.route_used}</Chip.Label>
              </Chip>
            )}
          </div>
          <h1 className="mt-2 text-2xl font-semibold tracking-tight text-foreground">
            {data ? data.website.name : "Umami Go 公开统计视图"}
          </h1>
          <p className="mt-1 text-sm text-muted">
            {data
              ? `${data.website.domain} · 主报表时区 ${data.website.report_timezone} · 零登录只读展示（不暴露个体明细与租户标识）`
              : "免登录公开统计页面，由 Go 单二进制直出并动态注入 Open Graph 标签。"}
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="secondary" onPress={() => void loadShare(timezone)}>
            刷新数据
          </Button>
          <Button size="sm" variant="secondary" onPress={onToggleDark}>
            切换为{dark ? "浅色" : "暗黑"}主题
          </Button>
          <a
            href="/"
            className="inline-flex h-8 items-center rounded-lg border border-border px-3 text-xs font-medium text-foreground transition hover:bg-surface"
          >
            进入控制台
          </a>
        </div>
      </header>

      {error && (
        <Card className="border border-danger/40">
          <Card.Header>
            <Card.Title className="text-base text-danger">分享页面不可访问</Card.Title>
            <Card.Description>{error}</Card.Description>
          </Card.Header>
          <Card.Content>
            <p className="text-xs text-muted">该站点可能已关闭公开分享，或分享标识不存在。</p>
          </Card.Content>
        </Card>
      )}

      {!error && loading && !data && (
        <Card className="border border-border">
          <Card.Content className="py-10 text-center text-sm text-muted">正在加载公开统计数据...</Card.Content>
        </Card>
      )}

      {data && (
        <>
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs text-muted">查看时区（公开页实时验证全时区 100% 精确 UV 路由）：</span>
            {TIMEZONE_OPTIONS.map((opt) => (
              <Button
                key={opt.id}
                size="sm"
                variant={activeTZ === opt.id ? "primary" : "secondary"}
                onPress={() => setTimezone(opt.id)}
              >
                {opt.label}
              </Button>
            ))}
          </div>

          <section className="grid grid-cols-2 gap-3 lg:grid-cols-4">
            <Card className="border border-border">
              <Card.Header>
                <Card.Description>精确访客 UV（100% Exact）</Card.Description>
                <Card.Title className="font-mono text-2xl tabular-nums">{data.stats.visitors}</Card.Title>
              </Card.Header>
            </Card>
            <Card className="border border-border">
              <Card.Header>
                <Card.Description>浏览量 PV</Card.Description>
                <Card.Title className="font-mono text-2xl tabular-nums">{data.stats.pageviews}</Card.Title>
              </Card.Header>
            </Card>
            <Card className="border border-border">
              <Card.Header>
                <Card.Description>自定义事件</Card.Description>
                <Card.Title className="font-mono text-2xl tabular-nums">{data.stats.events}</Card.Title>
              </Card.Header>
            </Card>
            <Card className="border border-border">
              <Card.Header>
                <Card.Description>近 30 分钟实时活跃</Card.Description>
                <Card.Title className="font-mono text-2xl tabular-nums text-success">{data.active_visitors}</Card.Title>
              </Card.Header>
            </Card>
          </section>

          <Card className="border border-border">
            <Card.Header className="flex flex-row items-center justify-between">
              <div>
                <Card.Title className="text-base">按日 PV / 精确 UV 时序（{activeTZ}）</Card.Title>
                <Card.Description>数据来自公开只读端点 GET /api/share/{slug}/overview</Card.Description>
              </div>
              <Chip color="default" variant="soft" size="sm">
                <Chip.Label>{data.series.length} 个自然日</Chip.Label>
              </Chip>
            </Card.Header>
            <Card.Content>
              <div className="grid grid-cols-2 gap-3 sm:grid-cols-4 md:grid-cols-8">
                {data.series.map((pt) => {
                  const pvHeight = Math.max(8, Math.round((pt.pageviews / maxSeriesPV) * 110));
                  const uvHeight = Math.max(6, Math.round((pt.visitors / maxSeriesPV) * 110));
                  return (
                    <div
                      key={pt.date}
                      className="flex flex-col items-center justify-end rounded-lg border border-border/60 bg-surface p-2"
                    >
                      <div className="flex h-[116px] items-end gap-1.5">
                        <div
                          title={`PV ${pt.pageviews}`}
                          style={{ height: `${pvHeight}px` }}
                          className="w-4 rounded-t bg-accent/75"
                        />
                        <div
                          title={`UV ${pt.visitors}`}
                          style={{ height: `${uvHeight}px` }}
                          className="w-4 rounded-t bg-success/80"
                        />
                      </div>
                      <div className="mt-2 font-mono text-[11px] text-muted">{pt.date.slice(5)}</div>
                      <div className="font-mono text-[11px] text-foreground">
                        {pt.pageviews} / {pt.visitors}
                      </div>
                    </div>
                  );
                })}
              </div>
            </Card.Content>
          </Card>

          <Card className="border border-border">
            <Card.Header>
              <Card.Title className="text-base">热门页面排行（Top 10）</Card.Title>
              <Card.Description>按精确访客 UV 降序排列，仅展示脱敏路径聚合指标</Card.Description>
            </Card.Header>
            <Card.Content>
              <div className="divide-y divide-border/60 rounded-lg border border-border">
                {data.top_pages.map((item) => (
                  <div key={item.value} className="flex items-center justify-between px-3 py-2 text-xs">
                    <span className="truncate font-mono text-foreground">{item.value}</span>
                    <span className="font-mono tabular-nums text-muted">
                      UV <strong className="text-foreground">{item.visitors}</strong> · PV {item.pageviews}
                    </span>
                  </div>
                ))}
                {data.top_pages.length === 0 && (
                  <div className="p-4 text-center text-xs text-muted">当前统计窗口暂无页面访问记录</div>
                )}
              </div>
            </Card.Content>
          </Card>
        </>
      )}
    </div>
  );
}
