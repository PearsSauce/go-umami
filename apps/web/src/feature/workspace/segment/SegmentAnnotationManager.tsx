import { Timeline } from "@heroui-pro/react/timeline";
import {
  Alert,
  Button,
  Calendar,
  Card,
  Chip,
  DateField,
  DatePicker,
  EmptyState,
  Input,
  ListBox,
  Select,
  Spinner,
  Surface,
  Table,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  toast,
} from "@heroui/react";
import { type CalendarDate, parseDate } from "@internationalized/date";
import { useCallback, useEffect, useMemo, useState } from "react";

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
import { ConfirmDialog } from "../../../shared/ConfirmDialog";

const FILTER_COLUMNS = [
  { id: "url_path", label: "页面路径" },
  { id: "referrer_domain", label: "来源域名" },
  { id: "utm_source", label: "UTM 渠道" },
  { id: "browser", label: "浏览器" },
  { id: "country", label: "国家/地区" },
  { id: "region", label: "省/州" },
  { id: "city", label: "城市" },
  { id: "event_name", label: "自定义事件" },
] as const;

const safeParseAnnotationDate = (ymd: string): CalendarDate | null => {
  if (!ymd) return null;
  try {
    return parseDate(ymd);
  } catch {
    return null;
  }
};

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
  const [error, setError] = useState<string | null>(null);
  const [deletingSegment, setDeletingSegment] = useState<SegmentItem | null>(null);
  const [deletingAnnotation, setDeletingAnnotation] = useState<AnnotationItem | null>(null);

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
    try {
      const savedName = segName.trim();
      await createSegment(token, websiteId, {
        kind,
        name: savedName,
        parameters: {
          filters: [{ column: col, op, value: val.trim() }],
          date_range_days: 30,
        },
      });
      setSegName("");
      toast.success(`已保存${kind === "cohort" ? "分群" : "分段"}「${savedName}」`);
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存分段失败");
    } finally {
      setBusy(false);
    }
  };

  const confirmDeleteSegment = async () => {
    if (!deletingSegment) return;
    const target = deletingSegment;
    setBusy(true);
    setError(null);
    try {
      await deleteSegment(token, websiteId, target.id);
      setDeletingSegment(null);
      toast.success(`已删除${target.kind === "cohort" ? "分群" : "分段"}「${target.name}」`);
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
    try {
      const title = annTitle.trim();
      await createAnnotation(token, websiteId, {
        event_date: eventDate.trim(),
        title,
        note: annNote.trim(),
      });
      setAnnTitle("");
      setAnnNote("");
      toast.success(`已添加时间线标注「${title}」`, {
        description: "将在概览趋势图对应日期展示。",
      });
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "新增标注失败");
    } finally {
      setBusy(false);
    }
  };

  const confirmDeleteAnnotation = async () => {
    if (!deletingAnnotation) return;
    const target = deletingAnnotation;
    setBusy(true);
    setError(null);
    try {
      await deleteAnnotation(token, websiteId, target.id);
      setDeletingAnnotation(null);
      toast.success(`已删除时间线标注「${target.title}」`);
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "删除标注失败");
    } finally {
      setBusy(false);
    }
  };

  const parsedEventDate = useMemo(() => safeParseAnnotationDate(eventDate), [eventDate]);

  return (
    <div className="flex flex-col gap-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-foreground">分段与标注</h1>
        <p className="mt-0.5 text-xs text-muted">{websiteName} · 管理可复用的访客筛选条件与趋势图里程碑标注</p>
      </div>

      {error && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{error}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
        <Card>
          <Card.Header className="flex flex-row items-center justify-between gap-2">
            <Card.Title className="text-sm">分段与分群（{segments.length}）</Card.Title>
            <ToggleButtonGroup
              size="sm"
              selectionMode="single"
              disallowEmptySelection
              selectedKeys={new Set([kind])}
              onSelectionChange={(keys) => {
                const first = [...keys][0];
                if (first) setKind(String(first) as "segment" | "cohort");
              }}
            >
              <ToggleButton id="segment">筛选分段</ToggleButton>
              <ToggleButton id="cohort">访客分群</ToggleButton>
            </ToggleButtonGroup>
          </Card.Header>

          <Card.Content className="flex flex-col gap-4">
            <Surface variant="secondary" className="flex flex-col gap-3 rounded-xl p-3.5">
              <TextField aria-label="分段名称" fullWidth variant="primary" value={segName} onChange={setSegName}>
                <Input placeholder="例如：高意向定价页访客" />
              </TextField>

              <div className="flex flex-wrap items-center gap-2">
                <Select
                  aria-label="筛选字段"
                  variant="primary"
                  value={col}
                  onChange={(k) => k != null && setCol(String(k))}
                  className="w-32"
                >
                  <Select.Trigger>
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      {FILTER_COLUMNS.map((c) => (
                        <ListBox.Item key={c.id} id={c.id} textValue={c.label}>
                          {c.label}
                          <ListBox.ItemIndicator />
                        </ListBox.Item>
                      ))}
                    </ListBox>
                  </Select.Popover>
                </Select>

                <Select
                  aria-label="匹配操作符"
                  variant="primary"
                  value={op}
                  onChange={(k) => k != null && setOp(String(k) as "eq" | "neq" | "regex")}
                  className="w-28"
                >
                  <Select.Trigger>
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      <ListBox.Item id="eq" textValue="等于">
                        等于
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                      <ListBox.Item id="neq" textValue="不等于">
                        不等于
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                      <ListBox.Item id="regex" textValue="正则匹配">
                        正则匹配
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                    </ListBox>
                  </Select.Popover>
                </Select>

                <TextField aria-label="匹配值" variant="primary" value={val} onChange={setVal} className="min-w-0 flex-1">
                  <Input placeholder="/pricing" className="font-mono text-xs" />
                </TextField>

                <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleCreateSegment()}>
                  {busy && <Spinner size="sm" color="current" />}
                  <span>保存</span>
                </Button>
              </div>
            </Surface>

            {segments.length === 0 ? (
              <Surface variant="secondary" className="rounded-xl">
                <EmptyState className="py-10 text-center text-xs text-muted">暂无保存的分段或分群</EmptyState>
              </Surface>
            ) : (
              <Table variant="secondary">
                <Table.ScrollContainer>
                  <Table.Content aria-label="已保存的分段与分群列表">
                    <Table.Header>
                      <Table.Column isRowHeader>名称与规则</Table.Column>
                      <Table.Column className="whitespace-nowrap">类型</Table.Column>
                      <Table.Column className="whitespace-nowrap text-right">操作</Table.Column>
                    </Table.Header>
                    <Table.Body>
                      {segments.map((s) => (
                        <Table.Row key={s.id} id={s.id}>
                          <Table.Cell className="max-w-[280px]">
                            <div className="truncate text-xs font-medium text-foreground">{s.name}</div>
                            <div className="mt-0.5 truncate font-mono text-[11px] text-muted">
                              {s.parameters.filters.map((f) => `${f.column} ${f.op} ${f.value}`).join(" AND ")}
                            </div>
                          </Table.Cell>
                          <Table.Cell className="whitespace-nowrap">
                            <Chip color={s.kind === "cohort" ? "accent" : "default"} variant="soft" size="sm">
                              <Chip.Label>{s.kind === "cohort" ? "分群" : "分段"}</Chip.Label>
                            </Chip>
                          </Table.Cell>
                          <Table.Cell className="whitespace-nowrap text-right">
                            <Button
                              size="sm"
                              variant="danger-soft"
                              isDisabled={busy}
                              onPress={() => setDeletingSegment(s)}
                            >
                              删除
                            </Button>
                          </Table.Cell>
                        </Table.Row>
                      ))}
                    </Table.Body>
                  </Table.Content>
                </Table.ScrollContainer>
              </Table>
            )}
          </Card.Content>
        </Card>

        <Card>
          <Card.Header>
            <Card.Title className="text-sm">时间线标注（{annotations.length}）</Card.Title>
            <Card.Description>记录版本发布、营销活动等关键日期，同步标记在趋势图上</Card.Description>
          </Card.Header>
          <Card.Content className="flex flex-col gap-4">
            <Surface variant="secondary" className="flex flex-col gap-3 rounded-xl p-3.5">
              <div className="flex flex-wrap gap-2">
                <DatePicker
                  aria-label="标注日期"
                  value={parsedEventDate}
                  onChange={(val) => {
                    if (val) setEventDate(val.toString());
                  }}
                  className="w-44"
                >
                  <DateField.Group variant="primary" fullWidth>
                    <DateField.Input className="font-mono text-xs">
                      {(segment) => <DateField.Segment segment={segment} />}
                    </DateField.Input>
                    <DateField.Suffix>
                      <DatePicker.Trigger>
                        <DatePicker.TriggerIndicator />
                      </DatePicker.Trigger>
                    </DateField.Suffix>
                  </DateField.Group>
                  <DatePicker.Popover>
                    <Calendar aria-label="选择标注日期">
                      <Calendar.Header>
                        <Calendar.NavButton slot="previous" />
                        <Calendar.Heading />
                        <Calendar.NavButton slot="next" />
                      </Calendar.Header>
                      <Calendar.Grid>
                        <Calendar.GridHeader>
                          {(day) => <Calendar.HeaderCell>{day}</Calendar.HeaderCell>}
                        </Calendar.GridHeader>
                        <Calendar.GridBody>
                          {(date) => <Calendar.Cell date={date} />}
                        </Calendar.GridBody>
                      </Calendar.Grid>
                    </Calendar>
                  </DatePicker.Popover>
                </DatePicker>
                <TextField
                  aria-label="标注标题"
                  variant="primary"
                  value={annTitle}
                  onChange={setAnnTitle}
                  className="min-w-0 flex-1"
                >
                  <Input placeholder="例如：v3.5 官网改版上线" />
                </TextField>
              </div>
              <div className="flex gap-2">
                <TextField
                  aria-label="补充说明"
                  variant="primary"
                  value={annNote}
                  onChange={setAnnNote}
                  className="min-w-0 flex-1"
                >
                  <Input placeholder="补充说明（可选）" />
                </TextField>
                <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleCreateAnnotation()}>
                  {busy && <Spinner size="sm" color="current" />}
                  <span>添加标注</span>
                </Button>
              </div>
            </Surface>

            <Surface variant="default" className="rounded-xl p-4 ring-1 ring-border/70">
              {annotations.length > 0 ? (
                <Timeline size="sm" density="comfortable" aria-label="版本与活动里程碑时间线">
                  {annotations.map((a, idx) => (
                    <Timeline.Item key={a.id} status={idx === 0 ? "current" : "warning"}>
                      <Timeline.Marker>
                        <span className="h-1.5 w-1.5 rounded-full bg-current" />
                      </Timeline.Marker>
                      <Timeline.Content>
                        <div className="flex items-start justify-between gap-3 text-xs">
                          <div className="min-w-0">
                            <div className="flex flex-wrap items-center gap-2">
                              <Chip size="sm" variant="soft" color="warning">
                                <Chip.Label className="font-mono tabular-nums">{a.event_date}</Chip.Label>
                              </Chip>
                              <span className="truncate font-medium text-foreground">{a.title}</span>
                            </div>
                            {a.note && <div className="mt-1.5 text-muted">{a.note}</div>}
                          </div>
                          <Button
                            size="sm"
                            variant="danger-soft"
                            isDisabled={busy}
                            onPress={() => setDeletingAnnotation(a)}
                          >
                            删除
                          </Button>
                        </div>
                      </Timeline.Content>
                    </Timeline.Item>
                  ))}
                </Timeline>
              ) : (
                <EmptyState className="py-8 text-center text-xs text-muted">暂无时间线标注</EmptyState>
              )}
            </Surface>
          </Card.Content>
        </Card>
      </div>

      <ConfirmDialog
        isOpen={Boolean(deletingSegment)}
        title="确认删除分段规则"
        description={
          deletingSegment
            ? `确定要删除${deletingSegment.kind === "cohort" ? "分群" : "分段"}「${deletingSegment.name}」吗？此操作不可撤销。`
            : ""
        }
        confirmLabel="确认删除"
        isPending={busy}
        onConfirm={confirmDeleteSegment}
        onClose={() => setDeletingSegment(null)}
      />

      <ConfirmDialog
        isOpen={Boolean(deletingAnnotation)}
        title="确认删除时间线标注"
        description={
          deletingAnnotation
            ? `确定要删除 ${deletingAnnotation.event_date} 的时间线标注「${deletingAnnotation.title}」吗？`
            : ""
        }
        confirmLabel="确认删除"
        isPending={busy}
        onConfirm={confirmDeleteAnnotation}
        onClose={() => setDeletingAnnotation(null)}
      />
    </div>
  );
}
