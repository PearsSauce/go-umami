import { Button, Chip } from "@heroui/react";
import { useCallback, useEffect, useState } from "react";

import {
  type AnnotationItem,
  createAnnotation,
  createSegment,
  deleteAnnotation,
  deleteSegment,
  listAnnotations,
  listSegments,
  type SegmentItem,
} from "../../../shared/apiClient";

const FILTER_COLUMNS = [
  { id: "url_path", label: "页面路径" },
  { id: "referrer_domain", label: "来源域名" },
  { id: "utm_source", label: "UTM 渠道" },
  { id: "browser", label: "浏览器" },
  { id: "country", label: "国家/地区" },
  { id: "event_name", label: "自定义事件" },
] as const;

export interface SegmentAnnotationManagerProps {
  token: string;
  websiteId: string;
  websiteName: string;
}

export function SegmentAnnotationManager({ token, websiteId, websiteName }: SegmentAnnotationManagerProps) {
  const [segments, setSegments] = useState<SegmentItem[]>([]);
  const [annotations, setAnnotations] = useState<AnnotationItem[]>([]);
  const [kind, setKind] = useState<"segment" | "cohort">("segment");
  const [segName, setSegName] = useState("");
  const [col, setCol] = useState("url_path");
  const [op, setOp] = useState<"eq" | "neq" | "regex">("eq");
  const [val, setVal] = useState("/pricing");

  const [eventDate, setEventDate] = useState(() => new Date().toISOString().slice(0, 10));
  const [annTitle, setAnnTitle] = useState("");
  const [annNote, setAnnNote] = useState("");

  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const loadAll = useCallback(async () => {
    if (!websiteId) return;
    try {
      const [segs, anns] = await Promise.all([listSegments(token, websiteId), listAnnotations(token, websiteId)]);
      setSegments(segs.items);
      setAnnotations(anns.items);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载分段与标注失败");
    }
  }, [token, websiteId]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  const handleCreateSegment = async () => {
    if (!segName.trim() || !val.trim()) {
      setError("请填写分段名称与匹配条件");
      return;
    }
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await createSegment(token, websiteId, {
        kind,
        name: segName.trim(),
        parameters: {
          filters: [{ column: col, op, value: val.trim() }],
          date_range_days: 30,
        },
      });
      setSegName("");
      setNotice("已保存分段规则。");
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存分段失败");
    } finally {
      setBusy(false);
    }
  };

  const handleDeleteSegment = async (id: string) => {
    setBusy(true);
    setError(null);
    try {
      await deleteSegment(token, websiteId, id);
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "删除分段失败");
    } finally {
      setBusy(false);
    }
  };

  const handleCreateAnnotation = async () => {
    if (!annTitle.trim() || !eventDate.trim()) {
      setError("请填写标注日期与标题");
      return;
    }
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await createAnnotation(token, websiteId, {
        event_date: eventDate.trim(),
        title: annTitle.trim(),
        note: annNote.trim(),
      });
      setAnnTitle("");
      setAnnNote("");
      setNotice("已添加时间线标注，将在概览趋势图对应日期展示。");
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "新增标注失败");
    } finally {
      setBusy(false);
    }
  };

  const handleDeleteAnnotation = async (id: string) => {
    setBusy(true);
    setError(null);
    try {
      await deleteAnnotation(token, websiteId, id);
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "删除标注失败");
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex flex-col gap-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-foreground">分段与标注</h1>
        <p className="mt-0.5 text-xs text-muted">{websiteName} · 管理可复用的访客筛选条件与趋势图里程碑标注</p>
      </div>

      {notice && (
        <div className="rounded-xl border border-accent/35 bg-accent/10 px-4 py-2.5 text-xs text-foreground">
          {notice}
        </div>
      )}
      {error && (
        <div className="rounded-xl border border-danger/35 bg-danger/10 px-4 py-2.5 text-xs text-danger">{error}</div>
      )}

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
        {/* 分段 / 分群 */}
        <section className="umami-card flex flex-col gap-4 p-5">
          <div className="flex items-center justify-between">
            <h2 className="text-sm font-semibold text-foreground">分段与分群（{segments.length}）</h2>
            <div className="flex items-center gap-1.5">
              <Button size="sm" variant={kind === "segment" ? "primary" : "secondary"} onPress={() => setKind("segment")}>
                筛选分段
              </Button>
              <Button size="sm" variant={kind === "cohort" ? "primary" : "secondary"} onPress={() => setKind("cohort")}>
                访客分群
              </Button>
            </div>
          </div>

          <div className="flex flex-col gap-2.5 rounded-lg border border-border bg-surface-secondary/60 p-3.5">
            <input
              aria-label="分段名称"
              value={segName}
              onChange={(e) => setSegName(e.target.value)}
              placeholder="例如：高意向定价页访客"
              className="umami-input w-full"
            />
            <div className="flex flex-wrap items-center gap-2">
              <select
                aria-label="筛选字段"
                value={col}
                onChange={(e) => setCol(e.target.value)}
                className="umami-select"
              >
                {FILTER_COLUMNS.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.label}
                  </option>
                ))}
              </select>
              <select
                aria-label="匹配操作符"
                value={op}
                onChange={(e) => setOp(e.target.value as "eq" | "neq" | "regex")}
                className="umami-select"
              >
                <option value="eq">等于</option>
                <option value="neq">不等于</option>
                <option value="regex">正则匹配</option>
              </select>
              <input
                aria-label="匹配值"
                value={val}
                onChange={(e) => setVal(e.target.value)}
                placeholder="/pricing"
                className="umami-input min-w-0 flex-1 font-mono text-xs"
              />
              <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleCreateSegment()}>
                保存
              </Button>
            </div>
          </div>

          <div className="divide-y divide-border/70 rounded-lg border border-border">
            {segments.map((s) => (
              <div key={s.id} className="flex items-center justify-between gap-3 px-4 py-3 text-xs">
                <div className="min-w-0">
                  <div className="flex items-center gap-2">
                    <Chip color={s.kind === "cohort" ? "accent" : "default"} variant="soft" size="sm">
                      <Chip.Label>{s.kind === "cohort" ? "分群" : "分段"}</Chip.Label>
                    </Chip>
                    <span className="truncate font-medium text-foreground">{s.name}</span>
                  </div>
                  <div className="mt-1 truncate font-mono text-[11px] text-muted">
                    {s.parameters.filters.map((f) => `${f.column} ${f.op} ${f.value}`).join(" AND ")}
                  </div>
                </div>
                <Button size="sm" variant="tertiary" isDisabled={busy} onPress={() => void handleDeleteSegment(s.id)}>
                  删除
                </Button>
              </div>
            ))}
            {segments.length === 0 && (
              <div className="py-10 text-center text-xs text-muted">暂无保存的分段或分群</div>
            )}
          </div>
        </section>

        {/* 时间线标注 */}
        <section className="umami-card flex flex-col gap-4 p-5">
          <div>
            <h2 className="text-sm font-semibold text-foreground">时间线标注（{annotations.length}）</h2>
            <p className="mt-0.5 text-xs text-muted">记录版本发布、营销活动等关键日期，同步标记在趋势图上</p>
          </div>

          <div className="flex flex-col gap-2.5 rounded-lg border border-border bg-surface-secondary/60 p-3.5">
            <div className="flex flex-wrap gap-2">
              <input
                aria-label="标注日期"
                type="date"
                value={eventDate}
                onChange={(e) => setEventDate(e.target.value)}
                className="umami-input font-mono text-xs"
              />
              <input
                aria-label="标注标题"
                value={annTitle}
                onChange={(e) => setAnnTitle(e.target.value)}
                placeholder="例如：v3.5 官网改版上线"
                className="umami-input min-w-0 flex-1"
              />
            </div>
            <div className="flex gap-2">
              <input
                aria-label="补充说明"
                value={annNote}
                onChange={(e) => setAnnNote(e.target.value)}
                placeholder="补充说明（可选）"
                className="umami-input min-w-0 flex-1"
              />
              <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleCreateAnnotation()}>
                添加标注
              </Button>
            </div>
          </div>

          <div className="divide-y divide-border/70 rounded-lg border border-border">
            {annotations.map((a) => (
              <div key={a.id} className="flex items-center justify-between gap-3 px-4 py-3 text-xs">
                <div className="min-w-0">
                  <div className="flex items-center gap-2">
                    <span className="rounded bg-amber-500/15 px-1.5 py-0.5 font-mono text-[11px] font-medium text-amber-600 dark:text-amber-400">
                      {a.event_date}
                    </span>
                    <span className="truncate font-medium text-foreground">{a.title}</span>
                  </div>
                  {a.note && <div className="mt-1 truncate text-muted">{a.note}</div>}
                </div>
                <Button size="sm" variant="tertiary" isDisabled={busy} onPress={() => void handleDeleteAnnotation(a.id)}>
                  删除
                </Button>
              </div>
            ))}
            {annotations.length === 0 && (
              <div className="py-10 text-center text-xs text-muted">暂无时间线标注</div>
            )}
          </div>
        </section>
      </div>
    </div>
  );
}
