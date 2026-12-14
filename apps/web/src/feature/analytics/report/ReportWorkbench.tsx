import { Button, Tabs } from "@heroui/react";
import { useCallback, useEffect, useState } from "react";

import {
  type AttributionResponse,
  fetchRetentionReport,
  type FunnelResponse,
  type FunnelStepInput,
  type ReportStepType,
  type RetentionResponse,
  runAttributionReport,
  runFunnelReport,
} from "../../../shared/apiClient";
import { DATE_RANGE_OPTIONS, type DateRangePreset, TIMEZONE_OPTIONS } from "../../../shared/dateRange";

export interface ReportWorkbenchProps {
  token: string;
  websiteId: string;
  websiteName: string;
  datePreset: DateRangePreset;
  onDatePresetChange: (preset: DateRangePreset) => void;
  startAt: string;
  endAt: string;
}

export function ReportWorkbench({
  token,
  websiteId,
  websiteName,
  datePreset,
  onDatePresetChange,
  startAt,
  endAt,
}: ReportWorkbenchProps) {
  const [error, setError] = useState<string | null>(null);

  // 1. 漏斗分析状态
  const [funnelSteps, setFunnelSteps] = useState<FunnelStepInput[]>([
    { type: "path", value: "/" },
    { type: "path", value: "/pricing" },
    { type: "event", value: "cta_signup" },
  ]);
  const [windowMinutes, setWindowMinutes] = useState<number>(10080);
  const [funnelData, setFunnelData] = useState<FunnelResponse | null>(null);
  const [funnelLoading, setFunnelLoading] = useState(false);

  // 2. 留存分析状态
  const [retentionTZ, setRetentionTZ] = useState<string>("Asia/Shanghai");
  const [retentionData, setRetentionData] = useState<RetentionResponse | null>(null);
  const [retentionLoading, setRetentionLoading] = useState(false);

  // 3. 归因分析状态
  const [attrModel, setAttrModel] = useState<"first_touch" | "last_touch">("first_touch");
  const [attrChannel, setAttrChannel] = useState<"referrer_domain" | "utm_source">("referrer_domain");
  const [goalType, setGoalType] = useState<ReportStepType>("event");
  const [goalValue, setGoalValue] = useState<string>("cta_signup");
  const [lookbackDays, setLookbackDays] = useState<number>(30);
  const [attrData, setAttrData] = useState<AttributionResponse | null>(null);
  const [attrLoading, setAttrLoading] = useState(false);

  const loadFunnel = useCallback(async () => {
    if (!websiteId) return;
    setFunnelLoading(true);
    setError(null);
    try {
      const res = await runFunnelReport(token, websiteId, {
        start_at: startAt,
        end_at: endAt,
        window_minutes: windowMinutes,
        steps: funnelSteps,
      });
      setFunnelData(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "漏斗分析失败");
    } finally {
      setFunnelLoading(false);
    }
  }, [token, websiteId, startAt, endAt, windowMinutes, funnelSteps]);

  const loadRetention = useCallback(async () => {
    if (!websiteId) return;
    setRetentionLoading(true);
    setError(null);
    try {
      const res = await fetchRetentionReport(token, websiteId, {
        startAt,
        endAt,
        tz: retentionTZ,
        maxDays: 7,
      });
      setRetentionData(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "留存分析失败");
    } finally {
      setRetentionLoading(false);
    }
  }, [token, websiteId, startAt, endAt, retentionTZ]);

  const loadAttribution = useCallback(async () => {
    if (!websiteId) return;
    setAttrLoading(true);
    setError(null);
    try {
      const res = await runAttributionReport(token, websiteId, {
        start_at: startAt,
        end_at: endAt,
        model: attrModel,
        channel: attrChannel,
        goal_type: goalType,
        goal_value: goalValue,
        lookback_days: lookbackDays,
      });
      setAttrData(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "归因分析失败");
    } finally {
      setAttrLoading(false);
    }
  }, [token, websiteId, startAt, endAt, attrModel, attrChannel, goalType, goalValue, lookbackDays]);

  useEffect(() => {
    void loadFunnel();
  }, [loadFunnel]);

  useEffect(() => {
    void loadRetention();
  }, [loadRetention]);

  useEffect(() => {
    void loadAttribution();
  }, [loadAttribution]);

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">报表</h1>
          <p className="mt-0.5 text-xs text-muted">{websiteName} · 漏斗转化、留存队列与转化渠道归因</p>
        </div>
        <select
          aria-label="选择统计时间范围"
          value={datePreset}
          onChange={(e) => onDatePresetChange(e.target.value as DateRangePreset)}
          className="umami-select"
        >
          {DATE_RANGE_OPTIONS.map((opt) => (
            <option key={opt.id} value={opt.id}>
              {opt.label}
            </option>
          ))}
        </select>
      </div>

      {error && (
        <div className="rounded-xl border border-danger/35 bg-danger/10 px-4 py-2.5 text-xs text-danger">{error}</div>
      )}

      <Tabs defaultSelectedKey="funnel" className="w-full">
        <Tabs.ListContainer>
          <Tabs.List aria-label="报表类型切换">
            <Tabs.Tab id="funnel">
              漏斗分析
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="retention">
              留存分析
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="attribution">
              归因分析
              <Tabs.Indicator />
            </Tabs.Tab>
          </Tabs.List>
        </Tabs.ListContainer>

        {/* 漏斗 */}
        <Tabs.Panel id="funnel" className="pt-5">
          <div className="grid grid-cols-1 gap-5 lg:grid-cols-12">
            <div className="umami-card flex flex-col gap-4 p-5 lg:col-span-5">
              <div className="flex items-center justify-between">
                <h2 className="text-sm font-semibold text-foreground">转化步骤配置</h2>
                <select
                  aria-label="转化窗口"
                  value={windowMinutes}
                  onChange={(e) => setWindowMinutes(Number(e.target.value))}
                  className="umami-select h-8 text-xs"
                >
                  <option value={60}>窗口 60 分钟</option>
                  <option value={1440}>窗口 24 小时</option>
                  <option value={10080}>窗口 7 天</option>
                </select>
              </div>

              <div className="flex flex-col gap-2.5">
                {funnelSteps.map((st, idx) => (
                  <div key={idx} className="flex items-center gap-2">
                    <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-full bg-surface-secondary text-xs font-medium text-muted tabular-nums">
                      {idx + 1}
                    </span>
                    <select
                      aria-label={`步骤 ${idx + 1} 类型`}
                      value={st.type}
                      onChange={(e) => {
                        const next = [...funnelSteps];
                        next[idx] = { ...next[idx], type: e.target.value as ReportStepType };
                        setFunnelSteps(next);
                      }}
                      className="umami-select h-8 text-xs"
                    >
                      <option value="path">页面</option>
                      <option value="event">事件</option>
                    </select>
                    <input
                      aria-label={`步骤 ${idx + 1} 目标值`}
                      value={st.value}
                      onChange={(e) => {
                        const next = [...funnelSteps];
                        next[idx] = { ...next[idx], value: e.target.value };
                        setFunnelSteps(next);
                      }}
                      className="umami-input h-8 min-w-0 flex-1 font-mono text-xs"
                    />
                    {funnelSteps.length > 2 && (
                      <Button
                        size="sm"
                        variant="tertiary"
                        onPress={() => setFunnelSteps(funnelSteps.filter((_, i) => i !== idx))}
                        className="h-8 px-2 text-xs"
                      >
                        移除
                      </Button>
                    )}
                  </div>
                ))}
              </div>

              <div className="flex items-center justify-between pt-1">
                {funnelSteps.length < 8 ? (
                  <Button
                    size="sm"
                    variant="secondary"
                    onPress={() => setFunnelSteps([...funnelSteps, { type: "path", value: "/docs/getting-started" }])}
                  >
                    + 添加步骤
                  </Button>
                ) : (
                  <span />
                )}
                <Button size="sm" variant="primary" isDisabled={funnelLoading} onPress={() => void loadFunnel()}>
                  {funnelLoading ? "运行中..." : "运行漏斗"}
                </Button>
              </div>
            </div>

            <div className="umami-card flex flex-col gap-4 p-5 lg:col-span-7">
              <div className="flex items-center justify-between">
                <h2 className="text-sm font-semibold text-foreground">转化漏斗结果</h2>
                <span className="text-xs text-muted">
                  转化窗口：{windowMinutes >= 1440 ? `${Math.round(windowMinutes / 1440)} 天` : `${windowMinutes} 分钟`}
                </span>
              </div>

              <div className="flex flex-col gap-3.5">
                {funnelData?.steps.map((s) => {
                  const widthPct = Math.max(3, Math.min(100, s.overall_conversion_rate));
                  return (
                    <div key={s.step} className="flex flex-col gap-1.5">
                      <div className="flex flex-wrap items-center justify-between gap-2 text-[13px]">
                        <div className="flex items-center gap-2">
                          <span className="flex h-5 w-5 items-center justify-center rounded-full bg-accent/15 text-[11px] font-semibold text-accent tabular-nums">
                            {s.step}
                          </span>
                          <span className="font-medium text-foreground">{s.value}</span>
                          <span className="text-xs text-muted">{s.type === "event" ? "事件" : "页面"}</span>
                        </div>
                        <div className="flex items-center gap-3 text-xs tabular-nums">
                          <span className="font-semibold text-foreground">{s.visitors.toLocaleString()} 访客</span>
                          <span className="text-emerald-600 dark:text-emerald-400">总转化 {s.overall_conversion_rate}%</span>
                          {s.step > 1 && <span className="text-muted">流失 {s.dropoff}</span>}
                        </div>
                      </div>
                      <div className="h-3 w-full overflow-hidden rounded-md bg-surface-secondary">
                        <div
                          className="h-full rounded-md transition-all"
                          style={{ width: `${widthPct}%`, backgroundColor: "var(--umami-chart-uv)" }}
                        />
                      </div>
                    </div>
                  );
                })}
                {!funnelLoading && (!funnelData || funnelData.steps.length === 0) && (
                  <div className="py-12 text-center text-xs text-muted">暂无漏斗结果</div>
                )}
              </div>
            </div>
          </div>
        </Tabs.Panel>

        {/* 留存 */}
        <Tabs.Panel id="retention" className="pt-5">
          <div className="umami-card flex flex-col gap-4 p-5">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div>
                <h2 className="text-sm font-semibold text-foreground">队列留存热力表</h2>
                <p className="mt-0.5 text-xs text-muted">按每日首次访问队列追踪后续 7 天精确回访留存率</p>
              </div>
              <select
                aria-label="留存报表时区"
                value={retentionTZ}
                onChange={(e) => setRetentionTZ(e.target.value)}
                className="umami-select"
              >
                {TIMEZONE_OPTIONS.map((tz) => (
                  <option key={tz.id} value={tz.id}>
                    {tz.label}
                  </option>
                ))}
              </select>
            </div>

            {retentionLoading && !retentionData ? (
              <div className="py-12 text-center text-xs text-muted">正在计算留存矩阵...</div>
            ) : (
              <div className="overflow-x-auto rounded-lg border border-border">
                <table className="w-full border-collapse text-left text-xs tabular-nums">
                  <thead>
                    <tr className="border-b border-border bg-surface-secondary text-muted">
                      <th className="px-4 py-2.5 font-medium">日期</th>
                      <th className="px-4 py-2.5 text-right font-medium">访客</th>
                      {Array.from({ length: 8 }, (_, i) => (
                        <th key={i} className="px-3 py-2.5 text-center font-medium">
                          第 {i} 天
                        </th>
                      ))}
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border/70">
                    {retentionData?.rows.map((row) => (
                      <tr key={row.date}>
                        <td className="px-4 py-2.5 font-medium text-foreground">{row.date}</td>
                        <td className="px-4 py-2.5 text-right font-semibold text-foreground">{row.cohort_size}</td>
                        {Array.from({ length: 8 }, (_, offset) => {
                          const cell = row.retention.find((c) => c.day_offset === offset);
                          if (!cell) {
                            return (
                              <td key={offset} className="px-3 py-2.5 text-center text-muted/40">
                                —
                              </td>
                            );
                          }
                          const intensity = Math.max(0.08, Math.min(0.85, cell.rate / 100));
                          return (
                            <td
                              key={offset}
                              title={`${cell.visitors} / ${row.cohort_size} (${cell.rate}%)`}
                              style={{
                                backgroundColor:
                                  cell.visitors > 0
                                    ? `color-mix(in oklch, var(--accent) ${Math.round(intensity * 62)}%, transparent)`
                                    : undefined,
                              }}
                              className="px-3 py-2.5 text-center font-medium text-foreground"
                            >
                              {cell.rate}%
                            </td>
                          );
                        })}
                      </tr>
                    ))}
                    {(!retentionData || retentionData.rows.length === 0) && (
                      <tr>
                        <td colSpan={10} className="py-12 text-center text-xs text-muted">
                          当前时间范围内暂无留存队列数据
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        </Tabs.Panel>

        {/* 归因 */}
        <Tabs.Panel id="attribution" className="pt-5">
          <div className="umami-card flex flex-col gap-5 p-5">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex flex-wrap items-center gap-2">
                <select
                  aria-label="归因模型"
                  value={attrModel}
                  onChange={(e) => setAttrModel(e.target.value as "first_touch" | "last_touch")}
                  className="umami-select"
                >
                  <option value="first_touch">首次触点归因</option>
                  <option value="last_touch">末次触点归因</option>
                </select>
                <select
                  aria-label="归因维度"
                  value={attrChannel}
                  onChange={(e) => setAttrChannel(e.target.value as "referrer_domain" | "utm_source")}
                  className="umami-select"
                >
                  <option value="referrer_domain">来源域名</option>
                  <option value="utm_source">UTM 渠道</option>
                </select>
                <select
                  aria-label="转化目标类型"
                  value={goalType}
                  onChange={(e) => {
                    const nextType = e.target.value as ReportStepType;
                    setGoalType(nextType);
                    setGoalValue(nextType === "event" ? "cta_signup" : "/pricing");
                  }}
                  className="umami-select"
                >
                  <option value="event">目标：事件</option>
                  <option value="path">目标：页面</option>
                </select>
                <input
                  aria-label="目标值"
                  value={goalValue}
                  onChange={(e) => setGoalValue(e.target.value)}
                  className="umami-input h-[34px] w-40 font-mono text-xs"
                />
                <select
                  aria-label="回溯窗口"
                  value={lookbackDays}
                  onChange={(e) => setLookbackDays(Number(e.target.value))}
                  className="umami-select"
                >
                  <option value={7}>回溯 7 天</option>
                  <option value={30}>回溯 30 天</option>
                  <option value={90}>回溯 90 天</option>
                </select>
                <Button size="sm" variant="primary" isDisabled={attrLoading} onPress={() => void loadAttribution()}>
                  {attrLoading ? "计算中..." : "运行归因"}
                </Button>
              </div>
              <div className="text-xs text-muted tabular-nums">
                总转化访客：<strong className="text-foreground">{attrData?.total_conversions ?? 0}</strong>
              </div>
            </div>

            <div className="flex flex-col gap-1.5">
              {attrData?.items.map((item) => (
                <div
                  key={item.channel}
                  className="relative flex h-9 items-center justify-between overflow-hidden rounded-md px-3 text-[13px]"
                >
                  <div
                    className="pointer-events-none absolute inset-y-0 left-0 rounded-md"
                    style={{
                      width: `${Math.max(3, item.share)}%`,
                      backgroundColor: "var(--umami-bar-fill)",
                    }}
                  />
                  <span className="relative z-10 font-medium text-foreground">{item.channel}</span>
                  <span className="relative z-10 flex items-center gap-3 tabular-nums">
                    <span className="font-semibold text-foreground">{item.conversions} 次转化</span>
                    <span className="w-12 text-right text-xs text-muted">{item.share}%</span>
                  </span>
                </div>
              ))}
              {attrData && attrData.items.length === 0 && (
                <div className="py-12 text-center text-xs text-muted">当前时间范围内暂无匹配目标的转化记录</div>
              )}
            </div>
          </div>
        </Tabs.Panel>
      </Tabs>
    </div>
  );
}
