import {
  Alert,
  Button,
  Card,
  Chip,
  EmptyState,
  SearchField,
  Table,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
} from "@heroui/react";
import { useCallback, useEffect, useMemo, useState } from "react";

import {
  fetchOverviewSessions,
  type OverviewFilterParams,
  type SessionSummaryItem,
  type WebsiteItem,
} from "../../../shared/apiClient";
import { downloadCsv } from "../../../shared/csvExport";
import {
  buildDateWindow,
  type CustomDateRange,
  type DateRangePreset,
  formatDateTime,
  formatDateWindowLabel,
  formatDurationSeconds,
  formatExactNumber,
} from "../../../shared/dateRange";
import { DateRangeSelector } from "../../../shared/DateRangeSelector";
import { DownloadIcon } from "../../../shared/icons";
import { TableRowsSkeleton } from "../../../shared/PageSkeletons";
import { PaginationBar } from "../../../shared/PaginationBar";
import { formatGeoLocation, SessionJourneyDrawer } from "./SessionJourneyDrawer";

export interface SessionsPageProps {
  token: string;
  website: WebsiteItem;
  datePreset: DateRangePreset;
  onDatePresetChange: (preset: DateRangePreset) => void;
  customDateRange: CustomDateRange | null;
  onCustomDateRangeChange: (range: CustomDateRange) => void;
  timezone?: string;
}

const PAGE_SIZE = 25;

export function SessionsPage({
  token,
  website,
  datePreset,
  onDatePresetChange,
  customDateRange,
  onCustomDateRangeChange,
  timezone,
}: SessionsPageProps) {
  const [sessions, setSessions] = useState<SessionSummaryItem[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [query, setQuery] = useState("");
  const [debouncedQuery, setDebouncedQuery] = useState("");
  const [deviceFilter, setDeviceFilter] = useState<"all" | "desktop" | "mobile" | "tablet">("all");
  const [selectedSession, setSelectedSession] = useState<SessionSummaryItem | null>(null);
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

  // 站点、时间窗或筛选条件变化时回到第 1 页，避免翻页越界。
  useEffect(() => {
    setPage(1);
  }, [website.ID, datePreset, customDateRange, activeTZ, debouncedQuery, deviceFilter]);

  const filters = useMemo<OverviewFilterParams>(
    () => (deviceFilter === "all" ? {} : { device: deviceFilter }),
    [deviceFilter],
  );

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await fetchOverviewSessions(token, website.ID, {
        ...windowBounds,
        limit: PAGE_SIZE,
        offset: (page - 1) * PAGE_SIZE,
        q: debouncedQuery || undefined,
        filters,
      });
      setSessions(res.items);
      setTotal(res.total);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载会话列表失败");
    } finally {
      setLoading(false);
    }
  }, [token, website.ID, windowBounds, page, debouncedQuery, filters]);

  useEffect(() => {
    void load();
  }, [load]);

  const handleExportCsv = () => {
    const rows = sessions.map((s) => {
      const durSec = Math.max(0, Math.round((new Date(s.ended_at).getTime() - new Date(s.started_at).getTime()) / 1000));
      return [
        `#${s.session_seq}`,
        s.visit_id,
        formatGeoLocation(s.country, s.region, s.city),
        [s.browser, s.os, s.device].filter(Boolean).join(" / "),
        s.entry_path,
        s.exit_path,
        s.pageviews,
        s.events,
        durSec,
        formatDateTime(s.started_at, activeTZ),
      ];
    });
    downloadCsv(
      `${website.Name}-sessions-p${page}.csv`,
      ["访客序号", "Visit ID", "地理归属", "客户端环境", "入口页面", "出口页面", "浏览量", "事件数", "停留秒数", "开始时间"],
      rows,
      `已导出当前页 ${rows.length} 条会话记录`,
    );
  };

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">会话</h1>
          <p className="mt-0.5 text-xs text-muted">
            {website.Name} · 按访问会话聚合地理归属、设备环境、浏览深度与行为轨迹
          </p>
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
              isDisabled={sessions.length === 0}
              onPress={handleExportCsv}
              aria-label="导出当前页会话 CSV"
            >
              <DownloadIcon className="h-4 w-4" />
            </Button>
            <Tooltip.Content>
              <p>导出当前页 CSV</p>
            </Tooltip.Content>
          </Tooltip>
        </div>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-3">
        <SearchField
          aria-label="搜索会话路径、城市或浏览器"
          value={query}
          onChange={setQuery}
          variant="secondary"
          className="w-full max-w-sm"
        >
          <SearchField.Group>
            <SearchField.SearchIcon />
            <SearchField.Input placeholder="搜索入口路径、省市、浏览器..." />
            <SearchField.ClearButton />
          </SearchField.Group>
        </SearchField>

        <ToggleButtonGroup
          aria-label="按设备类型筛选会话"
          size="sm"
          selectionMode="single"
          disallowEmptySelection
          selectedKeys={new Set([deviceFilter])}
          onSelectionChange={(keys) => {
            const first = [...keys][0];
            if (first) setDeviceFilter(String(first) as "all" | "desktop" | "mobile" | "tablet");
          }}
        >
          <ToggleButton id="all">全部设备</ToggleButton>
          <ToggleButton id="desktop">桌面</ToggleButton>
          <ToggleButton id="mobile">移动</ToggleButton>
          <ToggleButton id="tablet">平板</ToggleButton>
        </ToggleButtonGroup>
      </div>

      {error && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{error}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      {loading && sessions.length === 0 ? (
        <TableRowsSkeleton rows={7} columns={6} />
      ) : sessions.length === 0 ? (
        <Card>
          <Card.Content>
            <EmptyState className="py-14 text-center text-xs text-muted">当前筛选条件下暂无会话记录</EmptyState>
          </Card.Content>
        </Card>
      ) : (
        <>
          <Table>
            <Table.ScrollContainer>
              <Table.Content aria-label="访客会话列表">
                <Table.Header>
                  <Table.Column isRowHeader className="whitespace-nowrap">访客会话</Table.Column>
                  <Table.Column className="whitespace-nowrap">地理归属</Table.Column>
                  <Table.Column className="whitespace-nowrap">环境</Table.Column>
                  <Table.Column className="whitespace-nowrap">入口 / 出口</Table.Column>
                  <Table.Column className="whitespace-nowrap text-right">浏览 / 事件</Table.Column>
                  <Table.Column className="whitespace-nowrap text-right">访问时长</Table.Column>
                  <Table.Column className="whitespace-nowrap text-right">开始时间</Table.Column>
                  <Table.Column className="whitespace-nowrap text-right">操作</Table.Column>
                </Table.Header>
                <Table.Body>
                  {sessions.map((s) => {
                    const durSec = Math.max(
                      0,
                      Math.round((new Date(s.ended_at).getTime() - new Date(s.started_at).getTime()) / 1000),
                    );
                    const location = formatGeoLocation(s.country, s.region, s.city);
                    const env = [s.browser, s.os, s.device].filter(Boolean).join(" · ") || "—";
                    return (
                      <Table.Row key={s.visit_id} id={s.visit_id}>
                        <Table.Cell className="whitespace-nowrap font-mono text-xs text-foreground">
                          #{s.session_seq} · {s.visit_id.slice(0, 8)}
                        </Table.Cell>
                        <Table.Cell className="max-w-[180px] text-xs text-foreground xl:max-w-[240px]">
                          <span title={location} className="block truncate">
                            {location}
                          </span>
                        </Table.Cell>
                        <Table.Cell className="max-w-[180px] text-xs text-muted xl:max-w-[240px]">
                          <span title={env} className="block truncate">
                            {env}
                          </span>
                        </Table.Cell>
                        <Table.Cell className="max-w-[240px] xl:max-w-[340px]">
                          <div title={s.entry_path} className="truncate font-mono text-xs text-foreground">
                            {s.entry_path}
                          </div>
                          {s.exit_path && s.exit_path !== s.entry_path && (
                            <div title={s.exit_path} className="truncate font-mono text-[11px] text-muted">
                              → {s.exit_path}
                            </div>
                          )}
                        </Table.Cell>
                        <Table.Cell className="text-right text-xs tabular-nums">
                          <span className="font-semibold text-foreground">{formatExactNumber(s.pageviews)}</span>
                          {s.events > 0 && (
                            <span className="ml-1 text-muted">/ {formatExactNumber(s.events)}</span>
                          )}
                        </Table.Cell>
                        <Table.Cell className="text-right text-xs text-muted tabular-nums">
                          {formatDurationSeconds(durSec)}
                        </Table.Cell>
                        <Table.Cell className="text-right text-xs text-muted tabular-nums">
                          {formatDateTime(s.started_at, activeTZ)}
                        </Table.Cell>
                        <Table.Cell className="text-right">
                          <Button size="sm" variant="ghost" onPress={() => setSelectedSession(s)}>
                            轨迹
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
        isOpen={Boolean(selectedSession)}
        onClose={() => setSelectedSession(null)}
        token={token}
        websiteId={website.ID}
        visitId={selectedSession?.visit_id ?? ""}
        sessionSeq={selectedSession?.session_seq}
        startAt={windowBounds.startAt}
        endAt={windowBounds.endAt}
        timezone={activeTZ}
      />
    </div>
  );
}
