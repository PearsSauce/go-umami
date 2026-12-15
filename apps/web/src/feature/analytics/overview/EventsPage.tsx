import {
  Alert,
  Card,
  Chip,
  EmptyState,
  ListBox,
  ProgressBar,
  Select,
  Spinner,
  Table,
} from "@heroui/react";
import { useCallback, useEffect, useMemo, useState } from "react";

import {
  type EventDetailItem,
  fetchOverviewEvents,
  fetchOverviewMetrics,
  type MetricItem,
  type WebsiteItem,
} from "../../../shared/apiClient";
import {
  buildDateWindow,
  DATE_RANGE_OPTIONS,
  type DateRangePreset,
  formatDateTime,
  formatDateWindowLabel,
  formatExactNumber,
} from "../../../shared/dateRange";

export interface EventsPageProps {
  token: string;
  website: WebsiteItem;
  datePreset: DateRangePreset;
  onDatePresetChange: (preset: DateRangePreset) => void;
  timezone?: string;
}

export function EventsPage({ token, website, datePreset, onDatePresetChange, timezone }: EventsPageProps) {
  const [events, setEvents] = useState<EventDetailItem[]>([]);
  const [topEvents, setTopEvents] = useState<MetricItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const activeTZ = timezone || website.ReportTimezone || "Asia/Shanghai";
  const windowBounds = useMemo(() => buildDateWindow(datePreset, activeTZ), [datePreset, activeTZ]);
  const windowLabel = useMemo(
    () => formatDateWindowLabel(datePreset, windowBounds.startAt, windowBounds.endAt, activeTZ),
    [datePreset, windowBounds.startAt, windowBounds.endAt, activeTZ],
  );

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const [evs, met] = await Promise.all([
        fetchOverviewEvents(token, website.ID, { ...windowBounds, limit: 60 }),
        fetchOverviewMetrics(token, website.ID, { ...windowBounds, dimension: "event_name", limit: 12 }),
      ]);
      setEvents(evs.items);
      setTopEvents(met.items.filter((m) => m.value.trim() !== ""));
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载事件明细失败");
    } finally {
      setLoading(false);
    }
  }, [token, website.ID, windowBounds]);

  useEffect(() => {
    void load();
  }, [load]);

  const maxEventCount = Math.max(1, ...topEvents.map((e) => e.pageviews));

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">事件</h1>
          <p className="mt-0.5 text-xs text-muted">{website.Name} · 页面访问与自定义埋点事件流水</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Chip size="sm" variant="soft" color="default" className="hidden sm:inline-flex">
            <Chip.Label className="font-mono text-[11px] tabular-nums">{windowLabel}</Chip.Label>
          </Chip>
          <Select
            aria-label="选择统计时间范围"
            variant="secondary"
            value={datePreset}
            onChange={(k) => k != null && onDatePresetChange(String(k) as DateRangePreset)}
            className="w-36"
          >
            <Select.Trigger>
              <Select.Value />
              <Select.Indicator />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                {DATE_RANGE_OPTIONS.map((opt) => (
                  <ListBox.Item key={opt.id} id={opt.id} textValue={opt.label}>
                    {opt.label}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
              </ListBox>
            </Select.Popover>
          </Select>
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
          <Card.Header className="flex flex-row items-center justify-between">
            <Card.Title className="text-sm">自定义事件排行</Card.Title>
            <span className="text-xs text-muted">触发次数 / 访客</span>
          </Card.Header>
          <Card.Content className="flex flex-col gap-3">
            {topEvents.map((item) => (
              <div key={item.value} className="flex flex-col gap-1.5 text-[13px]">
                <div className="flex items-center justify-between gap-3">
                  <span className="font-mono text-xs font-medium text-foreground">{item.value}</span>
                  <span className="text-xs text-muted tabular-nums">
                    <strong className="text-foreground">{formatExactNumber(item.pageviews)}</strong> 次 ·{" "}
                    {formatExactNumber(item.visitors)} 访客
                  </span>
                </div>
                <ProgressBar
                  aria-label={`${item.value} 触发占比`}
                  value={Math.max(4, Math.round((item.pageviews / maxEventCount) * 100))}
                  color="accent"
                  size="sm"
                >
                  <ProgressBar.Track className="h-1.5">
                    <ProgressBar.Fill />
                  </ProgressBar.Track>
                </ProgressBar>
              </div>
            ))}
          </Card.Content>
        </Card>
      )}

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
            <EmptyState className="py-14 text-center text-xs text-muted">当前时间范围内暂无事件记录</EmptyState>
          </Card.Content>
        </Card>
      ) : (
        <Table>
          <Table.ScrollContainer>
            <Table.Content aria-label="事件明细流水">
              <Table.Header>
                <Table.Column>类型</Table.Column>
                <Table.Column isRowHeader>路径 / 事件名称</Table.Column>
                <Table.Column>来源</Table.Column>
                <Table.Column>环境</Table.Column>
                <Table.Column className="text-right">时间</Table.Column>
              </Table.Header>
              <Table.Body>
                {events.map((ev) => (
                  <Table.Row key={ev.event_id} id={ev.event_id}>
                    <Table.Cell>
                      <Chip color={ev.event_type === 2 ? "accent" : "default"} variant="soft" size="sm">
                        <Chip.Label>{ev.event_type === 2 ? "事件" : "浏览"}</Chip.Label>
                      </Chip>
                    </Table.Cell>
                    <Table.Cell>
                      <div className="font-medium text-foreground">{ev.event_name || ev.url_path}</div>
                      {ev.event_name && <div className="text-xs text-muted">{ev.url_path}</div>}
                    </Table.Cell>
                    <Table.Cell className="text-xs text-muted">{ev.referrer_domain || "(直接访问)"}</Table.Cell>
                    <Table.Cell className="text-xs text-muted">
                      {[ev.browser, ev.os, ev.device].filter(Boolean).join(" · ") || "—"}
                    </Table.Cell>
                    <Table.Cell className="text-right text-xs text-muted tabular-nums">
                      {formatDateTime(ev.created_at, activeTZ)}
                    </Table.Cell>
                  </Table.Row>
                ))}
              </Table.Body>
            </Table.Content>
          </Table.ScrollContainer>
        </Table>
      )}
    </div>
  );
}
