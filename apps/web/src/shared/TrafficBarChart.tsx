import { Card, Chip, EmptyState, Spinner } from "@heroui/react";
import { useMemo, useState } from "react";

import type { AnnotationItem, TimeSeriesPoint } from "./apiClient";

export interface TrafficBarChartProps {
  series: TimeSeriesPoint[];
  annotations?: AnnotationItem[];
  loading?: boolean;
}

function computeNiceMax(rawMax: number): number {
  if (rawMax <= 4) return 4;
  const magnitude = Math.pow(10, Math.floor(Math.log10(rawMax)));
  const normalized = rawMax / magnitude;
  let step = 1;
  if (normalized <= 1.2) step = 1.2;
  else if (normalized <= 2) step = 2;
  else if (normalized <= 3) step = 3;
  else if (normalized <= 5) step = 5;
  else if (normalized <= 8) step = 8;
  else step = 10;
  return Math.ceil(step * magnitude);
}

function formatAxisLabel(dateStr: string): string {
  if (dateStr.length >= 10) return dateStr.slice(5, 10);
  return dateStr;
}

export function TrafficBarChart({ series, annotations = [], loading = false }: TrafficBarChartProps) {
  const [hoveredIdx, setHoveredIdx] = useState<number | null>(null);

  const annotationMap = useMemo(() => {
    const map = new Map<string, AnnotationItem[]>();
    for (const ann of annotations) {
      const list = map.get(ann.event_date) ?? [];
      list.push(ann);
      map.set(ann.event_date, list);
    }
    return map;
  }, [annotations]);

  const rawMax = useMemo(() => {
    return Math.max(0, ...series.map((s) => Math.max(s.pageviews, s.visitors)));
  }, [series]);

  const yMax = useMemo(() => computeNiceMax(rawMax), [rawMax]);
  const yTicks = useMemo(() => [0, 0.25, 0.5, 0.75, 1].map((r) => Math.round(yMax * r)), [yMax]);

  const width = 920;
  const height = 270;
  const padLeft = 46;
  const padRight = 16;
  const padTop = 18;
  const padBottom = 38;
  const plotW = width - padLeft - padRight;
  const plotH = height - padTop - padBottom;

  const count = Math.max(1, series.length);
  const slotW = plotW / count;
  const barW = Math.max(8, Math.min(34, slotW * 0.54));

  const labelStep = count > 16 ? Math.ceil(count / 10) : count > 10 ? 2 : 1;

  const hoveredPoint = hoveredIdx !== null ? series[hoveredIdx] : null;
  const hoveredAnns = hoveredPoint ? annotationMap.get(hoveredPoint.date) ?? [] : [];

  return (
    <Card className="relative p-1">
      <Card.Content className="p-4">
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-4 text-xs text-muted">
            <span className="inline-flex items-center gap-1.5">
              <span className="h-2.5 w-2.5 rounded-sm" style={{ backgroundColor: "var(--umami-chart-uv)" }} />
              <span className="text-foreground">访客</span>
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="h-2.5 w-2.5 rounded-sm" style={{ backgroundColor: "var(--umami-chart-pv)" }} />
              <span className="text-foreground">浏览量</span>
            </span>
          </div>
          {hoveredPoint && (
            <div className="flex flex-wrap items-center gap-2 text-xs tabular-nums">
              <Chip size="sm" variant="soft" color="default">
                <Chip.Label>{hoveredPoint.date}</Chip.Label>
              </Chip>
              <Chip size="sm" variant="soft" color="accent">
                <Chip.Label>浏览量 {hoveredPoint.pageviews.toLocaleString()}</Chip.Label>
              </Chip>
              <Chip size="sm" variant="soft" color="success">
                <Chip.Label>访客 {hoveredPoint.visitors.toLocaleString()}</Chip.Label>
              </Chip>
              {hoveredAnns.length > 0 && (
                <Chip size="sm" variant="soft" color="warning">
                  <Chip.Label>{hoveredAnns[0].title}</Chip.Label>
                </Chip>
              )}
            </div>
          )}
        </div>

        {loading && series.length === 0 ? (
          <EmptyState className="flex h-[250px] flex-col items-center justify-center gap-2.5 text-sm text-muted">
            <Spinner size="md" color="accent" aria-label="加载趋势图" />
            <span>正在加载趋势图...</span>
          </EmptyState>
        ) : series.length === 0 ? (
          <EmptyState className="flex h-[250px] items-center justify-center text-sm text-muted">
            当前时间范围内暂无访问数据
          </EmptyState>
        ) : (
          <div className="relative w-full">
            <svg
              viewBox={`0 0 ${width} ${height}`}
              className="h-[250px] w-full select-none overflow-visible sm:h-[270px]"
              role="img"
              aria-label="访问量与访客趋势图"
              onMouseLeave={() => setHoveredIdx(null)}
            >
              {yTicks.map((tick, idx) => {
                const y = padTop + plotH - (tick / yMax) * plotH;
                return (
                  <g key={`${tick}-${idx}`}>
                    <line
                      x1={padLeft}
                      x2={width - padRight}
                      y1={y}
                      y2={y}
                      stroke="var(--border)"
                      strokeWidth="1"
                      strokeDasharray={idx === 0 ? undefined : "3 3"}
                    />
                    <text
                      x={padLeft - 10}
                      y={y + 4}
                      textAnchor="end"
                      fill="var(--muted)"
                      fontSize="11"
                      className="tabular-nums"
                    >
                      {tick.toLocaleString()}
                    </text>
                  </g>
                );
              })}

              {series.map((pt, idx) => {
                const slotX = padLeft + idx * slotW;
                const centerX = slotX + slotW / 2;
                const barX = centerX - barW / 2;
                const pvH = yMax > 0 ? Math.max(pt.pageviews > 0 ? 3 : 0, (pt.pageviews / yMax) * plotH) : 0;
                const uvH = yMax > 0 ? Math.max(pt.visitors > 0 ? 3 : 0, (pt.visitors / yMax) * plotH) : 0;
                const pvY = padTop + plotH - pvH;
                const uvY = padTop + plotH - uvH;
                const isHovered = hoveredIdx === idx;
                const hasAnn = annotationMap.has(pt.date);

                return (
                  <g key={pt.date} onMouseEnter={() => setHoveredIdx(idx)} className="cursor-pointer">
                    <rect
                      x={slotX}
                      y={padTop}
                      width={slotW}
                      height={plotH}
                      fill={isHovered ? "var(--umami-bar-fill)" : "transparent"}
                      rx="4"
                    />
                    {pvH > 0 && (
                      <rect
                        x={barX}
                        y={pvY}
                        width={barW}
                        height={pvH}
                        rx="3"
                        fill="var(--umami-chart-pv)"
                        opacity={hoveredIdx === null || isHovered ? 1 : 0.65}
                      />
                    )}
                    {uvH > 0 && (
                      <rect
                        x={barX}
                        y={uvY}
                        width={barW}
                        height={uvH}
                        rx="3"
                        fill="var(--umami-chart-uv)"
                        opacity={hoveredIdx === null || isHovered ? 1 : 0.72}
                      />
                    )}
                    {hasAnn && (
                      <g transform={`translate(${centerX}, ${padTop + plotH + 6})`}>
                        <polygon points="0,-4 4,0 0,4 -4,0" fill="#f59e0b" />
                      </g>
                    )}
                    {(idx % labelStep === 0 || idx === series.length - 1) && (
                      <text
                        x={centerX}
                        y={height - 10}
                        textAnchor="middle"
                        fill={isHovered ? "var(--foreground)" : "var(--muted)"}
                        fontSize="11"
                        fontWeight={isHovered ? 600 : 400}
                        className="tabular-nums"
                      >
                        {formatAxisLabel(pt.date)}
                      </text>
                    )}
                  </g>
                );
              })}
            </svg>
          </div>
        )}
      </Card.Content>
    </Card>
  );
}
