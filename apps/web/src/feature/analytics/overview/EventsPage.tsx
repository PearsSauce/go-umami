import {
  Alert,
  Button,
  Card,
  Chip,
  EmptyState,
  ProgressBar,
  SearchField,
  Spinner,
  Table,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
} from "@heroui/react";
import { useCallback, useEffect, useMemo, useState } from "react";

import {
  type EventDetailItem,
  fetchOverviewEvents,
  fetchOverviewMetrics,
  type MetricItem,
  type OverviewFilterParams,
  type WebsiteItem,
} from "../../../shared/apiClient";
import { downloadCsv } from "../../../shared/csvExport";
import {
  buildDateWindow,
  type CustomDateRange,
  type DateRangePreset,
  formatDateTime,
  formatDateWindowLabel,
  formatExactNumber,
} from "../../../shared/dateRange";
import { DateRangeSelector } from "../../../shared/DateRangeSelector";
import { CloseIcon, DownloadIcon } from "../../../shared/icons";
import { PaginationBar } from "../../../shared/PaginationBar";
import { formatGeoLocation, SessionJourneyDrawer } from "./SessionJourneyDrawer";

export interface EventsPageProps {
  token: string;
  website: WebsiteItem;
  datePreset: DateRangePreset;
  onDatePresetChange: (preset: DateRangePreset) => void;
  customDateRange: CustomDateRange | null;
  onCustomDateRangeChange: (range: CustomDateRange) => void;
  timezone?: string;
}

const PAGE_SIZE = 25;

export function EventsPage({
  token,
  website,
  datePreset,
  onDatePresetChange,
  customDateRange,
  onCustomDateRangeChange,
  timezone,
}: EventsPageProps) {
  const [events, setEvents] = useState<EventDetailItem[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [topEvents, setTopEvents] = useState<MetricItem[]>([]);
  const [eventTypeFilter, setEventTypeFilter] = useState<"all" | "1" | "2">("all");
  const [selectedEventName, setSelectedEventName] = useState<string>("");
  const [query, setQuery] = useState("");
  const [debouncedQuery, setDebouncedQuery] = useState("");
  const [inspectEvent, setInspectEvent] = useState<EventDetailItem | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const activeTZ = timezone || website.ReportTimezone || "Asia/Shanghai";
  const windowBounds = useMemo(
    () => buildDateWindow(datePreset, activeTZ, new Date(), customDateRange),
    [datePreset, activeTZ, customDateRange],
  );
  const windowLabel = useMemo(
    () => formatDateWindowLabel(datePreset, windowBounds.startAt, windowBounds.endAt, activeTZ),
    [datePreset, windowBounds.startAt, windowBounds.endAt, activeTZ],
  );

  useEffect(() => {
    const timer = window.setTimeout(() => setDebouncedQuery(query), 280);
    return () => window.clearTimeout(timer);
  }, [query]);

  useEffect(() => {
    setPage(1);
  }, [website.ID, datePreset, customDateRange, activeTZ, eventTypeFilter, selectedEventName, debouncedQuery]);

  const loadTopEvents = useCallback(async () => {
    try {
      const met = await fetchOverviewMetrics(token, website.ID, {
        ...windowBounds,
        dimension: "event_name",
        limit: 12,
      });
      setTopEvents(met.items.filter((m) => m.value.trim() !== "" && m.value !== "(direct)"));
    } catch {
      // 由主列表错误提示统一承载。
    }
  }, [token, website.ID, windowBounds]);

  useEffect(() => {
    void loadTopEvents();
  }, [loadTopEvents]);

  const filters = useMemo<OverviewFilterParams>(
    () => (selectedEventName ? { event_name: selectedEventName } : {}),
    [selectedEventName],
  );

  const loadEvents = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const evs = await fetchOverviewEvents(token, website.ID, {
        ...windowBounds,
        limit: PAGE_SIZE,
        offset: (page - 1) * PAGE_SIZE,
        q: debouncedQuery || undefined,
        eventType: eventTypeFilter === "1" ? 1 : eventTypeFilter === "2" ? 2 : undefined,
        filters,
      });
      setEvents(evs.items);
      setTotal(evs.total);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载事件明细失败");
    } finally {
      setLoading(false);
    }
  }, [token, website.ID, windowBounds, page, debouncedQuery, eventTypeFilter, filters]);

  useEffect(() => {
    void loadEvents();
  }, [loadEvents]);

  const maxEventCount = Math.max(1, ...topEvents.map((e) => e.visitors));

  const handleExportCsv = () => {
    const rows = events.map((ev) => [
      ev.event_type === 2 ? "自定义事件" : "页面浏览",
      ev.event_name || "",
      ev.url_path,
      formatGeoLocation(ev.country, ev.region, ev.city),
      ev.referrer_domain || "(直接访问)",
      [ev.browser, ev.os, ev.device].filter(Boolean).join(" / "),
      ev.props ? JSON.stringify(ev.props) : "",
      formatDateTime(ev.created_at, activeTZ),
    ]);
    downloadCsv(
      `${website.Name}-events-p${page}.csv`,
      ["事件类型", "事件名称", "页面路径", "地理归属", "来源域名", "客户端环境", "属性载荷", "发生时间"],
      rows,
      `已导出当前页 ${rows.length} 条事件记录`,
    );
  };

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">事件</h1>
          <p className="mt-0.5 text-xs text-muted">{website.Name} · 页面访问、自定义埋点事件流水与属性检查</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Chip size="sm" variant="soft" color="default" className="hidden sm:inline-flex">
            <Chip.Label className="font-mono text-[11px] tabular-nums">{windowLabel}</Chip.Label>
          </Chip>
          <DateRangeSelector
            preset={datePreset}
            onPresetChange={onDatePresetChange}
            customRange={customDateRange}
            onCustomRangeChange={onCustomDateRangeChange}
            timezone={activeTZ}
          />
          <Tooltip delay={0}>
            <Button
              isIconOnly
              size="sm"
              variant="secondary"
              isDisabled={events.length === 0}
              onPress={handleExportCsv}
              aria-label="导出当前页事件 CSV"
            >
              <DownloadIcon className="h-4 w-4" />
            </Button>
            <Tooltip.Content>
              <p>导出当前页 CSV</p>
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

      {topEvents.length > 0 && (
        <Card>
          <Card.Header className="flex flex-row items-center justify-between gap-2">
            <div>
              <Card.Title className="text-sm">自定义事件排行</Card.Title>
              <Card.Description>点击任意事件即可联动筛选下方事件流水</Card.Description>
            </div>
            <span className="text-xs text-muted">访客数</span>
          </Card.Header>
          <Card.Content className="flex flex-col gap-1.5">
            {topEvents.map((item) => {
              const active = selectedEventName === item.value;
              return (
                <Button
                  key={item.value}
                  fullWidth
                  variant={active ? "secondary" : "ghost"}
                  aria-pressed={active}
                  onPress={() => setSelectedEventName((prev) => (prev === item.value ? "" : item.value))}
                  className={`h-auto flex-col items-stretch gap-1.5 rounded-xl px-3 py-2 text-left ${
                    active ? "ring-1 ring-accent" : ""
                  }`}
                >
                  <div className="flex items-center justify-between gap-3 text-xs">
                    <span className="font-mono font-medium text-foreground">{item.value}</span>
                    <span className="text-muted tabular-nums">
                      <strong className="text-foreground">{formatExactNumber(item.visitors)}</strong> 访客
                    </span>
                  </div>
                  <ProgressBar
                    aria-label={`${item.value} 访客占比`}
                    value={Math.max(4, Math.round((item.visitors / maxEventCount) * 100))}
                    color="accent"
                    size="sm"
                  >
                    <ProgressBar.Track className="h-1">
                      <ProgressBar.Fill />
                    </ProgressBar.Track>
                  </ProgressBar>
                </Button>
              );
            })}
          </Card.Content>
        </Card>
      )}

      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <SearchField
            aria-label="搜索路径、事件名称或城市"
            value={query}
            onChange={setQuery}
            variant="secondary"
            className="w-64"
          >
            <SearchField.Group>
              <SearchField.SearchIcon />
              <SearchField.Input placeholder="搜索路径、事件名、城市..." />
              <SearchField.ClearButton />
            </SearchField.Group>
          </SearchField>

          {selectedEventName && (
            <Chip size="sm" variant="soft" color="accent">
              <Chip.Label className="font-mono">事件：{selectedEventName}</Chip.Label>
            </Chip>
          )}
          {selectedEventName && (
            <Button size="sm" variant="ghost" onPress={() => setSelectedEventName("")}>
              <CloseIcon className="h-3.5 w-3.5" />
              <span>清除事件筛选</span>
            </Button>
          )}
        </div>

        <ToggleButtonGroup
          aria-label="按事件类型筛选"
          size="sm"
          selectionMode="single"
          disallowEmptySelection
          selectedKeys={new Set([eventTypeFilter])}
          onSelectionChange={(keys) => {
            const first = [...keys][0];
            if (first === "all" || first === "1" || first === "2") {
              setEventTypeFilter(first);
            }
          }}
        >
          <ToggleButton id="all">全部</ToggleButton>
          <ToggleButton id="1">页面浏览</ToggleButton>
          <ToggleButton id="2">自定义事件</ToggleButton>
        </ToggleButtonGroup>
      </div>

      {loading && events.length === 0 ? (
        <Card>
          <Card.Content>
            <EmptyState className="flex flex-col items-center justify-center gap-2.5 py-14 text-xs text-muted">
              <Spinner size="md" color="accent" aria-label="加载事件流水" />
              <span>正在加载事件流水...</span>
            </EmptyState>
          </Card.Content>
        </Card>
      ) : events.length === 0 ? (
        <Card>
          <Card.Content>
            <EmptyState className="py-14 text-center text-xs text-muted">当前筛选条件下暂无事件记录</EmptyState>
          </Card.Content>
        </Card>
      ) : (
        <>
          <Table>
            <Table.ScrollContainer>
              <Table.Content aria-label="事件明细流水">
                <Table.Header>
                  <Table.Column>类型</Table.Column>
                  <Table.Column isRowHeader>路径 / 事件名称</Table.Column>
                  <Table.Column>地理归属</Table.Column>
                  <Table.Column>来源</Table.Column>
                  <Table.Column>环境</Table.Column>
                  <Table.Column className="text-right">时间</Table.Column>
                  <Table.Column className="text-right">详情</Table.Column>
                </Table.Header>
                <Table.Body>
                  {events.map((ev) => {
                    const hasProps = Boolean(ev.props && Object.keys(ev.props).length > 0);
                    return (
                      <Table.Row key={ev.event_id} id={ev.event_id}>
                        <Table.Cell>
                          <Chip color={ev.event_type === 2 ? "accent" : "default"} variant="soft" size="sm">
                            <Chip.Label>{ev.event_type === 2 ? "事件" : "浏览"}</Chip.Label>
                          </Chip>
                        </Table.Cell>
                        <Table.Cell>
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="font-medium text-foreground">{ev.event_name || ev.url_path}</span>
                            {hasProps && (
                              <Chip size="sm" variant="soft" color="warning">
                                <Chip.Label>含属性</Chip.Label>
                              </Chip>
                            )}
                          </div>
                          {ev.event_name && <div className="font-mono text-xs text-muted">{ev.url_path}</div>}
                        </Table.Cell>
                        <Table.Cell className="max-w-[160px] truncate text-xs text-foreground">
                          {formatGeoLocation(ev.country, ev.region, ev.city)}
                        </Table.Cell>
                        <Table.Cell className="text-xs text-muted">{ev.referrer_domain || "(直接访问)"}</Table.Cell>
                        <Table.Cell className="text-xs text-muted">
                          {[ev.browser, ev.os, ev.device].filter(Boolean).join(" · ") || "—"}
                        </Table.Cell>
                        <Table.Cell className="text-right text-xs text-muted tabular-nums">
                          {formatDateTime(ev.created_at, activeTZ)}
                        </Table.Cell>
                        <Table.Cell className="text-right">
                          <Button size="sm" variant="ghost" onPress={() => setInspectEvent(ev)}>
                            {hasProps ? "属性 / 轨迹" : "轨迹"}
                          </Button>
                        </Table.Cell>
                      </Table.Row>
                    );
                  })}
                </Table.Body>
              </Table.Content>
            </Table.ScrollContainer>
          </Table>

          <PaginationBar
            page={page}
            pageSize={PAGE_SIZE}
            total={total}
            disabled={loading}
            onPageChange={setPage}
          />
        </>
      )}

      <SessionJourneyDrawer
        isOpen={Boolean(inspectEvent)}
        onClose={() => setInspectEvent(null)}
        token={token}
        websiteId={website.ID}
        visitId={inspectEvent?.visit_id ?? ""}
        sessionSeq={inspectEvent?.session_seq}
        startAt={windowBounds.startAt}
        endAt={windowBounds.endAt}
        timezone={activeTZ}
        highlightEventId={inspectEvent?.event_id}
      />
    </div>
  );
}
