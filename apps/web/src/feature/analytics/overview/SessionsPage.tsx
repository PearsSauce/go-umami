import { useCallback, useEffect, useMemo, useState } from "react";

import { fetchOverviewSessions, type SessionSummaryItem, type WebsiteItem } from "../../../shared/apiClient";
import {
  buildDateWindow,
  DATE_RANGE_OPTIONS,
  type DateRangePreset,
  formatDurationSeconds,
} from "../../../shared/dateRange";

export interface SessionsPageProps {
  token: string;
  website: WebsiteItem;
  datePreset: DateRangePreset;
  onDatePresetChange: (preset: DateRangePreset) => void;
}

export function SessionsPage({ token, website, datePreset, onDatePresetChange }: SessionsPageProps) {
  const [sessions, setSessions] = useState<SessionSummaryItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const windowBounds = useMemo(() => buildDateWindow(datePreset), [datePreset]);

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
        <select
          aria-label="选择统计时间范围"
          value={datePreset}
          onChange={(e) => onDatePresetChange(e.target.value as DateRangePreset)}
          className="umami-select"
        >
          {DATE_RANGE_OPTIONS.map((opt) => (
            <option key={opt.id} value={opt.id}>
              {opt.label}
            </option>
          ))}
        </select>
      </div>

      {error && (
        <div className="rounded-xl border border-danger/30 bg-danger/10 px-4 py-3 text-xs text-danger">{error}</div>
      )}

      <div className="umami-card overflow-hidden">
        <div className="overflow-x-auto">
          <table className="w-full border-collapse text-left text-[13px]">
            <thead>
              <tr className="border-b border-border text-xs text-muted">
                <th className="px-5 py-3.5 font-medium">访客会话</th>
                <th className="px-5 py-3.5 font-medium">入口页面</th>
                <th className="px-5 py-3.5 font-medium">出口页面</th>
                <th className="px-5 py-3.5 text-right font-medium">浏览量</th>
                <th className="px-5 py-3.5 text-right font-medium">访问时长</th>
                <th className="px-5 py-3.5 text-right font-medium">开始时间</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border/70">
              {sessions.map((s) => {
                const durSec = Math.max(
                  0,
                  Math.round((new Date(s.ended_at).getTime() - new Date(s.started_at).getTime()) / 1000),
                );
                return (
                  <tr key={s.visit_id} className="hover:bg-surface-secondary/60">
                    <td className="px-5 py-3.5 font-mono text-xs text-foreground">
                      #{s.session_seq} · {s.visit_id.slice(0, 8)}
                    </td>
                    <td className="max-w-[220px] truncate px-5 py-3.5 text-foreground">{s.entry_path}</td>
                    <td className="max-w-[220px] truncate px-5 py-3.5 text-muted">{s.exit_path}</td>
                    <td className="px-5 py-3.5 text-right font-medium text-foreground tabular-nums">{s.pageviews}</td>
                    <td className="px-5 py-3.5 text-right text-muted tabular-nums">{formatDurationSeconds(durSec)}</td>
                    <td className="px-5 py-3.5 text-right text-xs text-muted tabular-nums">
                      {new Date(s.started_at).toLocaleString()}
                    </td>
                  </tr>
                );
              })}
              {!loading && sessions.length === 0 && (
                <tr>
                  <td colSpan={6} className="py-14 text-center text-xs text-muted">
                    当前时间范围内暂无会话记录
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  );
}
