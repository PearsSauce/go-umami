import { Button } from "@heroui/react";
import { useCallback, useEffect, useMemo, useState } from "react";

import { fetchSharedOverview, type SharedOverviewResponse } from "../../../shared/apiClient";
import {
  buildDateWindow,
  DATE_RANGE_OPTIONS,
  type DateRangePreset,
  formatShortNumber,
  TIMEZONE_OPTIONS,
} from "../../../shared/dateRange";
import { GlobeIcon, MoonIcon, RefreshIcon, SunIcon, UmamiLogoIcon } from "../../../shared/icons";
import { TrafficBarChart } from "../../../shared/TrafficBarChart";

export interface SharePublicPageProps {
  slug: string;
  dark: boolean;
  onToggleDark: () => void;
}

export function SharePublicPage({ slug, dark, onToggleDark }: SharePublicPageProps) {
  const [datePreset, setDatePreset] = useState<DateRangePreset>("7d");
  const [timezone, setTimezone] = useState<string>("");
  const [data, setData] = useState<SharedOverviewResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const windowBounds = useMemo(() => buildDateWindow(datePreset), [datePreset]);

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
  const maxPageVisitors = Math.max(1, ...(data?.top_pages.map((p) => p.visitors) ?? [1]));
  const totalVisitors = Math.max(1, data?.stats.visitors ?? 1);

  return (
    <div className="min-h-screen bg-background text-foreground">
      {/* 极简顶部导航条 */}
      <header className="border-b border-border bg-[var(--umami-sidebar-bg)]">
        <div className="mx-auto flex h-14 max-w-[1200px] items-center justify-between px-5 sm:px-8">
          <a href="/" className="flex items-center gap-2.5 text-foreground">
            <UmamiLogoIcon className="h-5 w-5" />
            <span className="text-[16px] font-bold tracking-tight">umami</span>
          </a>

          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={onToggleDark}
              aria-label={dark ? "切换浅色主题" : "切换深色主题"}
              className="flex h-8 w-8 cursor-pointer items-center justify-center rounded-lg text-muted hover:bg-surface-secondary hover:text-foreground"
            >
              {dark ? <SunIcon className="h-4 w-4" /> : <MoonIcon className="h-4 w-4" />}
            </button>
            <a
              href="/"
              className="inline-flex h-8 items-center rounded-lg border border-border bg-surface px-3 text-xs font-medium text-foreground hover:bg-surface-secondary"
            >
              登录控制台
            </a>
          </div>
        </div>
      </header>

      <main className="mx-auto flex max-w-[1200px] flex-col gap-6 px-5 py-8 sm:px-8">
        {error ? (
          <div className="umami-card flex flex-col items-center gap-2 py-16 text-center">
            <div className="text-base font-semibold text-foreground">分享页面不可访问</div>
            <p className="text-xs text-muted">{error}</p>
          </div>
        ) : !data && loading ? (
          <div className="umami-card py-16 text-center text-sm text-muted">正在加载公开统计视图...</div>
        ) : data ? (
          <>
            {/* 站点标题与筛选 */}
            <div className="flex flex-col gap-4 md:flex-row md:items-center md:justify-between">
              <div className="flex items-center gap-3">
                <div className="flex h-10 w-10 items-center justify-center rounded-xl border border-border bg-surface text-foreground">
                  <GlobeIcon className="h-5 w-5" />
                </div>
                <div>
                  <div className="flex flex-wrap items-center gap-2.5">
                    <h1 className="text-xl font-semibold tracking-tight text-foreground">{data.website.name}</h1>
                    <span className="inline-flex items-center gap-1.5 rounded-full border border-border bg-surface px-2.5 py-0.5 text-xs font-medium text-foreground tabular-nums">
                      <span className="h-2 w-2 rounded-full bg-emerald-500" />
                      <span>{data.active_visitors} 人在线</span>
                    </span>
                  </div>
                  <div className="mt-0.5 text-xs text-muted">{data.website.domain}</div>
                </div>
              </div>

              <div className="flex flex-wrap items-center gap-2">
                <select
                  aria-label="选择统计时间范围"
                  value={datePreset}
                  onChange={(e) => setDatePreset(e.target.value as DateRangePreset)}
                  className="umami-select"
                >
                  {DATE_RANGE_OPTIONS.map((opt) => (
                    <option key={opt.id} value={opt.id}>
                      {opt.label}
                    </option>
                  ))}
                </select>

                <select
                  aria-label="选择报表时区"
                  value={activeTZ}
                  onChange={(e) => setTimezone(e.target.value)}
                  className="umami-select"
                >
                  {TIMEZONE_OPTIONS.map((tz) => (
                    <option key={tz.id} value={tz.id}>
                      {tz.label}
                    </option>
                  ))}
                </select>

                <Button
                  size="sm"
                  variant="secondary"
                  isDisabled={loading}
                  onPress={() => void loadShare(activeTZ)}
                  aria-label="刷新公开数据"
                  className="h-[34px] w-[34px] min-w-[34px] px-0"
                >
                  <RefreshIcon className={`h-4 w-4 ${loading ? "animate-spin" : ""}`} />
                </Button>
              </div>
            </div>

            {/* 核心指标条 */}
            <section className="umami-card grid grid-cols-2 divide-y divide-border lg:grid-cols-4 lg:divide-x lg:divide-y-0">
              <div className="flex flex-col gap-1 px-6 py-4">
                <span className="text-xs font-medium text-muted">浏览量</span>
                <span className="text-[28px] font-bold tracking-tight text-foreground tabular-nums">
                  {formatShortNumber(data.stats.pageviews)}
                </span>
              </div>
              <div className="flex flex-col gap-1 px-6 py-4">
                <span className="text-xs font-medium text-muted">访客</span>
                <span className="text-[28px] font-bold tracking-tight text-foreground tabular-nums">
                  {formatShortNumber(data.stats.visitors)}
                </span>
              </div>
              <div className="flex flex-col gap-1 px-6 py-4">
                <span className="text-xs font-medium text-muted">事件</span>
                <span className="text-[28px] font-bold tracking-tight text-foreground tabular-nums">
                  {formatShortNumber(data.stats.events)}
                </span>
              </div>
              <div className="flex flex-col gap-1 px-6 py-4">
                <span className="text-xs font-medium text-muted">当前在线</span>
                <span className="text-[28px] font-bold tracking-tight text-emerald-600 tabular-nums dark:text-emerald-400">
                  {data.active_visitors}
                </span>
              </div>
            </section>

            {/* 趋势图 */}
            <TrafficBarChart series={data.series} loading={loading} />

            {/* 热门页面卡片 */}
            <section className="umami-card flex flex-col">
              <div className="flex items-center justify-between border-b border-border px-5 py-3.5">
                <span className="text-sm font-semibold text-foreground">页面</span>
                <span className="text-xs font-medium text-muted">访客</span>
              </div>
              <div className="flex flex-col gap-1 p-3">
                {data.top_pages.map((item) => {
                  const pct = Math.min(100, Math.round((item.visitors / totalVisitors) * 100));
                  const barW = Math.max(3, Math.round((item.visitors / maxPageVisitors) * 100));
                  return (
                    <div
                      key={item.value}
                      className="relative flex h-8 items-center justify-between overflow-hidden rounded-md px-2.5 text-[13px]"
                    >
                      <div
                        className="pointer-events-none absolute inset-y-0 left-0 rounded-md"
                        style={{ width: `${barW}%`, backgroundColor: "var(--umami-bar-fill)" }}
                      />
                      <span className="relative z-10 truncate text-foreground">{item.value}</span>
                      <span className="relative z-10 flex items-center gap-3 tabular-nums">
                        <span className="font-semibold text-foreground">{formatShortNumber(item.visitors)}</span>
                        <span className="w-9 text-right text-xs text-muted">{pct}%</span>
                      </span>
                    </div>
                  );
                })}
                {data.top_pages.length === 0 && (
                  <div className="py-10 text-center text-xs text-muted">当前统计窗口暂无页面记录</div>
                )}
              </div>
            </section>
          </>
        ) : null}
      </main>
    </div>
  );
}
