import { Alert, Card, Chip, EmptyState, ListBox, Select, Spinner, Table } from "@heroui/react";
import { useCallback, useEffect, useMemo, useState } from "react";

import { fetchOverviewSessions, type SessionSummaryItem, type WebsiteItem } from "../../../shared/apiClient";
import {
  buildDateWindow,
  DATE_RANGE_OPTIONS,
  type DateRangePreset,
  formatDateTime,
  formatDateWindowLabel,
  formatDurationSeconds,
  formatExactNumber,
} from "../../../shared/dateRange";

export interface SessionsPageProps {
  token: string;
  website: WebsiteItem;
  datePreset: DateRangePreset;
  onDatePresetChange: (preset: DateRangePreset) => void;
  timezone?: string;
}

export function SessionsPage({ token, website, datePreset, onDatePresetChange, timezone }: SessionsPageProps) {
  const [sessions, setSessions] = useState<SessionSummaryItem[]>([]);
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
      const res = await fetchOverviewSessions(token, website.ID, { ...windowBounds, limit: 60 });
      setSessions(res.items);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载会话列表失败");
    } finally {
      setLoading(false);
    }
  }, [token, website.ID, windowBounds]);

  useEffect(() => {
    void load();
  }, [load]);

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">会话</h1>
          <p className="mt-0.5 text-xs text-muted">{website.Name} · 按访问会话聚合入口、出口与浏览深度</p>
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

      {loading && sessions.length === 0 ? (
        <Card>
          <Card.Content>
            <EmptyState className="flex flex-col items-center justify-center gap-2.5 py-14 text-xs text-muted">
              <Spinner size="md" color="accent" aria-label="加载会话记录" />
              <span>正在加载会话记录...</span>
            </EmptyState>
          </Card.Content>
        </Card>
      ) : sessions.length === 0 ? (
        <Card>
          <Card.Content>
            <EmptyState className="py-14 text-center text-xs text-muted">当前时间范围内暂无会话记录</EmptyState>
          </Card.Content>
        </Card>
      ) : (
        <Table>
          <Table.ScrollContainer>
            <Table.Content aria-label="访客会话列表">
              <Table.Header>
                <Table.Column isRowHeader>访客会话</Table.Column>
                <Table.Column>入口页面</Table.Column>
                <Table.Column>出口页面</Table.Column>
                <Table.Column className="text-right">浏览量</Table.Column>
                <Table.Column className="text-right">访问时长</Table.Column>
                <Table.Column className="text-right">开始时间</Table.Column>
              </Table.Header>
              <Table.Body>
                {sessions.map((s) => {
                  const durSec = Math.max(
                    0,
                    Math.round((new Date(s.ended_at).getTime() - new Date(s.started_at).getTime()) / 1000),
                  );
                  return (
                    <Table.Row key={s.visit_id} id={s.visit_id}>
                      <Table.Cell className="font-mono text-xs text-foreground">
                        #{s.session_seq} · {s.visit_id.slice(0, 8)}
                      </Table.Cell>
                      <Table.Cell className="max-w-[220px] truncate text-foreground">{s.entry_path}</Table.Cell>
                      <Table.Cell className="max-w-[220px] truncate text-muted">{s.exit_path}</Table.Cell>
                      <Table.Cell className="text-right font-medium text-foreground tabular-nums">
                        {formatExactNumber(s.pageviews)}
                      </Table.Cell>
                      <Table.Cell className="text-right text-muted tabular-nums">
                        {formatDurationSeconds(durSec)}
                      </Table.Cell>
                      <Table.Cell className="text-right text-xs text-muted tabular-nums">
                        {formatDateTime(s.started_at, activeTZ)}
                      </Table.Cell>
                    </Table.Row>
                  );
                })}
              </Table.Body>
            </Table.Content>
          </Table.ScrollContainer>
        </Table>
      )}
    </div>
  );
}
