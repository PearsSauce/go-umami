import { AreaChart } from "@heroui-pro/react/area-chart";
import { BarChart } from "@heroui-pro/react/bar-chart";
import { ChartTooltip } from "@heroui-pro/react/chart-tooltip";
import { Card, Chip, EmptyState, Spinner, ToggleButton, ToggleButtonGroup } from "@heroui/react";
import { useId, useMemo, useState } from "react";

import type { AnnotationItem, TimeSeriesPoint } from "./apiClient";
import { formatChartAxisLabel, formatExactNumber, formatShortNumber } from "./dateRange";

export interface TrafficBarChartProps {
  series: TimeSeriesPoint[];
  annotations?: AnnotationItem[];
  loading?: boolean;
}

type ChartMode = "bar" | "area";

interface TooltipEntry {
  color?: string;
  dataKey?: string | number;
  fill?: string;
  name?: string;
  stroke?: string;
  value?: number | string;
}

interface TrafficTooltipProps {
  active?: boolean;
  label?: string | number;
  payload?: readonly TooltipEntry[];
  annotationMap: Map<string, AnnotationItem[]>;
}

function TrafficTooltipContent({ active, label, payload, annotationMap }: TrafficTooltipProps) {
  if (!active || !payload?.length) return null;
  const dateKey = String(label ?? "");
  const anns = annotationMap.get(dateKey) ?? [];

  return (
    <ChartTooltip active={active} indicator="dot">
      <ChartTooltip.Header>{dateKey}</ChartTooltip.Header>
      {payload.map((entry, idx) => {
        const color = entry.color || entry.fill || entry.stroke;
        const numericVal = typeof entry.value === "number" ? entry.value : Number(entry.value ?? 0);
        return (
          <ChartTooltip.Item key={`${String(entry.dataKey ?? entry.name ?? "series")}-${idx}`}>
            <ChartTooltip.Indicator color={color} />
            <ChartTooltip.Label>{entry.name ?? String(entry.dataKey ?? "")}</ChartTooltip.Label>
            <ChartTooltip.Value>{formatExactNumber(numericVal)}</ChartTooltip.Value>
          </ChartTooltip.Item>
        );
      })}
      {anns.map((ann) => (
        <ChartTooltip.Item key={ann.id}>
          <ChartTooltip.Indicator color="#f59e0b" />
          <ChartTooltip.Label>{ann.title}</ChartTooltip.Label>
        </ChartTooltip.Item>
      ))}
    </ChartTooltip>
  );
}

export function TrafficBarChart({ series, annotations = [], loading = false }: TrafficBarChartProps) {
  const [chartMode, setChartMode] = useState<ChartMode>("bar");
  const gradientPrefix = useId().replace(/:/g, "");

  const annotationMap = useMemo(() => {
    const map = new Map<string, AnnotationItem[]>();
    for (const ann of annotations) {
      const list = map.get(ann.event_date) ?? [];
      list.push(ann);
      map.set(ann.event_date, list);
    }
    return map;
  }, [annotations]);

  const chartData = useMemo<Record<string, string | number>[]>(
    () =>
      series.map((pt) => ({
        date: pt.date,
        pageviews: pt.pageviews,
        visitors: pt.visitors,
      })),
    [series],
  );

  const visibleAnnotations = useMemo(() => {
    if (annotations.length === 0 || series.length === 0) return [];
    const dateSet = new Set(series.map((s) => s.date));
    return annotations.filter((ann) => dateSet.has(ann.event_date));
  }, [annotations, series]);

  const pvGradId = `${gradientPrefix}-pv`;
  const uvGradId = `${gradientPrefix}-uv`;

  return (
    <Card className="relative p-1">
      <Card.Content className="p-4">
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-4 text-xs text-muted">
            <span className="inline-flex items-center gap-1.5">
              <span className="h-2.5 w-2.5 rounded-sm" style={{ backgroundColor: "var(--umami-chart-uv)" }} />
              <span className="text-foreground">访客</span>
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="h-2.5 w-2.5 rounded-sm" style={{ backgroundColor: "var(--umami-chart-pv)" }} />
              <span className="text-foreground">浏览量</span>
            </span>
            {visibleAnnotations.length > 0 && (
              <Chip size="sm" variant="soft" color="warning">
                <Chip.Label className="tabular-nums">{visibleAnnotations.length} 条时间线标注</Chip.Label>
              </Chip>
            )}
          </div>

          <ToggleButtonGroup
            aria-label="切换趋势图形态"
            size="sm"
            selectionMode="single"
            disallowEmptySelection
            selectedKeys={new Set([chartMode])}
            onSelectionChange={(keys) => {
              const first = [...keys][0];
              if (first === "bar" || first === "area") {
                setChartMode(first);
              }
            }}
          >
            <ToggleButton id="bar">柱状图</ToggleButton>
            <ToggleButton id="area">面积图</ToggleButton>
          </ToggleButtonGroup>
        </div>

        {loading && series.length === 0 ? (
          <EmptyState className="flex h-[272px] flex-col items-center justify-center gap-2.5 text-sm text-muted">
            <Spinner size="md" color="accent" aria-label="加载趋势图" />
            <span>正在加载趋势图...</span>
          </EmptyState>
        ) : series.length === 0 ? (
          <EmptyState className="flex h-[272px] items-center justify-center text-sm text-muted">
            当前时间范围内暂无访问数据
          </EmptyState>
        ) : chartMode === "bar" ? (
          <BarChart
            aria-label="访问量与访客柱状趋势图"
            data={chartData}
            height={272}
            margin={{ top: 8, right: 8, left: 0, bottom: 0 }}
          >
            <BarChart.Grid strokeDasharray="3 3" vertical={false} />
            <BarChart.XAxis
              dataKey="date"
              interval="preserveStartEnd"
              minTickGap={24}
              tickFormatter={(value) => formatChartAxisLabel(String(value))}
            />
            <BarChart.YAxis
              width={44}
              allowDecimals={false}
              tickFormatter={(value) => formatShortNumber(Number(value))}
            />
            <BarChart.Tooltip
              content={(props) => (
                <TrafficTooltipContent
                  active={props.active}
                  label={props.label}
                  payload={props.payload as readonly TooltipEntry[] | undefined}
                  annotationMap={annotationMap}
                />
              )}
            />
            <BarChart.Bar
              dataKey="visitors"
              name="访客"
              fill="var(--umami-chart-uv)"
              radius={[4, 4, 0, 0]}
              maxBarSize={28}
            />
            <BarChart.Bar
              dataKey="pageviews"
              name="浏览量"
              fill="var(--umami-chart-pv)"
              radius={[4, 4, 0, 0]}
              maxBarSize={28}
            />
          </BarChart>
        ) : (
          <AreaChart
            aria-label="访问量与访客面积趋势图"
            data={chartData}
            height={272}
            margin={{ top: 8, right: 8, left: 0, bottom: 0 }}
          >
            <defs>
              <linearGradient id={pvGradId} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stopColor="var(--umami-chart-pv)" stopOpacity={0.38} />
                <stop offset="100%" stopColor="var(--umami-chart-pv)" stopOpacity={0.04} />
              </linearGradient>
              <linearGradient id={uvGradId} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stopColor="var(--umami-chart-uv)" stopOpacity={0.42} />
                <stop offset="100%" stopColor="var(--umami-chart-uv)" stopOpacity={0.05} />
              </linearGradient>
            </defs>
            <AreaChart.Grid strokeDasharray="3 3" vertical={false} />
            <AreaChart.XAxis
              dataKey="date"
              interval="preserveStartEnd"
              minTickGap={24}
              tickFormatter={(value) => formatChartAxisLabel(String(value))}
            />
            <AreaChart.YAxis
              width={44}
              allowDecimals={false}
              tickFormatter={(value) => formatShortNumber(Number(value))}
            />
            <AreaChart.Tooltip
              content={(props) => (
                <TrafficTooltipContent
                  active={props.active}
                  label={props.label}
                  payload={props.payload as readonly TooltipEntry[] | undefined}
                  annotationMap={annotationMap}
                />
              )}
            />
            <AreaChart.Area
              type="monotone"
              dataKey="pageviews"
              name="浏览量"
              stroke="var(--umami-chart-pv)"
              fill={`url(#${pvGradId})`}
              strokeWidth={2}
            />
            <AreaChart.Area
              type="monotone"
              dataKey="visitors"
              name="访客"
              stroke="var(--umami-chart-uv)"
              fill={`url(#${uvGradId})`}
              strokeWidth={2}
            />
          </AreaChart>
        )}

        {visibleAnnotations.length > 0 && (
          <div className="mt-3 flex flex-wrap items-center gap-2 border-t border-border/60 pt-3">
            {visibleAnnotations.slice(0, 6).map((ann) => (
              <Chip key={ann.id} size="sm" variant="soft" color="warning">
                <Chip.Label className="tabular-nums">
                  {ann.event_date} · {ann.title}
                </Chip.Label>
              </Chip>
            ))}
          </div>
        )}
      </Card.Content>
    </Card>
  );
}
