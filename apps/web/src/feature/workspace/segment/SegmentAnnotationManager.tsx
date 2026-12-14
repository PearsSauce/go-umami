import { Button, Card, Chip } from "@heroui/react";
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
  { id: "url_path", label: "页面路径 (url_path)" },
  { id: "referrer_domain", label: "来源域名 (referrer_domain)" },
  { id: "utm_source", label: "UTM 来源 (utm_source)" },
  { id: "browser", label: "浏览器 (browser)" },
  { id: "country", label: "国家地区 (country)" },
  { id: "event_name", label: "事件名 (event_name)" },
] as const;

export interface SegmentAnnotationManagerProps {
  token: string;
  websiteId: string;
  websiteName: string;
  onAnnotationsChanged?: () => Promise<void>;
}

export function SegmentAnnotationManager({
  token,
  websiteId,
  websiteName,
  onAnnotationsChanged,
}: SegmentAnnotationManagerProps) {
  const [segments, setSegments] = useState<SegmentItem[]>([]);
  const [annotations, setAnnotations] = useState<AnnotationItem[]>([]);
  const [kind, setKind] = useState<"segment" | "cohort">("segment");
  const [segName, setSegName] = useState("GitHub 高意向定价页访客");
  const [col, setCol] = useState("url_path");
  const [op, setOp] = useState<"eq" | "neq" | "regex">("eq");
  const [val, setVal] = useState("/pricing");

  const [eventDate, setEventDate] = useState(() => new Date().toISOString().slice(0, 10));
  const [annTitle, setAnnTitle] = useState("单二进制 v2.0 正式上线");
  const [annNote, setAnnNote] = useState("全时区精确 UV 与高级报表全量启用");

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
    if (!segName.trim() || !val.trim()) return;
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
      setNotice(`已保存${kind === "cohort" ? "分群 (Cohort)" : "筛选分段 (Segment)"}「${segName.trim()}」`);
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
    if (!annTitle.trim() || !eventDate.trim()) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await createAnnotation(token, websiteId, {
        event_date: eventDate.trim(),
        title: annTitle.trim(),
        note: annNote.trim(),
      });
      setNotice(`已添加时间线标注「${annTitle.trim()}」（${eventDate}）`);
      await loadAll();
      if (onAnnotationsChanged) {
        await onAnnotationsChanged();
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "新增时间线标注失败");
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
      if (onAnnotationsChanged) {
        await onAnnotationsChanged();
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "删除时间线标注失败");
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex flex-col gap-5">
      <Card className="border border-border">
        <Card.Header>
          <Card.Title className="text-base">分段、分群与时间线标注（workspace.segment）：{websiteName}</Card.Title>
          <Card.Description>
            参数严格受 8 列静态白名单与 RE2 安全正则校验；全四级团队角色可读，仅写角色（含个人所有者）可增删。
          </Card.Description>
        </Card.Header>
      </Card>

      {notice && (
        <div className="rounded-xl border border-success/40 bg-success/10 px-4 py-2.5 text-xs text-foreground">
          {notice}
        </div>
      )}
      {error && (
        <div className="rounded-xl border border-danger/40 bg-danger/10 px-4 py-2.5 text-xs text-danger">{error}</div>
      )}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Card className="border border-border">
          <Card.Header>
            <Card.Title className="text-base">保存的筛选分段 / Cohort（{segments.length}）</Card.Title>
            <Card.Description>POST /v1/workspace/segment/me/:website_id/segments</Card.Description>
          </Card.Header>
          <Card.Content className="flex flex-col gap-3">
            <div className="flex flex-col gap-2 rounded-lg border border-border/70 bg-surface p-3">
              <div className="flex flex-wrap gap-2">
                <Button size="sm" variant={kind === "segment" ? "primary" : "secondary"} onPress={() => setKind("segment")}>
                  筛选分段 (segment)
                </Button>
                <Button size="sm" variant={kind === "cohort" ? "primary" : "secondary"} onPress={() => setKind("cohort")}>
                  访客分群 (cohort)
                </Button>
              </div>
              <input
                aria-label="分段名称"
                value={segName}
                onChange={(e) => setSegName(e.target.value)}
                placeholder="输入分段或分群名称"
                className="rounded-md border border-border bg-background px-2.5 py-1.5 text-xs text-foreground"
              />
              <div className="flex flex-wrap gap-2">
                <select
                  aria-label="筛选列"
                  value={col}
                  onChange={(e) => setCol(e.target.value)}
                  className="rounded-md border border-border bg-background px-2 py-1 text-xs text-foreground"
                >
                  {FILTER_COLUMNS.map((c) => (
                    <option key={c.id} value={c.id}>
                      {c.label}
                    </option>
                  ))}
                </select>
                <select
                  aria-label="比较算子"
                  value={op}
                  onChange={(e) => setOp(e.target.value as "eq" | "neq" | "regex")}
                  className="rounded-md border border-border bg-background px-2 py-1 text-xs text-foreground"
                >
                  <option value="eq">等于 (eq)</option>
                  <option value="neq">不等于 (neq)</option>
                  <option value="regex">RE2 正则 (regex)</option>
                </select>
                <input
                  aria-label="筛选值"
                  value={val}
                  onChange={(e) => setVal(e.target.value)}
                  className="flex-1 rounded-md border border-border bg-background px-2.5 py-1 font-mono text-xs text-foreground"
                />
                <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleCreateSegment()}>
                  保存分段
                </Button>
              </div>
            </div>

            <div className="divide-y divide-border/60 rounded-lg border border-border">
              {segments.map((s) => (
                <div key={s.id} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2.5 text-xs">
                  <div className="flex flex-col gap-1">
                    <div className="flex items-center gap-2">
                      <Chip color={s.kind === "cohort" ? "accent" : "success"} variant="soft" size="sm">
                        <Chip.Label>{s.kind}</Chip.Label>
                      </Chip>
                      <span className="font-medium text-foreground">{s.name}</span>
                    </div>
                    <span className="font-mono text-[11px] text-muted">
                      {s.parameters.filters.map((f) => `${f.column} ${f.op} ${f.value}`).join(" AND ")}
                    </span>
                  </div>
                  <Button size="sm" variant="tertiary" isDisabled={busy} onPress={() => void handleDeleteSegment(s.id)}>
                    删除
                  </Button>
                </div>
              ))}
              {segments.length === 0 && (
                <div className="p-4 text-center text-xs text-muted">当前站点暂无保存的筛选分段或分群。</div>
              )}
            </div>
          </Card.Content>
        </Card>

        <Card className="border border-border">
          <Card.Header>
            <Card.Title className="text-base">时间线事件标注（{annotations.length}）</Card.Title>
            <Card.Description>标注节点将自动同步显示在实时大盘按日时序图对应日期上</Card.Description>
          </Card.Header>
          <Card.Content className="flex flex-col gap-3">
            <div className="flex flex-col gap-2 rounded-lg border border-border/70 bg-surface p-3">
              <div className="flex flex-wrap gap-2">
                <input
                  aria-label="标注日期"
                  type="date"
                  value={eventDate}
                  onChange={(e) => setEventDate(e.target.value)}
                  className="rounded-md border border-border bg-background px-2.5 py-1.5 font-mono text-xs text-foreground"
                />
                <input
                  aria-label="标注标题"
                  value={annTitle}
                  onChange={(e) => setAnnTitle(e.target.value)}
                  placeholder="发布版本 / 投放活动名称"
                  className="flex-1 rounded-md border border-border bg-background px-2.5 py-1.5 text-xs text-foreground"
                />
              </div>
              <div className="flex gap-2">
                <input
                  aria-label="标注说明"
                  value={annNote}
                  onChange={(e) => setAnnNote(e.target.value)}
                  placeholder="补充变更或投放说明（可选）"
                  className="flex-1 rounded-md border border-border bg-background px-2.5 py-1.5 text-xs text-foreground"
                />
                <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleCreateAnnotation()}>
                  添加标注
                </Button>
              </div>
            </div>

            <div className="divide-y divide-border/60 rounded-lg border border-border">
              {annotations.map((a) => (
                <div key={a.id} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2.5 text-xs">
                  <div className="flex flex-col gap-0.5">
                    <div className="flex items-center gap-2">
                      <Chip color="warning" variant="soft" size="sm">
                        <Chip.Label>{a.event_date}</Chip.Label>
                      </Chip>
                      <span className="font-medium text-foreground">{a.title}</span>
                    </div>
                    {a.note && <span className="text-[11px] text-muted">{a.note}</span>}
                  </div>
                  <Button size="sm" variant="tertiary" isDisabled={busy} onPress={() => void handleDeleteAnnotation(a.id)}>
                    删除
                  </Button>
                </div>
              ))}
              {annotations.length === 0 && (
                <div className="p-4 text-center text-xs text-muted">当前站点暂无时间线标注。</div>
              )}
            </div>
          </Card.Content>
        </Card>
      </div>
    </div>
  );
}
