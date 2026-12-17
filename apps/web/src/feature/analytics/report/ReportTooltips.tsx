import { ChartTooltip } from "@heroui-pro/react/chart-tooltip";

import { formatExactNumber, formatPercent } from "../../../shared/dateRange";

export const WINDOW_OPTIONS = [
  { id: "60", label: "窗口 60 分钟" },
  { id: "1440", label: "窗口 24 小时" },
  { id: "10080", label: "窗口 7 天" },
] as const;

export const LOOKBACK_OPTIONS = [
  { id: "7", label: "回溯 7 天" },
  { id: "30", label: "回溯 30 天" },
  { id: "90", label: "回溯 90 天" },
] as const;

export const JOURNEY_STEP_OPTIONS = [
  { id: "2", label: "深度 2 步" },
  { id: "3", label: "深度 3 步" },
  { id: "4", label: "深度 4 步" },
  { id: "5", label: "深度 5 步" },
  { id: "6", label: "深度 6 步" },
  { id: "7", label: "深度 7 步" },
] as const;

export const ATTRIBUTION_PALETTE = [
  "var(--umami-chart-uv)",
  "#10b981",
  "#f59e0b",
  "#8b5cf6",
  "#ec4899",
  "#06b6d4",
  "#f97316",
] as const;

export interface ReportTooltipEntry {
  color?: string;
  dataKey?: string | number;
  fill?: string;
  name?: string;
  payload?: Record<string, unknown>;
  stroke?: string;
  value?: number | string;
}

export function FunnelTooltipContent({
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

export function RetentionTooltipContent({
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

export function AttributionTooltipContent({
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

export function GoalsTooltipContent({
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
  const targetValue = typeof row?.target === "string" ? row.target : "";
  return (
    <ChartTooltip active={active} indicator="dot">
      <ChartTooltip.Header>
        {String(label ?? "")}
        {targetValue ? ` · ${targetValue}` : ""}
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
    </ChartTooltip>
  );
}
