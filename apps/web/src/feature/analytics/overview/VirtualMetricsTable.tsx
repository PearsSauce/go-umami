import { Button, Card, Chip, SearchField, Surface } from "@heroui/react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { useMemo, useRef, useState } from "react";

import { formatDurationSeconds, formatExactNumber, formatPercent } from "../../../shared/dateRange";

interface PathMetricRow {
  id: number;
  urlPath: string;
  exactUV: number;
  pageviews: number;
  bounceRate: number;
  avgDurationSec: number;
}

const TOTAL_ROWS = 10_000;

function generateRows(): PathMetricRow[] {
  const prefixes = ["/docs", "/blog", "/pricing", "/features", "/changelog", "/guides"];
  const rows: PathMetricRow[] = new Array(TOTAL_ROWS);
  for (let i = 0; i < TOTAL_ROWS; i++) {
    const prefix = prefixes[i % prefixes.length];
    const uv = Math.max(12, Math.round(140_000 / Math.pow(i + 1, 0.72)));
    rows[i] = {
      id: i + 1,
      urlPath: `${prefix}/article-${String(i + 1).padStart(5, "0")}`,
      exactUV: uv,
      pageviews: Math.round(uv * (1.25 + (i % 7) * 0.14)),
      bounceRate: Number((28 + ((i * 17) % 48)).toFixed(1)),
      avgDurationSec: 42 + ((i * 23) % 240),
    };
  }
  return rows;
}

// Phase 0 原型：纯开源 HeroUI v3 组件语义 + @tanstack/react-virtual 承载 10,000 行指标明细。
export function VirtualMetricsTable() {
  const allRows = useMemo(() => generateRows(), []);
  const [query, setQuery] = useState("");
  const scrollRef = useRef<HTMLDivElement | null>(null);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return allRows;
    return allRows.filter((r) => r.urlPath.includes(q));
  }, [allRows, query]);

  const rowVirtualizer = useVirtualizer({
    count: filtered.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => 44,
    overscan: 6,
  });

  const virtualItems = rowVirtualizer.getVirtualItems();

  return (
    <Card className="w-full">
      <Card.Header className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <Card.Title>HeroUI v3 + TanStack Virtual 万行指标明细表</Card.Title>
          <Card.Description>
            针对万行 URL 指标采用 TanStack Virtual 窗口化渲染，锁定实际 DOM 节点数并保持 HeroUI v3 语义层次。
          </Card.Description>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Chip color="success" variant="soft" size="sm">
            <Chip.Label className="tabular-nums">总行数：{formatExactNumber(filtered.length)}</Chip.Label>
          </Chip>
          <Chip color="accent" variant="soft" size="sm">
            <Chip.Label>实际 DOM 行：{virtualItems.length}</Chip.Label>
          </Chip>
        </div>
      </Card.Header>

      <Card.Content className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <SearchField
            aria-label="筛选路径"
            value={query}
            onChange={setQuery}
            variant="secondary"
            className="w-full max-w-md"
          >
            <SearchField.Group>
              <SearchField.SearchIcon />
              <SearchField.Input placeholder="输入路径关键词实时过滤（例如 /pricing 或 00999）" />
              <SearchField.ClearButton />
            </SearchField.Group>
          </SearchField>
          <div className="flex items-center gap-2">
            <Button
              size="sm"
              variant="secondary"
              onPress={() => rowVirtualizer.scrollToIndex(Math.min(5000, Math.max(0, filtered.length - 1)))}
            >
              跳至第 5,000 行
            </Button>
            <Button size="sm" variant="tertiary" onPress={() => rowVirtualizer.scrollToIndex(0)}>
              回到顶部
            </Button>
          </div>
        </div>

        <Surface variant="default" className="overflow-hidden rounded-xl ring-1 ring-border/70">
          <div className="grid grid-cols-[72px_1fr_120px_120px_100px_110px] border-b border-border bg-default/40 px-4 py-2.5 text-xs font-semibold text-muted">
            <span>#</span>
            <span>URL 路径</span>
            <span className="text-right">精确 UV</span>
            <span className="text-right">浏览量 PV</span>
            <span className="text-right">跳出率</span>
            <span className="text-right">平均停留</span>
          </div>

          <div ref={scrollRef} className="h-[360px] overflow-y-auto" data-testid="virtual-table-viewport">
            <div style={{ height: `${rowVirtualizer.getTotalSize()}px`, position: "relative", width: "100%" }}>
              {virtualItems.map((vRow) => {
                const row = filtered[vRow.index];
                return (
                  <div
                    key={row.id}
                    data-index={vRow.index}
                    style={{
                      position: "absolute",
                      top: 0,
                      left: 0,
                      width: "100%",
                      height: `${vRow.size}px`,
                      transform: `translateY(${vRow.start}px)`,
                    }}
                    className="grid grid-cols-[72px_1fr_120px_120px_100px_110px] items-center border-b border-border/60 px-4 text-sm hover:bg-default/30"
                  >
                    <span className="font-mono text-xs text-muted">{row.id}</span>
                    <span className="truncate font-mono text-foreground">{row.urlPath}</span>
                    <span className="text-right font-mono tabular-nums text-foreground">
                      {formatExactNumber(row.exactUV)}
                    </span>
                    <span className="text-right font-mono tabular-nums text-muted">
                      {formatExactNumber(row.pageviews)}
                    </span>
                    <span className="text-right font-mono tabular-nums text-muted">
                      {formatPercent(row.bounceRate, 1)}
                    </span>
                    <span className="text-right font-mono tabular-nums text-muted">
                      {formatDurationSeconds(row.avgDurationSec)}
                    </span>
                  </div>
                );
              })}
            </div>
          </div>
        </Surface>
      </Card.Content>
    </Card>
  );
}
