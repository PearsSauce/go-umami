import { Button, Card, Chip, Tabs } from "@heroui/react";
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

const TIMEZONES = [
  { id: "Asia/Shanghai", label: "Asia/Shanghai (位图直读)" },
  { id: "America/New_York", label: "America/New_York (小时拼接)" },
  { id: "Asia/Kolkata", label: "Asia/Kolkata (+05:30 精确)" },
] as const;

export interface ReportWorkbenchProps {
  token: string;
  websiteId: string;
  websiteName: string;
  startAt: string;
  endAt: string;
}

export function ReportWorkbench({ token, websiteId, websiteName, startAt, endAt }: ReportWorkbenchProps) {
  const [error, setError] = useState<string | null>(null);

  // 1. Funnel 状态
  const [funnelSteps, setFunnelSteps] = useState<FunnelStepInput[]>([
    { type: "path", value: "/" },
    { type: "path", value: "/pricing" },
    { type: "event", value: "cta_signup" },
  ]);
  const [windowMinutes, setWindowMinutes] = useState<number>(10080);
  const [funnelData, setFunnelData] = useState<FunnelResponse | null>(null);
  const [funnelLoading, setFunnelLoading] = useState(false);

  // 2. Retention 状态
  const [retentionTZ, setRetentionTZ] = useState<string>("Asia/Shanghai");
  const [retentionData, setRetentionData] = useState<RetentionResponse | null>(null);
  const [retentionLoading, setRetentionLoading] = useState(false);

  // 3. Attribution 状态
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

  const routeColor =
    retentionData?.route_used === "site_tz_bitmap"
      ? "success"
      : retentionData?.route_used === "utc_hourly_splice"
        ? "accent"
        : "warning";

  return (
    <div className="flex flex-col gap-5">
      <Card className="border border-border">
        <Card.Header>
          <Card.Title className="text-base">高级分析报表工作台（analytics.report）：{websiteName}</Card.Title>
          <Card.Description>
            全量走只读副本事务（RunReplicaReadTx），统一继承个人与四级团队 RBAC 授权，支持漏斗转化、全时区 100% 精确队列留存与首/末触点归因。
          </Card.Description>
        </Card.Header>
      </Card>

      {error && (
        <div className="rounded-xl border border-danger/40 bg-danger/10 px-4 py-2.5 text-xs text-danger">{error}</div>
      )}

      <Tabs defaultSelectedKey="funnel" className="w-full">
        <Tabs.ListContainer>
          <Tabs.List aria-label="高级报表切换">
            <Tabs.Tab id="funnel">
              漏斗转化（Funnel）
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="retention">
              全时区精确留存（Retention）
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="attribution">
              渠道归因（Attribution）
              <Tabs.Indicator />
            </Tabs.Tab>
          </Tabs.List>
        </Tabs.ListContainer>

        <Tabs.Panel id="funnel" className="pt-4">
          <Card className="border border-border">
            <Card.Header className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
              <div>
                <Card.Title className="text-base">多步有序窗口转化漏斗（POST /v1/analytics/report/me/:id/funnel）</Card.Title>
                <Card.Description>精确按 session_seq 顺序动态规划校验 t_k - t_1 ≤ 转化窗口</Card.Description>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                {[
                  { mins: 60, label: "60 分钟" },
                  { mins: 1440, label: "24 小时" },
                  { mins: 10080, label: "7 天" },
                ].map((w) => (
                  <Button
                    key={w.mins}
                    size="sm"
                    variant={windowMinutes === w.mins ? "primary" : "secondary"}
                    onPress={() => setWindowMinutes(w.mins)}
                  >
                    {w.label}
                  </Button>
                ))}
                <Button size="sm" variant="primary" isDisabled={funnelLoading} onPress={() => void loadFunnel()}>
                  {funnelLoading ? "计算中..." : "重新计算"}
                </Button>
              </div>
            </Card.Header>
            <Card.Content className="flex flex-col gap-4">
              <div className="flex flex-col gap-2 rounded-lg border border-border/70 bg-surface p-3">
                {funnelSteps.map((st, idx) => (
                  <div key={idx} className="flex flex-wrap items-center gap-2">
                    <span className="w-14 font-mono text-xs text-muted">步骤 {idx + 1}</span>
                    <select
                      aria-label={`漏斗步骤 ${idx + 1} 类型`}
                      value={st.type}
                      onChange={(e) => {
                        const next = [...funnelSteps];
                        next[idx] = { ...next[idx], type: e.target.value as ReportStepType };
                        setFunnelSteps(next);
                      }}
                      className="rounded-md border border-border bg-background px-2 py-1 text-xs text-foreground"
                    >
                      <option value="path">页面路径 (path)</option>
                      <option value="event">自定义事件 (event)</option>
                    </select>
                    <input
                      aria-label={`漏斗步骤 ${idx + 1} 匹配值`}
                      value={st.value}
                      onChange={(e) => {
                        const next = [...funnelSteps];
                        next[idx] = { ...next[idx], value: e.target.value };
                        setFunnelSteps(next);
                      }}
                      className="flex-1 rounded-md border border-border bg-background px-2.5 py-1 font-mono text-xs text-foreground"
                    />
                    {funnelSteps.length > 2 && (
                      <Button
                        size="sm"
                        variant="tertiary"
                        onPress={() => setFunnelSteps(funnelSteps.filter((_, i) => i !== idx))}
                      >
                        移除
                      </Button>
                    )}
                  </div>
                ))}
                {funnelSteps.length < 8 && (
                  <div>
                    <Button
                      size="sm"
                      variant="secondary"
                      onPress={() => setFunnelSteps([...funnelSteps, { type: "path", value: "/docs/getting-started" }])}
                    >
                      添加漏斗步骤
                    </Button>
                  </div>
                )}
              </div>

              <div className="flex flex-col gap-3">
                {funnelData?.steps.map((s) => {
                  const widthPct = Math.max(4, Math.min(100, s.overall_conversion_rate));
                  return (
                    <div key={s.step} className="rounded-lg border border-border bg-surface p-3">
                      <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                        <div className="flex items-center gap-2">
                          <Chip color="accent" variant="soft" size="sm">
                            <Chip.Label>Step {s.step}</Chip.Label>
                          </Chip>
                          <span className="font-mono text-foreground">
                            [{s.type}] {s.value}
                          </span>
                        </div>
                        <div className="flex items-center gap-3 font-mono tabular-nums">
                          <span className="text-foreground">
                            UV <strong>{s.visitors}</strong>
                          </span>
                          <span className="text-success">步转化 {s.step_conversion_rate}%</span>
                          <span className="text-accent">总转化 {s.overall_conversion_rate}%</span>
                          {s.step > 1 && <span className="text-muted">流失 {s.dropoff}</span>}
                        </div>
                      </div>
                      <div className="mt-2 h-2.5 w-full overflow-hidden rounded-full bg-border/50">
                        <div className="h-full rounded-full bg-accent transition-all" style={{ width: `${widthPct}%` }} />
                      </div>
                    </div>
                  );
                })}
              </div>
            </Card.Content>
          </Card>
        </Tabs.Panel>

        <Tabs.Panel id="retention" className="pt-4">
          <Card className="border border-border">
            <Card.Header className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div>
                <div className="flex flex-wrap items-center gap-2">
                  <Card.Title className="text-base">全时区 100% 精确窗口队列留存（GET /retention）</Card.Title>
                  {retentionData && (
                    <Chip color={routeColor} variant="soft" size="sm">
                      <Chip.Label>路由层：{retentionData.route_used}</Chip.Label>
                    </Chip>
                  )}
                </div>
                <Card.Description>
                  Cohort(d) = DayBM(d) \ ⋃DayBM(0..d-1)，Retained(d, k) = |Cohort(d) ∩ DayBM(d+k)|，零 HLL 近似误差。
                </Card.Description>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                {TIMEZONES.map((tz) => (
                  <Button
                    key={tz.id}
                    size="sm"
                    variant={retentionTZ === tz.id ? "primary" : "secondary"}
                    onPress={() => setRetentionTZ(tz.id)}
                  >
                    {tz.label}
                  </Button>
                ))}
              </div>
            </Card.Header>
            <Card.Content>
              {retentionLoading && !retentionData ? (
                <div className="py-8 text-center text-xs text-muted">正在计算精确留存矩阵...</div>
              ) : (
                <div className="overflow-x-auto rounded-lg border border-border">
                  <table className="w-full border-collapse text-left font-mono text-xs">
                    <thead>
                      <tr className="border-b border-border bg-surface text-muted">
                        <th className="px-3 py-2">队列日期（{retentionData?.timezone ?? retentionTZ}）</th>
                        <th className="px-3 py-2 text-right">新增队列</th>
                        {Array.from({ length: 8 }, (_, i) => (
                          <th key={i} className="px-2.5 py-2 text-center">
                            D+{i}
                          </th>
                        ))}
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-border/60">
                      {retentionData?.rows.map((row) => (
                        <tr key={row.date}>
                          <td className="px-3 py-2 text-foreground">{row.date}</td>
                          <td className="px-3 py-2 text-right font-semibold text-foreground">{row.cohort_size}</td>
                          {Array.from({ length: 8 }, (_, offset) => {
                            const cell = row.retention.find((c) => c.day_offset === offset);
                            if (!cell) {
                              return (
                                <td key={offset} className="px-2.5 py-2 text-center text-muted/40">
                                  -
                                </td>
                              );
                            }
                            const alpha = Math.max(0.08, Math.min(0.85, cell.rate / 100));
                            return (
                              <td
                                key={offset}
                                title={`${cell.visitors} / ${row.cohort_size} (${cell.rate}%)`}
                                style={{
                                  backgroundColor:
                                    cell.visitors > 0 ? `color-mix(in oklch, var(--accent) ${Math.round(alpha * 70)}%, transparent)` : undefined,
                                }}
                                className="px-2.5 py-2 text-center text-foreground"
                              >
                                {cell.rate}%
                              </td>
                            );
                          })}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </Card.Content>
          </Card>
        </Tabs.Panel>

        <Tabs.Panel id="attribution" className="pt-4">
          <Card className="border border-border">
            <Card.Header className="flex flex-col gap-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <Card.Title className="text-base">多模型转化归因（POST /v1/analytics/report/me/:id/attribution）</Card.Title>
                  <Card.Description>
                    在回溯窗内对转化访客精确归因至首触点或末触点来源（无外部触点记为 (direct)）
                  </Card.Description>
                </div>
                <Chip color="success" variant="soft" size="sm">
                  <Chip.Label>总转化访客：{attrData?.total_conversions ?? 0}</Chip.Label>
                </Chip>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  size="sm"
                  variant={attrModel === "first_touch" ? "primary" : "secondary"}
                  onPress={() => setAttrModel("first_touch")}
                >
                  首触点 (first_touch)
                </Button>
                <Button
                  size="sm"
                  variant={attrModel === "last_touch" ? "primary" : "secondary"}
                  onPress={() => setAttrModel("last_touch")}
                >
                  末触点 (last_touch)
                </Button>
                <Button
                  size="sm"
                  variant={attrChannel === "referrer_domain" ? "primary" : "secondary"}
                  onPress={() => setAttrChannel("referrer_domain")}
                >
                  来源域名 (referrer_domain)
                </Button>
                <Button
                  size="sm"
                  variant={attrChannel === "utm_source" ? "primary" : "secondary"}
                  onPress={() => setAttrChannel("utm_source")}
                >
                  UTM 来源 (utm_source)
                </Button>
                <select
                  aria-label="归因目标类型"
                  value={goalType}
                  onChange={(e) => {
                    const nextType = e.target.value as ReportStepType;
                    setGoalType(nextType);
                    setGoalValue(nextType === "event" ? "cta_signup" : "/pricing");
                  }}
                  className="rounded-md border border-border bg-surface px-2 py-1 text-xs text-foreground"
                >
                  <option value="event">事件目标</option>
                  <option value="path">页面目标</option>
                </select>
                <input
                  aria-label="归因目标值"
                  value={goalValue}
                  onChange={(e) => setGoalValue(e.target.value)}
                  className="w-36 rounded-md border border-border bg-surface px-2.5 py-1 font-mono text-xs text-foreground"
                />
                <select
                  aria-label="归因回溯天数"
                  value={lookbackDays}
                  onChange={(e) => setLookbackDays(Number(e.target.value))}
                  className="rounded-md border border-border bg-surface px-2 py-1 text-xs text-foreground"
                >
                  <option value={7}>回溯 7 天</option>
                  <option value={30}>回溯 30 天</option>
                  <option value={90}>回溯 90 天</option>
                </select>
                <Button size="sm" variant="primary" isDisabled={attrLoading} onPress={() => void loadAttribution()}>
                  {attrLoading ? "计算中..." : "执行归因"}
                </Button>
              </div>
            </Card.Header>
            <Card.Content>
              <div className="flex flex-col gap-2.5">
                {attrData?.items.map((item) => (
                  <div key={item.channel} className="rounded-lg border border-border bg-surface p-3">
                    <div className="flex items-center justify-between text-xs">
                      <span className="font-mono font-medium text-foreground">{item.channel}</span>
                      <span className="font-mono tabular-nums text-muted">
                        转化 <strong className="text-foreground">{item.conversions}</strong> · 占比{" "}
                        <strong className="text-success">{item.share}%</strong>
                      </span>
                    </div>
                    <div className="mt-1.5 h-2 w-full overflow-hidden rounded-full bg-border/50">
                      <div
                        className="h-full rounded-full bg-success/80 transition-all"
                        style={{ width: `${Math.max(3, item.share)}%` }}
                      />
                    </div>
                  </div>
                ))}
                {attrData && attrData.items.length === 0 && (
                  <div className="rounded-lg border border-dashed border-border p-6 text-center text-xs text-muted">
                    当前时间窗口内暂无匹配目标的转化访客。
                  </div>
                )}
              </div>
            </Card.Content>
          </Card>
        </Tabs.Panel>
      </Tabs>
    </div>
  );
}
