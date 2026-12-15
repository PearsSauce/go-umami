import { Card, Skeleton, Surface } from "@heroui/react";

const CHART_BAR_HEIGHTS = ["h-20", "h-32", "h-24", "h-44", "h-36", "h-52", "h-28", "h-40", "h-48", "h-32", "h-24", "h-36"];

// 全站通用视图骨架屏：用于路由按需拆包或首次会话恢复阶段，避免布局抖动与白屏闪烁。
export function PageViewSkeleton() {
  return (
    <div className="flex flex-col gap-6" role="status" aria-label="正在加载视图">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div className="flex flex-col gap-2">
          <Skeleton className="h-7 w-40 rounded-lg" />
          <Skeleton className="h-3.5 w-64 rounded-md" />
        </div>
        <div className="flex items-center gap-2">
          <Skeleton className="h-9 w-36 rounded-xl" />
          <Skeleton className="h-9 w-24 rounded-xl" />
        </div>
      </div>

      <OverviewKpiSkeleton count={4} />
      <ChartSkeleton height={260} />
    </div>
  );
}

// 指标条骨架屏：匹配 HeroUI Pro KPIGroup 的网格排布。
export function OverviewKpiSkeleton({ count = 5 }: { count?: number }) {
  const gridCols =
    count === 4 ? "grid-cols-2 lg:grid-cols-4" : count === 3 ? "grid-cols-1 sm:grid-cols-3" : "grid-cols-2 sm:grid-cols-3 lg:grid-cols-5";
  return (
    <Card role="status" aria-label="正在加载核心指标">
      <Card.Content className={`grid gap-4 py-4 ${gridCols}`}>
        {Array.from({ length: count }).map((_, idx) => (
          <div key={idx} className="flex flex-col gap-2.5 px-1">
            <Skeleton className="h-3.5 w-20 rounded-md" />
            <Skeleton className="h-7 w-24 rounded-lg" />
            <Skeleton className="h-4 w-16 rounded-full" />
          </div>
        ))}
      </Card.Content>
    </Card>
  );
}

// 趋势图区域骨架屏：匹配柱状图/面积图高度与节律。
export function ChartSkeleton({ height = 272, embedded = false }: { height?: number; embedded?: boolean }) {
  const inner = (
    <div
      className="flex flex-col justify-between gap-4"
      style={{ height }}
      role="status"
      aria-label="正在加载趋势图"
    >
      <div className="flex items-center justify-between">
        <div className="flex items-center gap-3">
          <Skeleton className="h-3.5 w-16 rounded-md" />
          <Skeleton className="h-3.5 w-16 rounded-md" />
        </div>
        <Skeleton className="h-7 w-28 rounded-lg" />
      </div>
      <div className="flex flex-1 items-end gap-2.5 px-2 pb-1">
        {CHART_BAR_HEIGHTS.map((hClass, idx) => (
          <Skeleton key={idx} className={`flex-1 rounded-t-md ${hClass}`} />
        ))}
      </div>
      <div className="flex items-center justify-between px-2">
        <Skeleton className="h-3 w-12 rounded" />
        <Skeleton className="h-3 w-12 rounded" />
        <Skeleton className="h-3 w-12 rounded" />
        <Skeleton className="h-3 w-12 rounded" />
      </div>
    </div>
  );

  if (embedded) {
    return inner;
  }

  return (
    <Card className="p-1">
      <Card.Content className="p-4">{inner}</Card.Content>
    </Card>
  );
}

// 地图画布骨架屏：用于 2D/3D 访客地理地图按需分块加载阶段。
export function MapSkeleton({ height = 380 }: { height?: number }) {
  return (
    <Card role="status" aria-label="正在加载访客地理分布地图">
      <Card.Content className="flex flex-col gap-3 p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Skeleton className="h-5 w-28 rounded-md" />
            <Skeleton className="h-5 w-36 rounded-full" />
          </div>
          <Skeleton className="h-8 w-52 rounded-xl" />
        </div>
        <Skeleton className="w-full rounded-xl" style={{ height }} />
      </Card.Content>
    </Card>
  );
}

// 表格骨架屏：用于会话、事件、用户、网站等数据表格加载阶段。
export function TableRowsSkeleton({
  rows = 6,
  columns = 5,
  wrapped = true,
}: {
  rows?: number;
  columns?: number;
  wrapped?: boolean;
}) {
  const widths = ["w-36", "w-28", "w-24", "w-20", "w-16", "w-24"];
  const body = (
    <div className="flex flex-col divide-y divide-border/60" role="status" aria-label="正在加载列表数据">
      <div className="flex items-center gap-4 px-5 py-3">
        {Array.from({ length: columns }).map((_, cIdx) => (
          <Skeleton
            key={cIdx}
            className={`h-3 rounded ${widths[cIdx % widths.length]} ${cIdx === columns - 1 ? "ml-auto" : ""}`}
          />
        ))}
      </div>
      {Array.from({ length: rows }).map((_, rIdx) => (
        <div key={rIdx} className="flex items-center gap-4 px-5 py-3.5">
          {Array.from({ length: columns }).map((_, cIdx) => (
            <Skeleton
              key={cIdx}
              className={`h-4 rounded-md ${widths[(cIdx + rIdx) % widths.length]} ${cIdx === columns - 1 ? "ml-auto" : ""}`}
            />
          ))}
        </div>
      ))}
    </div>
  );

  if (!wrapped) return body;
  return (
    <Card className="overflow-hidden p-0">
      <Card.Content className="p-0">{body}</Card.Content>
    </Card>
  );
}

// 分栏骨架屏：用于短链、像素、体验分析、团队协作等左右两栏视图。
export function SplitPanelSkeleton({ leftRows = 4, rightRows = 5 }: { leftRows?: number; rightRows?: number }) {
  return (
    <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-12" role="status" aria-label="正在加载工作台数据">
      <Card className="overflow-hidden p-0 lg:col-span-7">
        <Card.Header className="border-b border-border/60 px-5 py-3.5">
          <Skeleton className="h-4 w-28 rounded-md" />
        </Card.Header>
        <Card.Content className="flex flex-col gap-3 p-4">
          {Array.from({ length: leftRows }).map((_, idx) => (
            <div key={idx} className="flex flex-col gap-2.5 rounded-xl border border-border/60 p-4">
              <div className="flex items-center justify-between gap-2">
                <Skeleton className="h-4 w-44 rounded-md" />
                <Skeleton className="h-6 w-20 rounded-full" />
              </div>
              <Skeleton className="h-3.5 w-60 rounded" />
              <div className="flex items-center justify-between gap-2 pt-2">
                <div className="flex gap-1.5">
                  <Skeleton className="h-7 w-16 rounded-lg" />
                  <Skeleton className="h-7 w-16 rounded-lg" />
                </div>
                <div className="flex gap-1.5">
                  <Skeleton className="h-7 w-12 rounded-lg" />
                  <Skeleton className="h-7 w-12 rounded-lg" />
                </div>
              </div>
            </div>
          ))}
        </Card.Content>
      </Card>
      <Card className="overflow-hidden p-0 lg:col-span-5">
        <Card.Header className="border-b border-border/60 px-5 py-3.5">
          <Skeleton className="h-4 w-32 rounded-md" />
        </Card.Header>
        <Card.Content className="divide-y divide-border/60 p-0">
          {Array.from({ length: rightRows }).map((_, idx) => (
            <div key={idx} className="flex flex-col gap-1.5 px-5 py-3">
              <div className="flex items-center justify-between">
                <Skeleton className="h-3.5 w-28 rounded" />
                <Skeleton className="h-3 w-20 rounded" />
              </div>
              <Skeleton className="h-3 w-48 rounded" />
            </div>
          ))}
        </Card.Content>
      </Card>
    </div>
  );
}

// 看板网格骨架屏：用于自定义看板 12 列网格加载。
export function BoardGridSkeleton() {
  const spans = ["lg:col-span-8", "lg:col-span-4", "lg:col-span-6", "lg:col-span-6"];
  return (
    <div className="grid grid-cols-1 gap-5 lg:grid-cols-12" role="status" aria-label="正在加载看板组件">
      {spans.map((spanClass, idx) => (
        <Surface key={idx} variant="default" className={`flex flex-col gap-4 rounded-2xl border border-border/70 p-4 ${spanClass}`}>
          <div className="flex items-center justify-between">
            <Skeleton className="h-4 w-32 rounded-md" />
            <Skeleton className="h-3.5 w-12 rounded" />
          </div>
          <Skeleton className="h-36 w-full rounded-xl" />
        </Surface>
      ))}
    </div>
  );
}
