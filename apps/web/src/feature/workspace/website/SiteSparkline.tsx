import { AreaChart } from "@heroui-pro/react/area-chart";
import { useId } from "react";

export function SiteSparkline({ data, siteId }: { data: Record<string, string | number>[]; siteId: string }) {
  const uid = useId().replace(/:/g, "");
  const gradId = `spark-${uid}-${siteId.slice(0, 6)}`;
  const hasTraffic = data.some((pt) => Number(pt.visitors ?? 0) > 0);
  if (data.length === 0 || !hasTraffic) {
    return <span className="whitespace-nowrap text-[11px] text-muted">暂无趋势</span>;
  }
  return (
    <div className="w-[84px]">
      <AreaChart
        aria-label="近 7 天访客趋势迷你图"
        data={data}
        width={84}
        height={32}
        margin={{ top: 4, right: 2, bottom: 2, left: 2 }}
      >
        <defs>
          <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor="var(--umami-chart-uv)" stopOpacity={0.35} />
            <stop offset="100%" stopColor="var(--umami-chart-uv)" stopOpacity={0.02} />
          </linearGradient>
        </defs>
        <AreaChart.Area
          type="monotone"
          dataKey="visitors"
          stroke="var(--umami-chart-uv)"
          fill={`url(#${gradId})`}
          strokeWidth={1.75}
          isAnimationActive={false}
        />
      </AreaChart>
    </div>
  );
}
