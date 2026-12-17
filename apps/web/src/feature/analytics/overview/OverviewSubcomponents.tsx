import { TrendChip } from "@heroui-pro/react/trend-chip";
import { Button, Card, EmptyState, ProgressBar, Skeleton, Spinner, Tabs, Tooltip } from "@heroui/react";

import type { MetricItem, OverviewFilterParams, SegmentItem } from "../../../shared/apiClient";
import { formatRegionDisplayName, formatRegionShortName } from "../../../shared/chinaRegions";
import { lookupCountryByAlpha2 } from "../../../shared/countryGeo";
import { computeTrendDelta, formatExactNumber, formatPercent, formatShortNumber } from "../../../shared/dateRange";
import { ExpandIcon } from "../../../shared/icons";

export type FilterKey = keyof OverviewFilterParams;

export const FILTER_LABELS: Record<FilterKey, string> = {
  url_path: "页面路径",
  event_name: "事件",
  referrer_domain: "来源域名",
  utm_source: "UTM 来源",
  browser: "浏览器",
  os: "操作系统",
  device: "设备",
  country: "国家/地区",
  region: "省/州",
  city: "城市",
  referrer_neq: "排除来源",
  url_regex: "路径正则",
};

export interface KpiTrendBadgeProps {
  current: number;
  previous: number | undefined;
  previousLabel: string;
  invertSentiment?: boolean;
}

export function KpiTrendBadge({ current, previous, previousLabel, invertSentiment = false }: KpiTrendBadgeProps) {
  if (previous === undefined) return null;
  const delta = computeTrendDelta(current, previous, invertSentiment);
  const needsCustomArrow = invertSentiment && delta.direction !== "neutral";
  return (
    <Tooltip delay={0}>
      <span className="inline-flex">
        <TrendChip trend={delta.direction} variant="soft" size="sm" className="tabular-nums">
          {needsCustomArrow && (
            <TrendChip.Indicator>
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                {delta.pct < 0 ? <path d="M12 5v14m5-5-5 5-5-5" /> : <path d="M12 19V5m-5 5 5-5 5 5" />}
              </svg>
            </TrendChip.Indicator>
          )}
          {delta.label}
        </TrendChip>
      </span>
      <Tooltip.Content>
        <p>较上期变化（上期：{previousLabel}）</p>
      </Tooltip.Content>
    </Tooltip>
  );
}

export function segmentToFilters(seg: SegmentItem): OverviewFilterParams {
  const next: OverviewFilterParams = {};
  for (const rule of seg.parameters?.filters ?? []) {
    const val = rule.value?.trim();
    if (!val) continue;
    if (rule.op === "eq") {
      if (
        rule.column === "url_path" ||
        rule.column === "referrer_domain" ||
        rule.column === "utm_source" ||
        rule.column === "browser" ||
        rule.column === "os" ||
        rule.column === "device" ||
        rule.column === "country" ||
        rule.column === "region" ||
        rule.column === "city" ||
        rule.column === "event_name"
      ) {
        next[rule.column] = val;
      }
    } else if (rule.op === "neq" && rule.column === "referrer_domain") {
      next.referrer_neq = val;
    } else if (rule.op === "regex" && rule.column === "url_path") {
      next.url_regex = val;
    }
  }
  return next;
}

export interface BreakdownTab {
  key: FilterKey;
  label: string;
}

export interface MetricBreakdownCardProps {
  tabs: BreakdownTab[];
  activeTab: FilterKey;
  onTabChange: (key: FilterKey) => void;
  items: MetricItem[];
  totalVisitors: number;
  loading: boolean;
  activeFilterValue?: string;
  onSelectValue: (key: FilterKey, value: string) => void;
  onOpenDetail: (key: FilterKey, label: string) => void;
}

export function MetricBreakdownCard({
  tabs,
  activeTab,
  onTabChange,
  items,
  totalVisitors,
  loading,
  activeFilterValue,
  onSelectValue,
  onOpenDetail,
}: MetricBreakdownCardProps) {
  const maxVal = Math.max(1, ...items.map((i) => i.visitors));
  const denom = Math.max(1, totalVisitors, maxVal);
  const activeTabLabel = tabs.find((t) => t.key === activeTab)?.label ?? FILTER_LABELS[activeTab];

  const renderRows = () => {
    if (loading && items.length === 0) {
      return (
        <div className="flex flex-col gap-3 py-2" role="status" aria-label="正在加载维度数据">
          {Array.from({ length: 6 }).map((_, idx) => (
            <div key={idx} className="flex flex-col gap-1.5 px-2">
              <div className="flex items-center justify-between gap-2">
                <Skeleton className="h-3.5 w-36 rounded-md" />
                <Skeleton className="h-3.5 w-14 rounded-md" />
              </div>
              <Skeleton className="h-1.5 w-full rounded-full" />
            </div>
          ))}
        </div>
      );
    }
    if (items.length === 0) {
      return (
        <EmptyState className="flex h-48 items-center justify-center text-xs text-muted">
          暂无数据
        </EmptyState>
      );
    }
    return (
      <div className="flex flex-col gap-1.5">
        {items.slice(0, 8).map((item) => {
          const rawVal = item.value;
          const isFallbackDirect = rawVal === "" || rawVal === "(direct)";
          const countryGeo = !isFallbackDirect && activeTab === "country" ? lookupCountryByAlpha2(rawVal) : null;
          const displayLabel = isFallbackDirect
            ? activeTab === "referrer_domain"
              ? "(直接访问)"
              : "(未知)"
            : countryGeo
              ? `${countryGeo.name} (${countryGeo.code})`
              : activeTab === "region"
                ? formatRegionDisplayName(rawVal, item.country)
                : rawVal;
          const barPct = Math.max(3, Math.round((item.visitors / maxVal) * 100));
          const pctLabel = formatPercent((item.visitors / denom) * 100);
          const isFiltered = activeFilterValue !== undefined && activeFilterValue === rawVal;
          const clickable = !isFallbackDirect;

          const geoContext =
            !isFallbackDirect && activeTab === "city"
              ? [item.region ? formatRegionShortName(item.region, item.country) : "", item.country]
                  .filter(Boolean)
                  .join(" · ")
              : !isFallbackDirect && activeTab === "region"
                ? (item.country ?? "")
                : "";

          return (
            <Button
              key={`${activeTab}-${item.country ?? ""}-${item.region ?? ""}-${rawVal}`}
              fullWidth
              variant={isFiltered ? "secondary" : "ghost"}
              isDisabled={!clickable}
              onPress={() => clickable && onSelectValue(activeTab, rawVal)}
              className={`h-auto flex-col items-stretch gap-1.5 rounded-xl px-3 py-2 text-left ${
                isFiltered ? "ring-1 ring-accent" : ""
              }`}
            >
              <div className="flex w-full items-center justify-between gap-2 text-[13px]">
                <span className="flex min-w-0 items-baseline gap-1.5 truncate font-normal text-foreground">
                  <span className="truncate">{displayLabel}</span>
                  {geoContext && <span className="shrink-0 text-[11px] text-muted">{geoContext}</span>}
                </span>
                <span className="flex shrink-0 items-center gap-2.5 tabular-nums">
                  <span className="font-semibold text-foreground" title={formatExactNumber(item.visitors)}>
                    {formatShortNumber(item.visitors)}
                  </span>
                  <span className="w-10 text-right text-xs text-muted">{pctLabel}</span>
                </span>
              </div>
              <ProgressBar aria-label={`${displayLabel} 访客占比`} value={barPct} color="accent" size="sm">
                <ProgressBar.Track className="h-1">
                  <ProgressBar.Fill />
                </ProgressBar.Track>
              </ProgressBar>
            </Button>
          );
        })}
      </div>
    );
  };

  return (
    <Card className="flex flex-col overflow-hidden p-0">
      <Tabs
        variant="secondary"
        selectedKey={activeTab}
        onSelectionChange={(k) => onTabChange(String(k) as FilterKey)}
        className="flex flex-1 flex-col"
      >
        <div className="flex items-center justify-between gap-2 border-b border-border/70 px-4 py-2.5">
          <Tabs.ListContainer className="w-fit">
            <Tabs.List aria-label="维度切换" className="w-fit">
              {tabs.map((tab) => (
                <Tabs.Tab key={tab.key} id={tab.key} className="whitespace-nowrap px-3 text-[13px]">
                  {tab.label}
                  <Tabs.Indicator />
                </Tabs.Tab>
              ))}
            </Tabs.List>
          </Tabs.ListContainer>
          <div className="flex shrink-0 items-center gap-1.5">
            {loading && items.length > 0 && <Spinner size="sm" color="accent" aria-label="刷新维度" />}
            <span className="text-xs font-medium text-muted">访客</span>
            <Tooltip delay={0}>
              <Button
                isIconOnly
                size="sm"
                variant="ghost"
                aria-label={`查看全部${activeTabLabel}明细`}
                onPress={() => onOpenDetail(activeTab, activeTabLabel)}
                className="h-7 w-7 min-w-0"
              >
                <ExpandIcon className="h-3.5 w-3.5" />
              </Button>
              <Tooltip.Content>
                <p>查看全部{activeTabLabel}明细</p>
              </Tooltip.Content>
            </Tooltip>
          </div>
        </div>

        <Tabs.Panel id={activeTab} className="flex-1 p-3">
          {renderRows()}
        </Tabs.Panel>

        {items.length > 0 && (
          <div className="flex items-center justify-end border-t border-border/60 px-3 py-1.5">
            <Button
              size="sm"
              variant="ghost"
              onPress={() => onOpenDetail(activeTab, activeTabLabel)}
              className="h-7 px-2 text-xs text-muted"
            >
              查看全部{activeTabLabel}明细 →
            </Button>
          </div>
        )}
      </Tabs>
    </Card>
  );
}
