import {
  Alert,
  Button,
  Chip,
  Drawer,
  EmptyState,
  ProgressBar,
  ScrollShadow,
  SearchField,
  Skeleton,
  Surface,
  ToggleButton,
  ToggleButtonGroup,
} from "@heroui/react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { useEffect, useMemo, useRef, useState } from "react";

import {
  fetchOverviewMetrics,
  type MetricItem,
  type OverviewFilterParams,
} from "../../../shared/apiClient";
import { formatRegionDisplayName, formatRegionShortName } from "../../../shared/chinaRegions";
import { lookupCountryByAlpha2 } from "../../../shared/countryGeo";
import { downloadCsv } from "../../../shared/csvExport";
import { formatExactNumber, formatPercent, formatShortNumber } from "../../../shared/dateRange";
import { DownloadIcon } from "../../../shared/icons";

export interface MetricsDetailDrawerProps {
  isOpen: boolean;
  onClose: () => void;
  token: string;
  websiteId: string;
  websiteName: string;
  dimension: string;
  dimensionLabel: string;
  startAt: string;
  endAt: string;
  filters: OverviewFilterParams;
  totalVisitors: number;
  activeFilterValue?: string;
  onSelectValue: (value: string) => void;
}

type SortKey = "visitors" | "pageviews";

function formatDimensionValue(dimension: string, item: MetricItem): { primary: string; context: string; clickable: boolean } {
  const raw = item.value;
  const isFallback = raw === "" || raw === "(direct)";
  if (isFallback) {
    return {
      primary: dimension === "referrer_domain" ? "(直接访问)" : "(未知)",
      context: "",
      clickable: false,
    };
  }
  if (dimension === "country") {
    const geo = lookupCountryByAlpha2(raw);
    return {
      primary: geo ? `${geo.name} (${geo.code})` : raw,
      context: "",
      clickable: true,
    };
  }
  if (dimension === "city") {
    return {
      primary: raw,
      context: [item.region ? formatRegionShortName(item.region, item.country) : "", item.country]
        .filter(Boolean)
        .join(" · "),
      clickable: true,
    };
  }
  if (dimension === "region") {
    return {
      primary: formatRegionDisplayName(raw, item.country),
      context: item.country ?? "",
      clickable: true,
    };
  }
  return { primary: raw, context: "", clickable: true };
}

// 站点概览「查看全部」维度明细抽屉：基于 HeroUI v3 Drawer + TanStack Virtual 窗口化渲染全量排行并支持筛选与导出。
export function MetricsDetailDrawer({
  isOpen,
  onClose,
  token,
  websiteId,
  websiteName,
  dimension,
  dimensionLabel,
  startAt,
  endAt,
  filters,
  totalVisitors,
  activeFilterValue,
  onSelectValue,
}: MetricsDetailDrawerProps) {
  const [items, setItems] = useState<MetricItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  const [sortBy, setSortBy] = useState<SortKey>("visitors");
  const scrollRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!isOpen || !dimension) return;
    let cancelled = false;
    setLoading(true);
    setError(null);
    setQuery("");
    void fetchOverviewMetrics(token, websiteId, {
      startAt,
      endAt,
      dimension,
      limit: 500,
      filters,
    })
      .then((res) => {
        if (!cancelled) setItems(res.items);
      })
      .catch((err) => {
        if (!cancelled) setError(err instanceof Error ? err.message : "加载维度明细失败");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [isOpen, token, websiteId, startAt, endAt, dimension, filters]);

  const filteredAndSorted = useMemo(() => {
    const q = query.trim().toLowerCase();
    const list = q
      ? items.filter((it) => {
          const fmt = formatDimensionValue(dimension, it);
          return (
            fmt.primary.toLowerCase().includes(q) ||
            fmt.context.toLowerCase().includes(q) ||
            it.value.toLowerCase().includes(q)
          );
        })
      : items;
    return [...list].sort((a, b) => {
      if (sortBy === "pageviews") {
        return b.pageviews - a.pageviews || b.visitors - a.visitors;
      }
      return b.visitors - a.visitors || b.pageviews - a.pageviews;
    });
  }, [items, query, dimension, sortBy]);

  const maxMetric = useMemo(() => {
    if (filteredAndSorted.length === 0) return 1;
    return Math.max(1, ...filteredAndSorted.map((i) => (sortBy === "pageviews" ? i.pageviews : i.visitors)));
  }, [filteredAndSorted, sortBy]);

  const denomVisitors = Math.max(1, totalVisitors, ...items.map((i) => i.visitors));

  const rowVirtualizer = useVirtualizer({
    count: filteredAndSorted.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => 56,
    overscan: 8,
  });

  const handleExportCsv = () => {
    const rows = filteredAndSorted.map((item, idx) => {
      const fmt = formatDimensionValue(dimension, item);
      const share = formatPercent((item.visitors / denomVisitors) * 100, 1);
      return [idx + 1, fmt.primary, fmt.context, item.visitors, item.pageviews, share];
    });
    downloadCsv(
      `${websiteName}-${dimension}-metrics.csv`,
      ["排名", dimensionLabel, "归属说明", "访客数", "浏览量", "访客占比"],
      rows,
      `已导出 ${rows.length} 条「${dimensionLabel}」排行明细`,
    );
  };

  return (
    <Drawer.Backdrop isOpen={isOpen} onOpenChange={(open) => !open && onClose()} variant="blur">
      <Drawer.Content placement="right">
        <Drawer.Dialog className="flex h-full w-[92vw] max-w-[600px] flex-col sm:w-[580px]">
          <Drawer.CloseTrigger />
          <Drawer.Header className="border-b border-border/70 pb-4">
            <div className="flex flex-wrap items-center gap-2 pr-8">
              <Drawer.Heading>{dimensionLabel} · 全部明细</Drawer.Heading>
              <Chip size="sm" variant="soft" color="accent">
                <Chip.Label className="tabular-nums">{formatExactNumber(filteredAndSorted.length)} 项</Chip.Label>
              </Chip>
            </div>
            <p className="mt-1 text-xs text-muted">
              {websiteName} · 点击任意行即可将其应用为站点概览筛选条件
            </p>
          </Drawer.Header>

          <Drawer.Body className="flex min-h-0 flex-1 flex-col gap-4 py-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <SearchField
                aria-label={`搜索${dimensionLabel}`}
                value={query}
                onChange={setQuery}
                variant="secondary"
                className="min-w-[180px] flex-1"
              >
                <SearchField.Group>
                  <SearchField.SearchIcon />
                  <SearchField.Input placeholder={`按${dimensionLabel}关键词实时过滤...`} />
                  <SearchField.ClearButton />
                </SearchField.Group>
              </SearchField>

              <ToggleButtonGroup
                aria-label="排行排序字段"
                size="sm"
                selectionMode="single"
                disallowEmptySelection
                selectedKeys={new Set([sortBy])}
                onSelectionChange={(keys) => {
                  const first = [...keys][0];
                  if (first === "visitors" || first === "pageviews") {
                    setSortBy(first);
                  }
                }}
              >
                <ToggleButton id="visitors">按访客</ToggleButton>
                <ToggleButton id="pageviews">按浏览量</ToggleButton>
              </ToggleButtonGroup>

              <Button
                size="sm"
                variant="secondary"
                isDisabled={filteredAndSorted.length === 0}
                onPress={handleExportCsv}
              >
                <DownloadIcon className="h-3.5 w-3.5" />
                <span>导出 CSV</span>
              </Button>
            </div>

            {error && (
              <Alert status="danger">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description>{error}</Alert.Description>
                </Alert.Content>
              </Alert>
            )}

            {loading ? (
              <div className="flex flex-1 flex-col gap-3 py-2" role="status" aria-label="正在加载全量维度明细">
                {Array.from({ length: 8 }).map((_, idx) => (
                  <div key={idx} className="flex flex-col gap-1.5 rounded-xl border border-border/50 px-4 py-2.5">
                    <div className="flex items-center justify-between gap-2">
                      <Skeleton className="h-3.5 w-48 rounded" />
                      <Skeleton className="h-3.5 w-24 rounded" />
                    </div>
                    <Skeleton className="h-1.5 w-full rounded-full" />
                  </div>
                ))}
              </div>
            ) : filteredAndSorted.length === 0 ? (
              <EmptyState className="flex flex-1 items-center justify-center text-xs text-muted">
                未找到匹配的明细记录
              </EmptyState>
            ) : (
              <Surface variant="default" className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-xl ring-1 ring-border/70">
                <div className="grid grid-cols-[1fr_84px_84px_64px] border-b border-border/70 bg-default/40 px-4 py-2 text-[11px] font-medium text-muted">
                  <span>{dimensionLabel}</span>
                  <span className="text-right">访客</span>
                  <span className="text-right">浏览量</span>
                  <span className="text-right">占比</span>
                </div>
                <ScrollShadow ref={scrollRef} className="min-h-0 flex-1 overflow-y-auto">
                  <div style={{ height: `${rowVirtualizer.getTotalSize()}px`, position: "relative", width: "100%" }}>
                    {rowVirtualizer.getVirtualItems().map((vRow) => {
                      const item = filteredAndSorted[vRow.index];
                      const fmt = formatDimensionValue(dimension, item);
                      const activeVal = sortBy === "pageviews" ? item.pageviews : item.visitors;
                      const barPct = Math.max(3, Math.round((activeVal / maxMetric) * 100));
                      const sharePct = formatPercent((item.visitors / denomVisitors) * 100);
                      const isFiltered = activeFilterValue !== undefined && activeFilterValue === item.value;
                      return (
                        <div
                          key={`${dimension}-${item.country ?? ""}-${item.region ?? ""}-${item.value}-${vRow.index}`}
                          style={{
                            position: "absolute",
                            top: 0,
                            left: 0,
                            width: "100%",
                            height: `${vRow.size}px`,
                            transform: `translateY(${vRow.start}px)`,
                          }}
                          className="border-b border-border/50 px-2 py-1"
                        >
                          <Button
                            fullWidth
                            variant={isFiltered ? "secondary" : "ghost"}
                            isDisabled={!fmt.clickable}
                            onPress={() => {
                              if (fmt.clickable) {
                                onSelectValue(item.value);
                                onClose();
                              }
                            }}
                            className={`h-full flex-col items-stretch justify-center gap-1 rounded-lg px-2.5 text-left ${
                              isFiltered ? "ring-1 ring-accent" : ""
                            }`}
                          >
                            <div className="grid w-full grid-cols-[1fr_84px_84px_64px] items-center gap-2 text-xs">
                              <span className="flex min-w-0 items-baseline gap-1.5 truncate">
                                <span className="truncate font-medium text-foreground">{fmt.primary}</span>
                                {fmt.context && (
                                  <span className="shrink-0 text-[11px] text-muted">{fmt.context}</span>
                                )}
                              </span>
                              <span className="text-right font-semibold text-foreground tabular-nums" title={formatExactNumber(item.visitors)}>
                                {formatShortNumber(item.visitors)}
                              </span>
                              <span className="text-right text-muted tabular-nums" title={formatExactNumber(item.pageviews)}>
                                {formatShortNumber(item.pageviews)}
                              </span>
                              <span className="text-right text-muted tabular-nums">{sharePct}</span>
                            </div>
                            <ProgressBar aria-label={`${fmt.primary} 占比`} value={barPct} color="accent" size="sm">
                              <ProgressBar.Track className="h-1">
                                <ProgressBar.Fill />
                              </ProgressBar.Track>
                            </ProgressBar>
                          </Button>
                        </div>
                      );
                    })}
                  </div>
                </ScrollShadow>
              </Surface>
            )}
          </Drawer.Body>

          <Drawer.Footer className="border-t border-border/70 pt-3">
            <Button size="sm" variant="secondary" onPress={onClose}>
              关闭
            </Button>
          </Drawer.Footer>
        </Drawer.Dialog>
      </Drawer.Content>
    </Drawer.Backdrop>
  );
}
