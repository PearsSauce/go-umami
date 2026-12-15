import { ChartTooltip } from "@heroui-pro/react/chart-tooltip";
import { ComposedChart } from "@heroui-pro/react/composed-chart";
import { LineChart } from "@heroui-pro/react/line-chart";
import { PieChart } from "@heroui-pro/react/pie-chart";
import {
  Alert,
  Button,
  Card,
  Chip,
  EmptyState,
  Input,
  ListBox,
  ProgressBar,
  Select,
  Spinner,
  Table,
  Tabs,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
} from "@heroui/react";
import { useCallback, useEffect, useMemo, useState } from "react";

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
import { downloadCsv } from "../../../shared/csvExport";
import {
  type CustomDateRange,
  type DateRangePreset,
  formatDateWindowLabel,
  formatExactNumber,
  formatPercent,
  TIMEZONE_OPTIONS,
} from "../../../shared/dateRange";
import { DateRangeSelector } from "../../../shared/DateRangeSelector";
import { DownloadIcon } from "../../../shared/icons";
import { ChartSkeleton, TableRowsSkeleton } from "../../../shared/PageSkeletons";

export interface ReportWorkbenchProps {
  token: string;
  websiteId: string;
  websiteName: string;
  datePreset: DateRangePreset;
  onDatePresetChange: (preset: DateRangePreset) => void;
  customDateRange: CustomDateRange | null;
  onCustomDateRangeChange: (range: CustomDateRange) => void;
  startAt: string;
  endAt: string;
  timezone?: string;
}

const WINDOW_OPTIONS = [
  { id: "60", label: "窗口 60 分钟" },
  { id: "1440", label: "窗口 24 小时" },
  { id: "10080", label: "窗口 7 天" },
] as const;

const LOOKBACK_OPTIONS = [
  { id: "7", label: "回溯 7 天" },
  { id: "30", label: "回溯 30 天" },
  { id: "90", label: "回溯 90 天" },
] as const;

const ATTRIBUTION_PALETTE = [
  "var(--umami-chart-uv)",
  "#10b981",
  "#f59e0b",
  "#8b5cf6",
  "#ec4899",
  "#06b6d4",
  "#f97316",
] as const;

interface ReportTooltipEntry {
  color?: string;
  dataKey?: string | number;
  fill?: string;
  name?: string;
  payload?: Record<string, unknown>;
  stroke?: string;
  value?: number | string;
}

function FunnelTooltipContent({
  active,
  label,
  payload,
}: {
  active?: boolean;
  label?: string | number;
  payload?: readonly ReportTooltipEntry[];
}) {
  if (!active || !payload?.length) return null;
  const row = payload[0]?.payload;
  const targetValue = typeof row?.target === "string" ? row.target : String(label ?? "");
  const dropoff = typeof row?.dropoff === "number" ? row.dropoff : 0;

  return (
    <ChartTooltip active={active} indicator="dot">
      <ChartTooltip.Header>
        {String(label ?? "")} · {targetValue}
      </ChartTooltip.Header>
      {payload.map((entry, idx) => {
        const isRate = entry.dataKey === "rate";
        const num = typeof entry.value === "number" ? entry.value : Number(entry.value ?? 0);
        return (
          <ChartTooltip.Item key={`${String(entry.dataKey ?? idx)}-${idx}`}>
            <ChartTooltip.Indicator color={entry.color || entry.fill || entry.stroke} />
            <ChartTooltip.Label>{entry.name ?? String(entry.dataKey ?? "")}</ChartTooltip.Label>
            <ChartTooltip.Value>{isRate ? formatPercent(num, 1) : formatExactNumber(num)}</ChartTooltip.Value>
          </ChartTooltip.Item>
        );
      })}
      {dropoff > 0 && (
        <ChartTooltip.Item>
          <ChartTooltip.Indicator color="#f59e0b" />
          <ChartTooltip.Label>本步流失</ChartTooltip.Label>
          <ChartTooltip.Value>{formatExactNumber(dropoff)}</ChartTooltip.Value>
        </ChartTooltip.Item>
      )}
    </ChartTooltip>
  );
}

function RetentionTooltipContent({
  active,
  label,
  payload,
}: {
  active?: boolean;
  label?: string | number;
  payload?: readonly ReportTooltipEntry[];
}) {
  if (!active || !payload?.length) return null;
  return (
    <ChartTooltip active={active} indicator="line">
      <ChartTooltip.Header>{String(label ?? "")}</ChartTooltip.Header>
      {payload.map((entry, idx) => {
        const num = typeof entry.value === "number" ? entry.value : Number(entry.value ?? 0);
        return (
          <ChartTooltip.Item key={`${String(entry.dataKey ?? idx)}-${idx}`}>
            <ChartTooltip.Indicator color={entry.color || entry.stroke} />
            <ChartTooltip.Label>{entry.name ?? String(entry.dataKey ?? "")}</ChartTooltip.Label>
            <ChartTooltip.Value>{formatPercent(num, 1)}</ChartTooltip.Value>
          </ChartTooltip.Item>
        );
      })}
    </ChartTooltip>
  );
}

function AttributionTooltipContent({
  active,
  payload,
}: {
  active?: boolean;
  payload?: readonly ReportTooltipEntry[];
}) {
  if (!active || !payload?.length) return null;
  const entry = payload[0];
  const row = entry?.payload;
  const channel = typeof row?.channel === "string" ? row.channel : String(entry?.name ?? "");
  const conversions = typeof row?.conversions === "number" ? row.conversions : Number(entry?.value ?? 0);
  const share = typeof row?.share === "number" ? row.share : 0;
  const sliceColor = typeof row?.fill === "string" ? row.fill : entry?.color || entry?.fill;

  return (
    <ChartTooltip active={active} indicator="dot">
      <ChartTooltip.Header>{channel}</ChartTooltip.Header>
      <ChartTooltip.Item>
        <ChartTooltip.Indicator color={sliceColor} />
        <ChartTooltip.Label>转化访客</ChartTooltip.Label>
        <ChartTooltip.Value>{formatExactNumber(conversions)}</ChartTooltip.Value>
      </ChartTooltip.Item>
      <ChartTooltip.Item>
        <ChartTooltip.Indicator color={sliceColor} />
        <ChartTooltip.Label>占比</ChartTooltip.Label>
        <ChartTooltip.Value>{formatPercent(share, 1)}</ChartTooltip.Value>
      </ChartTooltip.Item>
    </ChartTooltip>
  );
}

export function ReportWorkbench({
  token,
  websiteId,
  websiteName,
  datePreset,
  onDatePresetChange,
  customDateRange,
  onCustomDateRangeChange,
  startAt,
  endAt,
  timezone = "Asia/Shanghai",
}: ReportWorkbenchProps) {
  const [activeTab, setActiveTab] = useState<"funnel" | "retention" | "attribution">("funnel");
  const [error, setError] = useState<string | null>(null);

  const [funnelSteps, setFunnelSteps] = useState<FunnelStepInput[]>([
    { type: "path", value: "/" },
    { type: "path", value: "/pricing" },
    { type: "event", value: "cta_signup" },
  ]);
  const [windowMinutes, setWindowMinutes] = useState<number>(10080);
  const [funnelData, setFunnelData] = useState<FunnelResponse | null>(null);
  const [funnelLoading, setFunnelLoading] = useState(false);

  const [retentionTZ, setRetentionTZ] = useState<string>("Asia/Shanghai");
  const [retentionDays, setRetentionDays] = useState<7 | 14 | 30>(7);
  const [retentionData, setRetentionData] = useState<RetentionResponse | null>(null);
  const [retentionLoading, setRetentionLoading] = useState(false);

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
        maxDays: retentionDays,
      });
      setRetentionData(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "留存分析失败");
    } finally {
      setRetentionLoading(false);
    }
  }, [token, websiteId, startAt, endAt, retentionTZ, retentionDays]);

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

  // 仅在对应报表子视图激活时执行重查询，避免首次进入报表页同时触发三路聚合负载。
  useEffect(() => {
    if (activeTab === "funnel") {
      void loadFunnel();
    }
  }, [activeTab, loadFunnel]);

  useEffect(() => {
    if (activeTab === "retention") {
      void loadRetention();
    }
  }, [activeTab, loadRetention]);

  useEffect(() => {
    if (activeTab === "attribution") {
      void loadAttribution();
    }
  }, [activeTab, loadAttribution]);

  const funnelChartData = useMemo<Record<string, string | number>[]>(() => {
    if (!funnelData?.steps.length) return [];
    return funnelData.steps.map((s) => ({
      label: `步骤 ${s.step}`,
      target: s.value,
      visitors: s.visitors,
      rate: Number(s.overall_conversion_rate.toFixed(1)),
      dropoff: s.dropoff,
    }));
  }, [funnelData]);

  const retentionCurveData = useMemo<Record<string, string | number>[]>(() => {
    const rows = retentionData?.rows ?? [];
    if (rows.length === 0) return [];
    const latestRow = rows[rows.length - 1];
    const points: Record<string, string | number>[] = [];
    for (let day = 0; day <= retentionDays; day++) {
      let totalCohort = 0;
      let totalRetained = 0;
      for (const row of rows) {
        const cell = row.retention.find((c) => c.day_offset === day);
        if (cell) {
          totalCohort += row.cohort_size;
          totalRetained += cell.visitors;
        }
      }
      if (totalCohort === 0) continue;
      const avgRate = Number(((totalRetained / totalCohort) * 100).toFixed(1));
      const latestCell = latestRow.retention.find((c) => c.day_offset === day);
      const point: Record<string, string | number> = {
        day: `第 ${day} 天`,
        avgRate,
      };
      if (latestCell && rows.length > 1) {
        point.latestRate = Number(latestCell.rate.toFixed(1));
      }
      points.push(point);
    }
    return points;
  }, [retentionData, retentionDays]);

  const handleExportReportCsv = () => {
    if (activeTab === "funnel" && funnelData?.steps.length) {
      downloadCsv(
        `${websiteName}-funnel.csv`,
        ["步骤", "类型", "目标值", "到达访客", "流失访客", "步进转化率", "总体转化率"],
        funnelData.steps.map((s) => [
          s.step,
          s.type,
          s.value,
          s.visitors,
          s.dropoff,
          formatPercent(s.step_conversion_rate, 1),
          formatPercent(s.overall_conversion_rate, 1),
        ]),
        "已导出漏斗转化报表 CSV",
      );
      return;
    }
    if (activeTab === "retention" && retentionData?.rows.length) {
      const headers = ["队列日期", "队列访客", ...Array.from({ length: retentionDays + 1 }, (_, i) => `第 ${i} 天`)];
      const rows = retentionData.rows.map((r) => [
        r.date,
        r.cohort_size,
        ...Array.from({ length: retentionDays + 1 }, (_, offset) => {
          const cell = r.retention.find((c) => c.day_offset === offset);
          return cell ? formatPercent(cell.rate, 1) : "";
        }),
      ]);
      downloadCsv(`${websiteName}-retention-${retentionDays}d.csv`, headers, rows, "已导出队列留存矩阵 CSV");
      return;
    }
    if (activeTab === "attribution" && attrData?.items.length) {
      downloadCsv(
        `${websiteName}-attribution.csv`,
        ["归因渠道", "转化访客", "占比"],
        attrData.items.map((it) => [it.channel, it.conversions, formatPercent(it.share, 1)]),
        "已导出渠道归因报表 CSV",
      );
    }
  };

  const canExportCurrent =
    (activeTab === "funnel" && Boolean(funnelData?.steps.length)) ||
    (activeTab === "retention" && Boolean(retentionData?.rows.length)) ||
    (activeTab === "attribution" && Boolean(attrData?.items.length));

  const hasLatestCohortCurve = useMemo(
    () => retentionCurveData.some((pt) => typeof pt.latestRate === "number"),
    [retentionCurveData],
  );

  const attributionSlices = useMemo(() => {
    const items = attrData?.items ?? [];
    return items.map((item, idx) => ({
      channel: item.channel,
      conversions: item.conversions,
      share: item.share,
      fill: ATTRIBUTION_PALETTE[idx % ATTRIBUTION_PALETTE.length],
    }));
  }, [attrData]);

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">报表</h1>
          <p className="mt-0.5 text-xs text-muted">{websiteName} · 漏斗转化、留存队列与转化渠道归因</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Chip size="sm" variant="soft" color="default" className="hidden sm:inline-flex">
            <Chip.Label className="font-mono text-[11px] tabular-nums">
              {formatDateWindowLabel(datePreset, startAt, endAt, timezone)}
            </Chip.Label>
          </Chip>
          <DateRangeSelector
            preset={datePreset}
            onPresetChange={onDatePresetChange}
            customRange={customDateRange}
            onCustomRangeChange={onCustomDateRangeChange}
            timezone={timezone}
          />
          <Tooltip delay={0}>
            <Button
              isIconOnly
              size="sm"
              variant="secondary"
              isDisabled={!canExportCurrent}
              onPress={handleExportReportCsv}
              aria-label="导出当前报表 CSV"
            >
              <DownloadIcon className="h-4 w-4" />
            </Button>
            <Tooltip.Content>
              <p>导出当前报表 CSV</p>
            </Tooltip.Content>
          </Tooltip>
        </div>
      </div>

      {error && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{error}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      <Tabs
        selectedKey={activeTab}
        onSelectionChange={(k) => setActiveTab(String(k) as "funnel" | "retention" | "attribution")}
        className="w-full"
      >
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
            <Card className="lg:col-span-5">
              <Card.Header className="flex flex-row items-center justify-between gap-2">
                <Card.Title className="text-sm">转化步骤配置</Card.Title>
                <Select
                  aria-label="转化窗口"
                  variant="secondary"
                  value={String(windowMinutes)}
                  onChange={(k) => k != null && setWindowMinutes(Number(k))}
                  className="w-36"
                >
                  <Select.Trigger>
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      {WINDOW_OPTIONS.map((opt) => (
                        <ListBox.Item key={opt.id} id={opt.id} textValue={opt.label}>
                          {opt.label}
                          <ListBox.ItemIndicator />
                        </ListBox.Item>
                      ))}
                    </ListBox>
                  </Select.Popover>
                </Select>
              </Card.Header>

              <Card.Content className="flex flex-col gap-3">
                {funnelSteps.map((st, idx) => (
                  <div key={idx} className="flex items-center gap-2">
                    <Chip size="sm" variant="soft" color="default">
                      <Chip.Label className="tabular-nums">{idx + 1}</Chip.Label>
                    </Chip>
                    <Select
                      aria-label={`步骤 ${idx + 1} 类型`}
                      variant="secondary"
                      value={st.type}
                      onChange={(k) => {
                        if (k == null) return;
                        const next = [...funnelSteps];
                        next[idx] = { ...next[idx], type: String(k) as ReportStepType };
                        setFunnelSteps(next);
                      }}
                      className="w-24 shrink-0"
                    >
                      <Select.Trigger>
                        <Select.Value />
                        <Select.Indicator />
                      </Select.Trigger>
                      <Select.Popover>
                        <ListBox>
                          <ListBox.Item id="path" textValue="页面">
                            页面
                            <ListBox.ItemIndicator />
                          </ListBox.Item>
                          <ListBox.Item id="event" textValue="事件">
                            事件
                            <ListBox.ItemIndicator />
                          </ListBox.Item>
                        </ListBox>
                      </Select.Popover>
                    </Select>
                    <TextField
                      aria-label={`步骤 ${idx + 1} 目标值`}
                      variant="secondary"
                      value={st.value}
                      onChange={(v) => {
                        const next = [...funnelSteps];
                        next[idx] = { ...next[idx], value: v };
                        setFunnelSteps(next);
                      }}
                      className="min-w-0 flex-1"
                    >
                      <Input className="font-mono text-xs" />
                    </TextField>
                    {funnelSteps.length > 2 && (
                      <Button
                        size="sm"
                        variant="ghost"
                        onPress={() => setFunnelSteps(funnelSteps.filter((_, i) => i !== idx))}
                      >
                        移除
                      </Button>
                    )}
                  </div>
                ))}

                <div className="flex items-center justify-between pt-2">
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
                    {funnelLoading && <Spinner size="sm" color="current" />}
                    <span>{funnelLoading ? "运行中..." : "运行漏斗"}</span>
                  </Button>
                </div>
              </Card.Content>
            </Card>

            <Card className="lg:col-span-7">
              <Card.Header className="flex flex-row items-center justify-between">
                <Card.Title className="text-sm">转化漏斗结果</Card.Title>
                <span className="text-xs text-muted">
                  转化窗口：{windowMinutes >= 1440 ? `${Math.round(windowMinutes / 1440)} 天` : `${windowMinutes} 分钟`}
                </span>
              </Card.Header>
              <Card.Content className="flex flex-col gap-5">
                {funnelChartData.length > 0 && (
                  <div className="flex flex-col gap-2">
                    <div className="flex flex-wrap items-center gap-4 text-xs text-muted">
                      <span className="inline-flex items-center gap-1.5">
                        <span className="h-2.5 w-2.5 rounded-sm" style={{ backgroundColor: "var(--umami-chart-uv)" }} />
                        <span className="text-foreground">步骤访客数</span>
                      </span>
                      <span className="inline-flex items-center gap-1.5">
                        <span className="h-0.5 w-3 rounded-full bg-emerald-500" />
                        <span className="text-foreground">累计转化率 (%)</span>
                      </span>
                    </div>
                    <ComposedChart
                      aria-label="漏斗步骤访客与累计转化率组合图"
                      data={funnelChartData}
                      height={220}
                      margin={{ top: 8, right: 8, left: 0, bottom: 0 }}
                    >
                      <ComposedChart.Grid strokeDasharray="3 3" vertical={false} />
                      <ComposedChart.XAxis dataKey="label" />
                      <ComposedChart.YAxis yAxisId="visitors" width={40} allowDecimals={false} />
                      <ComposedChart.YAxis
                        yAxisId="rate"
                        orientation="right"
                        width={42}
                        domain={[0, 100]}
                        tickFormatter={(v) => `${v}%`}
                      />
                      <ComposedChart.Tooltip
                        content={(props) => (
                          <FunnelTooltipContent
                            active={props.active}
                            label={props.label}
                            payload={props.payload as readonly ReportTooltipEntry[] | undefined}
                          />
                        )}
                      />
                      <ComposedChart.Bar
                        yAxisId="visitors"
                        dataKey="visitors"
                        name="访客数"
                        fill="var(--umami-chart-uv)"
                        radius={[6, 6, 0, 0]}
                        maxBarSize={44}
                      />
                      <ComposedChart.Line
                        yAxisId="rate"
                        type="monotone"
                        dataKey="rate"
                        name="总转化率"
                        stroke="#10b981"
                        strokeWidth={2.5}
                        dot={{ r: 4 }}
                        activeDot={{ r: 5 }}
                      />
                    </ComposedChart>
                  </div>
                )}

                <div className="flex flex-col gap-4">
                  {funnelData?.steps.map((s) => {
                    const widthPct = Math.max(3, Math.min(100, s.overall_conversion_rate));
                    return (
                      <div key={s.step} className="flex flex-col gap-1.5">
                        <div className="flex flex-wrap items-center justify-between gap-2 text-[13px]">
                          <div className="flex items-center gap-2">
                            <Chip size="sm" variant="soft" color="accent">
                              <Chip.Label className="tabular-nums">{s.step}</Chip.Label>
                            </Chip>
                            <span className="font-medium text-foreground">{s.value}</span>
                            <Chip size="sm" variant="soft" color="default">
                              <Chip.Label>{s.type === "event" ? "事件" : "页面"}</Chip.Label>
                            </Chip>
                          </div>
                          <div className="flex items-center gap-3 text-xs tabular-nums">
                            <span className="font-semibold text-foreground">{formatExactNumber(s.visitors)} 访客</span>
                            <span className="text-emerald-600 dark:text-emerald-400">
                              总转化 {formatPercent(s.overall_conversion_rate, 1)}
                            </span>
                            {s.step > 1 && <span className="text-muted">流失 {formatExactNumber(s.dropoff)}</span>}
                          </div>
                        </div>
                        <ProgressBar aria-label={`步骤 ${s.step} 转化率`} value={widthPct} color="accent" size="md">
                          <ProgressBar.Track className="h-2.5">
                            <ProgressBar.Fill />
                          </ProgressBar.Track>
                        </ProgressBar>
                      </div>
                    );
                  })}
                </div>
                {!funnelLoading && (!funnelData || funnelData.steps.length === 0) && (
                  <EmptyState className="py-12 text-center text-xs text-muted">暂无漏斗结果</EmptyState>
                )}
              </Card.Content>
            </Card>
          </div>
        </Tabs.Panel>

        {/* 留存 */}
        <Tabs.Panel id="retention" className="pt-5">
          <Card>
            <Card.Header className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div>
                <Card.Title className="text-sm">队列留存热力表</Card.Title>
                <Card.Description>按每日首次访问队列追踪后续 {retentionDays} 天精确回访留存率</Card.Description>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <ToggleButtonGroup
                  aria-label="选择留存观察窗口"
                  size="sm"
                  selectionMode="single"
                  disallowEmptySelection
                  selectedKeys={new Set([String(retentionDays)])}
                  onSelectionChange={(keys) => {
                    const first = Number([...keys][0]);
                    if (first === 7 || first === 14 || first === 30) {
                      setRetentionDays(first);
                    }
                  }}
                >
                  <ToggleButton id="7">7 天</ToggleButton>
                  <ToggleButton id="14">14 天</ToggleButton>
                  <ToggleButton id="30">30 天</ToggleButton>
                </ToggleButtonGroup>

                <Select
                  aria-label="留存报表时区"
                  variant="secondary"
                  value={retentionTZ}
                  onChange={(k) => k != null && setRetentionTZ(String(k))}
                  className="w-52"
                >
                  <Select.Trigger>
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      {TIMEZONE_OPTIONS.map((tz) => (
                        <ListBox.Item key={tz.id} id={tz.id} textValue={tz.label}>
                          {tz.label}
                          <ListBox.ItemIndicator />
                        </ListBox.Item>
                      ))}
                    </ListBox>
                  </Select.Popover>
                </Select>
              </div>
            </Card.Header>
            <Card.Content className="flex flex-col gap-5">
              {retentionLoading && !retentionData ? (
                <div className="flex flex-col gap-5">
                  <ChartSkeleton height={200} embedded />
                  <TableRowsSkeleton rows={5} columns={6} wrapped={false} />
                </div>
              ) : !retentionData || retentionData.rows.length === 0 ? (
                <EmptyState className="py-12 text-center text-xs text-muted">当前时间范围内暂无留存队列数据</EmptyState>
              ) : (
                <>
                  {retentionCurveData.length > 0 && (
                    <div className="flex flex-col gap-2">
                      <div className="flex flex-wrap items-center gap-4 text-xs text-muted">
                        <span className="inline-flex items-center gap-1.5">
                          <span className="h-0.5 w-3 rounded-full" style={{ backgroundColor: "var(--umami-chart-uv)" }} />
                          <span className="text-foreground">加权平均留存率</span>
                        </span>
                        {hasLatestCohortCurve && (
                          <span className="inline-flex items-center gap-1.5">
                            <span className="h-0.5 w-3 rounded-full bg-emerald-500" />
                            <span className="text-foreground">最新队列留存率</span>
                          </span>
                        )}
                      </div>
                      <LineChart
                        aria-label="7 日留存衰减趋势图"
                        data={retentionCurveData}
                        height={210}
                        margin={{ top: 8, right: 12, left: 0, bottom: 0 }}
                      >
                        <LineChart.Grid strokeDasharray="3 3" vertical={false} />
                        <LineChart.XAxis dataKey="day" />
                        <LineChart.YAxis width={42} domain={[0, 100]} tickFormatter={(v) => `${v}%`} />
                        <LineChart.Tooltip
                          content={(props) => (
                            <RetentionTooltipContent
                              active={props.active}
                              label={props.label}
                              payload={props.payload as readonly ReportTooltipEntry[] | undefined}
                            />
                          )}
                        />
                        <LineChart.Line
                          type="monotone"
                          dataKey="avgRate"
                          name="加权平均留存"
                          stroke="var(--umami-chart-uv)"
                          strokeWidth={2.5}
                          dot={{ r: 3.5 }}
                          activeDot={{ r: 5 }}
                        />
                        {hasLatestCohortCurve && (
                          <LineChart.Line
                            type="monotone"
                            dataKey="latestRate"
                            name="最新队列"
                            stroke="#10b981"
                            strokeWidth={2}
                            strokeDasharray="4 4"
                            dot={{ r: 3 }}
                          />
                        )}
                      </LineChart>
                    </div>
                  )}

                  <Table>
                  <Table.ScrollContainer>
                    <Table.Content aria-label="留存队列热力表" className="text-xs tabular-nums">
                      <Table.Header>
                        <Table.Column isRowHeader>日期</Table.Column>
                        <Table.Column className="text-right">访客</Table.Column>
                        {Array.from({ length: retentionDays + 1 }, (_, i) => (
                          <Table.Column key={i} className="text-center">
                            第 {i} 天
                          </Table.Column>
                        ))}
                      </Table.Header>
                      <Table.Body>
                        {retentionData.rows.map((row) => (
                          <Table.Row key={row.date} id={row.date}>
                            <Table.Cell className="font-medium text-foreground">{row.date}</Table.Cell>
                            <Table.Cell className="text-right font-semibold text-foreground">
                              {formatExactNumber(row.cohort_size)}
                            </Table.Cell>
                            {Array.from({ length: retentionDays + 1 }, (_, offset) => {
                              const cell = row.retention.find((c) => c.day_offset === offset);
                              if (!cell) {
                                return (
                                  <Table.Cell key={offset} className="text-center text-muted/40">
                                    —
                                  </Table.Cell>
                                );
                              }
                              const intensity = Math.max(0.08, Math.min(0.85, cell.rate / 100));
                              return (
                                <Table.Cell
                                  key={offset}
                                  style={{
                                    backgroundColor:
                                      cell.visitors > 0
                                        ? `color-mix(in oklch, var(--accent) ${Math.round(intensity * 62)}%, transparent)`
                                        : undefined,
                                  }}
                                  className="text-center font-medium text-foreground"
                                >
                                  {formatPercent(cell.rate, 1)}
                                </Table.Cell>
                              );
                            })}
                          </Table.Row>
                        ))}
                      </Table.Body>
                    </Table.Content>
                  </Table.ScrollContainer>
                </Table>
                </>
              )}
            </Card.Content>
          </Card>
        </Tabs.Panel>

        {/* 归因 */}
        <Tabs.Panel id="attribution" className="pt-5">
          <Card>
            <Card.Header className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div className="flex flex-wrap items-center gap-2">
                <Select
                  aria-label="归因模型"
                  variant="secondary"
                  value={attrModel}
                  onChange={(k) => k != null && setAttrModel(String(k) as "first_touch" | "last_touch")}
                  className="w-36"
                >
                  <Select.Trigger>
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      <ListBox.Item id="first_touch" textValue="首次触点归因">
                        首次触点归因
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                      <ListBox.Item id="last_touch" textValue="末次触点归因">
                        末次触点归因
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                    </ListBox>
                  </Select.Popover>
                </Select>

                <Select
                  aria-label="归因维度"
                  variant="secondary"
                  value={attrChannel}
                  onChange={(k) => k != null && setAttrChannel(String(k) as "referrer_domain" | "utm_source")}
                  className="w-32"
                >
                  <Select.Trigger>
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      <ListBox.Item id="referrer_domain" textValue="来源域名">
                        来源域名
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                      <ListBox.Item id="utm_source" textValue="UTM 渠道">
                        UTM 渠道
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                    </ListBox>
                  </Select.Popover>
                </Select>

                <Select
                  aria-label="转化目标类型"
                  variant="secondary"
                  value={goalType}
                  onChange={(k) => {
                    if (k == null) return;
                    const nextType = String(k) as ReportStepType;
                    setGoalType(nextType);
                    setGoalValue(nextType === "event" ? "cta_signup" : "/pricing");
                  }}
                  className="w-32"
                >
                  <Select.Trigger>
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      <ListBox.Item id="event" textValue="目标：事件">
                        目标：事件
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                      <ListBox.Item id="path" textValue="目标：页面">
                        目标：页面
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                    </ListBox>
                  </Select.Popover>
                </Select>

                <TextField aria-label="目标值" variant="secondary" value={goalValue} onChange={setGoalValue} className="w-40">
                  <Input className="font-mono text-xs" />
                </TextField>

                <Select
                  aria-label="回溯窗口"
                  variant="secondary"
                  value={String(lookbackDays)}
                  onChange={(k) => k != null && setLookbackDays(Number(k))}
                  className="w-32"
                >
                  <Select.Trigger>
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      {LOOKBACK_OPTIONS.map((opt) => (
                        <ListBox.Item key={opt.id} id={opt.id} textValue={opt.label}>
                          {opt.label}
                          <ListBox.ItemIndicator />
                        </ListBox.Item>
                      ))}
                    </ListBox>
                  </Select.Popover>
                </Select>

                <Button size="sm" variant="primary" isDisabled={attrLoading} onPress={() => void loadAttribution()}>
                  {attrLoading && <Spinner size="sm" color="current" />}
                  <span>{attrLoading ? "计算中..." : "运行归因"}</span>
                </Button>
              </div>
              <div className="text-xs text-muted tabular-nums">
                总转化访客：<strong className="text-foreground">{formatExactNumber(attrData?.total_conversions ?? 0)}</strong>
              </div>
            </Card.Header>

            <Card.Content>
              {attributionSlices.length > 0 ? (
                <div className="grid grid-cols-1 items-center gap-6 lg:grid-cols-12">
                  <div className="relative lg:col-span-5">
                    <PieChart aria-label="渠道归因占比环形图" height={250}>
                      <PieChart.Tooltip
                        content={(props) => (
                          <AttributionTooltipContent
                            active={props.active}
                            payload={props.payload as readonly ReportTooltipEntry[] | undefined}
                          />
                        )}
                      />
                      <PieChart.Pie
                        data={attributionSlices}
                        dataKey="conversions"
                        nameKey="channel"
                        innerRadius={62}
                        outerRadius={96}
                        paddingAngle={2}
                        strokeWidth={0}
                      >
                        {attributionSlices.map((slice) => (
                          <PieChart.Cell key={slice.channel} fill={slice.fill} />
                        ))}
                      </PieChart.Pie>
                    </PieChart>
                    <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center text-center tabular-nums">
                      <span className="text-[11px] text-muted">总转化</span>
                      <span className="text-2xl font-bold tracking-tight text-foreground">
                        {formatExactNumber(attrData?.total_conversions ?? 0)}
                      </span>
                    </div>
                  </div>

                  <div className="flex flex-col gap-3 lg:col-span-7">
                    {attributionSlices.map((item) => (
                      <div key={item.channel} className="flex flex-col gap-1.5 text-[13px]">
                        <div className="flex items-center justify-between gap-3">
                          <span className="inline-flex min-w-0 items-center gap-2 font-medium text-foreground">
                            <span
                              className="h-2.5 w-2.5 shrink-0 rounded-full"
                              style={{ backgroundColor: item.fill }}
                            />
                            <span className="truncate">{item.channel}</span>
                          </span>
                          <span className="flex shrink-0 items-center gap-3 tabular-nums">
                            <span className="font-semibold text-foreground">
                              {formatExactNumber(item.conversions)} 次转化
                            </span>
                            <span className="w-12 text-right text-xs text-muted">{formatPercent(item.share, 1)}</span>
                          </span>
                        </div>
                        <ProgressBar
                          aria-label={`${item.channel} 归因占比`}
                          value={Math.max(3, item.share)}
                          color="accent"
                          size="sm"
                        >
                          <ProgressBar.Track className="h-1.5">
                            <ProgressBar.Fill />
                          </ProgressBar.Track>
                        </ProgressBar>
                      </div>
                    ))}
                  </div>
                </div>
              ) : attrData ? (
                <EmptyState className="py-12 text-center text-xs text-muted">
                  当前时间范围内暂无匹配目标的转化记录
                </EmptyState>
              ) : null}
            </Card.Content>
          </Card>
        </Tabs.Panel>
      </Tabs>
    </div>
  );
}
