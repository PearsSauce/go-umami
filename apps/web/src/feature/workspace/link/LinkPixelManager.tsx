import { CodeBlock } from "@heroui-pro/react/code-block";
import {
  Alert,
  Button,
  Card,
  Chip,
  EmptyState,
  Form,
  Input,
  Label,
  Link,
  ListBox,
  Modal,
  ScrollShadow,
  Select,
  Separator,
  Spinner,
  Surface,
  Table,
  TextField,
  toast,
} from "@heroui/react";
import { type FormEvent, useCallback, useEffect, useMemo, useState } from "react";
import { encode } from "uqr";

import {
  createWorkspaceLink,
  deleteWorkspaceLink,
  listWorkspaceLinkHits,
  listWorkspaceLinks,
  updateWorkspaceLink,
  type WebsiteItem,
  type WorkspaceLinkHitItem,
  type WorkspaceLinkItem,
} from "../../../shared/apiClient";
import { copyToClipboard } from "../../../shared/clipboard";
import { ConfirmDialog } from "../../../shared/ConfirmDialog";
import { formatExactNumber, formatShortDateTime } from "../../../shared/dateRange";
import { CopyIcon, PlusIcon, QrCodeIcon } from "../../../shared/icons";
import { SplitPanelSkeleton } from "../../../shared/PageSkeletons";
import { ShortLinkQrModal } from "./ShortLinkQrModal";

export interface LinkPixelManagerProps {
  token: string;
  mode: "link" | "pixel";
  websites: WebsiteItem[];
  selectedWebsiteId: string;
  onSelectWebsite: (websiteId: string) => void;
}

function buildCompactQrPreview(url: string): { size: number; path: string } | null {
  if (!url) return null;
  const encoded = encode(url, { ecc: "M", border: 2 });
  const parts: string[] = [];
  for (let y = 0; y < encoded.data.length; y++) {
    const row = encoded.data[y];
    for (let x = 0; x < row.length; x++) {
      if (row[x]) parts.push(`M${x},${y}h1v1h-1z`);
    }
  }
  return { size: encoded.size, path: parts.join("") };
}

export function LinkPixelManager({
  token,
  mode,
  websites,
  selectedWebsiteId,
  onSelectWebsite,
}: LinkPixelManagerProps) {
  const [items, setItems] = useState<WorkspaceLinkItem[]>([]);
  const [selectedId, setSelectedId] = useState<string>("");
  const [hits, setHits] = useState<WorkspaceLinkHitItem[]>([]);
  const [createOpen, setCreateOpen] = useState(false);

  const [name, setName] = useState("");
  const [slug, setSlug] = useState("");
  const [targetUrl, setTargetUrl] = useState("https://");
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [qrItem, setQrItem] = useState<WorkspaceLinkItem | null>(null);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [deletingItem, setDeletingItem] = useState<WorkspaceLinkItem | null>(null);

  const isLink = mode === "link";
  const prefix = isLink ? "/q/" : "/p/";
  const origin = window.location.origin;

  const loadItems = useCallback(async () => {
    if (!selectedWebsiteId) {
      setItems([]);
      return;
    }
    setLoading(true);
    try {
      const res = await listWorkspaceLinks(token, selectedWebsiteId, mode);
      setItems(res.items);
      setSelectedId((prev) => {
        if (prev && res.items.some((x) => x.id === prev)) return prev;
        return res.items[0]?.id ?? "";
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载列表失败");
    } finally {
      setLoading(false);
    }
  }, [token, selectedWebsiteId, mode]);

  const loadHits = useCallback(
    async (linkId: string) => {
      if (!selectedWebsiteId || !linkId) {
        setHits([]);
        return;
      }
      try {
        const res = await listWorkspaceLinkHits(token, selectedWebsiteId, linkId);
        setHits(res.items);
      } catch (err) {
        setError(err instanceof Error ? err.message : "加载访问记录失败");
      }
    },
    [token, selectedWebsiteId],
  );

  useEffect(() => {
    void loadItems();
  }, [loadItems]);

  useEffect(() => {
    if (selectedId) {
      void loadHits(selectedId);
    } else {
      setHits([]);
    }
  }, [selectedId, loadHits]);

  const handleCreate = async (e: FormEvent) => {
    e.preventDefault();
    if (!selectedWebsiteId || !name.trim()) return;
    setBusy(true);
    setError(null);
    try {
      const created = await createWorkspaceLink(token, selectedWebsiteId, {
        kind: mode,
        name: name.trim(),
        slug: slug.trim() || undefined,
        target_url: isLink ? targetUrl.trim() : undefined,
      });
      setItems((prev) => [created, ...prev]);
      setSelectedId(created.id);
      setName("");
      setSlug("");
      setTargetUrl("https://");
      setCreateOpen(false);
      toast.success(isLink ? `已创建短链 ${prefix}${created.slug}` : `已创建追踪像素 ${prefix}${created.slug}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "创建失败");
    } finally {
      setBusy(false);
    }
  };

  const handleToggle = async (item: WorkspaceLinkItem) => {
    setBusy(true);
    setError(null);
    try {
      const updated = await updateWorkspaceLink(token, selectedWebsiteId, item.id, { enabled: !item.enabled });
      setItems((prev) => prev.map((x) => (x.id === updated.id ? updated : x)));
      toast.success(`已${updated.enabled ? "启用" : "停用"}「${updated.name}」`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "更新状态失败");
    } finally {
      setBusy(false);
    }
  };

  const confirmDelete = async () => {
    if (!deletingItem) return;
    const target = deletingItem;
    setBusy(true);
    setError(null);
    try {
      await deleteWorkspaceLink(token, selectedWebsiteId, target.id);
      setItems((prev) => prev.filter((x) => x.id !== target.id));
      if (selectedId === target.id) setSelectedId("");
      setDeletingItem(null);
      toast.success(`已删除${isLink ? "短链" : "追踪像素"}「${target.name}」`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "删除失败");
    } finally {
      setBusy(false);
    }
  };

  const handleCopy = async (item: WorkspaceLinkItem) => {
    const fullUrl = `${origin}${prefix}${item.slug}`;
    const value = isLink ? fullUrl : `<img src="${fullUrl}" width="1" height="1" alt="" />`;
    const ok = await copyToClipboard(value, isLink ? "短链地址已复制" : "像素嵌入代码已复制");
    if (ok) {
      setCopiedId(item.id);
      window.setTimeout(() => setCopiedId(null), 1800);
    }
  };

  const selectedItem = items.find((i) => i.id === selectedId) ?? null;
  const selectedFullUrl = selectedItem ? `${origin}${prefix}${selectedItem.slug}` : "";
  const selectedQrPreview = useMemo(
    () => (isLink && selectedFullUrl ? buildCompactQrPreview(selectedFullUrl) : null),
    [isLink, selectedFullUrl],
  );
  const selectedPixelSnippet = useMemo(
    () => (!isLink && selectedFullUrl ? `<img src="${selectedFullUrl}" width="1" height="1" alt="" />` : ""),
    [isLink, selectedFullUrl],
  );

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-foreground">{isLink ? "短链" : "像素"}</h1>
          <p className="mt-0.5 text-xs text-muted">
            {isLink ? "创建可追踪点击与来源的自定义短链接，并支持二维码下载" : "创建无需脚本即可嵌入邮件或外站的 1×1 透明追踪像素"}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2.5">
          {websites.length > 0 && (
            <Select
              aria-label="选择归属网站"
              variant="secondary"
              value={selectedWebsiteId}
              onChange={(k) => k != null && onSelectWebsite(String(k))}
              className="w-48"
            >
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  {websites.map((w) => (
                    <ListBox.Item key={w.ID} id={w.ID} textValue={w.Name}>
                      {w.Name}
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  ))}
                </ListBox>
              </Select.Popover>
            </Select>
          )}
          <Button
            size="sm"
            variant="primary"
            isDisabled={!selectedWebsiteId}
            onPress={() => {
              setError(null);
              setCreateOpen(true);
            }}
            className="h-9 px-3.5"
          >
            <PlusIcon className="h-4 w-4" />
            <span>{isLink ? "创建短链" : "创建像素"}</span>
          </Button>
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

      {!selectedWebsiteId ? (
        <Card>
          <Card.Content>
            <EmptyState className="py-16 text-center text-sm text-muted">请先在「网站」中创建一个网站。</EmptyState>
          </Card.Content>
        </Card>
      ) : loading && items.length === 0 ? (
        <SplitPanelSkeleton leftRows={4} rightRows={5} />
      ) : (
        <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-12">
          <Card className="overflow-hidden p-0 lg:col-span-7">
            <Card.Header className="flex flex-row items-center justify-between gap-2 border-b border-border/70 px-5 py-3.5">
              <div className="flex items-center gap-2">
                <Card.Title className="text-sm">{isLink ? "短链列表" : "追踪像素列表"}</Card.Title>
                <Chip size="sm" variant="soft" color="default">
                  <Chip.Label className="tabular-nums">{formatExactNumber(items.length)} 条</Chip.Label>
                </Chip>
              </div>
              <span className="text-xs text-muted">点击条目查看访问记录</span>
            </Card.Header>

            {items.length === 0 ? (
              <Card.Content>
                <EmptyState className="flex flex-col items-center gap-2 py-16 text-center">
                  <div className="text-sm font-medium text-foreground">{isLink ? "暂无短链" : "暂无追踪像素"}</div>
                  <p className="text-xs text-muted">
                    {isLink ? "点击右上角创建一条短链并追踪点击转化。" : "点击右上角创建一个透明像素并获取嵌入代码。"}
                  </p>
                </EmptyState>
              </Card.Content>
            ) : (
              <Card.Content className="flex flex-col gap-3 p-4">
                {items.map((item) => {
                  const active = item.id === selectedId;
                  const fullUrl = `${origin}${prefix}${item.slug}`;
                  return (
                    <Surface
                      key={item.id}
                      variant={active ? "secondary" : "default"}
                      className={`flex flex-col gap-3 rounded-xl p-4 ring-1 transition-colors ${
                        active ? "ring-accent/60" : "ring-border/70"
                      }`}
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex min-w-0 items-center gap-2">
                          <Button
                            variant="ghost"
                            aria-pressed={active}
                            onPress={() => setSelectedId(item.id)}
                            className="h-auto min-w-0 justify-start px-0 py-0 text-left text-sm font-semibold text-foreground"
                          >
                            <span className="truncate">{item.name}</span>
                          </Button>
                          <Chip color={item.enabled ? "success" : "default"} variant="soft" size="sm">
                            <Chip.Label>{item.enabled ? "启用" : "停用"}</Chip.Label>
                          </Chip>
                        </div>
                        <Button
                          size="sm"
                          variant={active ? "primary" : "secondary"}
                          aria-label={`查看 ${item.name} 最近访问记录`}
                          onPress={() => setSelectedId(item.id)}
                          className="h-7 px-2.5 text-xs tabular-nums"
                        >
                          {formatExactNumber(item.hit_count)} 次访问
                        </Button>
                      </div>

                      <div className="flex flex-col gap-1 text-xs text-muted">
                        <div className="flex items-center gap-1.5 font-mono text-foreground">
                          {isLink ? (
                            <Link
                              href={fullUrl}
                              target="_blank"
                              rel="noreferrer"
                              className="font-mono text-xs text-accent"
                            >
                              {fullUrl}
                              <Link.Icon />
                            </Link>
                          ) : (
                            <span>{fullUrl}</span>
                          )}
                        </div>
                        {isLink && (
                          <div className="truncate text-[11px] text-muted" title={item.target_url}>
                            目标：{item.target_url}
                          </div>
                        )}
                      </div>

                      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border/60 pt-3">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Button size="sm" variant="secondary" onPress={() => void handleCopy(item)}>
                            <CopyIcon className="h-3.5 w-3.5" />
                            <span>{copiedId === item.id ? "已复制" : isLink ? "复制链接" : "复制代码"}</span>
                          </Button>
                          {isLink && (
                            <Button size="sm" variant="secondary" onPress={() => setQrItem(item)}>
                              <QrCodeIcon className="h-3.5 w-3.5" />
                              <span>二维码</span>
                            </Button>
                          )}
                        </div>
                        <div className="flex items-center gap-1.5">
                          <Button size="sm" variant="ghost" isDisabled={busy} onPress={() => void handleToggle(item)}>
                            {item.enabled ? "停用" : "启用"}
                          </Button>
                          <Button
                            size="sm"
                            variant="danger-soft"
                            isDisabled={busy}
                            onPress={() => setDeletingItem(item)}
                          >
                            删除
                          </Button>
                        </div>
                      </div>
                    </Surface>
                  );
                })}
              </Card.Content>
            )}
          </Card>

          <Card className="overflow-hidden p-0 lg:sticky lg:top-6 lg:col-span-5">
            <Card.Header className="flex flex-row items-center justify-between gap-2 border-b border-border/70 px-5 py-3.5">
              <div className="min-w-0">
                <Card.Title className="truncate text-sm">
                  {selectedItem ? selectedItem.name : "详情与访问记录"}
                </Card.Title>
                <Card.Description className="truncate text-[11px]">
                  {selectedItem ? `${prefix}${selectedItem.slug}` : "选择左侧条目查看明细"}
                </Card.Description>
              </div>
              {selectedItem && (
                <Chip size="sm" variant="soft" color="accent" className="shrink-0">
                  <Chip.Label className="tabular-nums">共 {formatExactNumber(selectedItem.hit_count)} 次</Chip.Label>
                </Chip>
              )}
            </Card.Header>

            {selectedItem && isLink && selectedQrPreview && (
              <>
                <div className="flex items-center gap-4 px-5 py-4">
                  <Button
                    variant="ghost"
                    onPress={() => setQrItem(selectedItem)}
                    aria-label={`放大查看 ${selectedItem.name} 二维码`}
                    className="h-auto min-w-0 shrink-0 rounded-xl bg-white p-2 shadow-xs ring-1 ring-border/70"
                  >
                    <svg
                      viewBox={`0 0 ${selectedQrPreview.size} ${selectedQrPreview.size}`}
                      className="h-16 w-16"
                      shapeRendering="crispEdges"
                      aria-hidden="true"
                    >
                      <rect width={selectedQrPreview.size} height={selectedQrPreview.size} fill="#ffffff" />
                      <path d={selectedQrPreview.path} fill="#0f172a" />
                    </svg>
                  </Button>
                  <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                    <div className="text-xs font-medium text-foreground">短链二维码预览</div>
                    <p className="text-[11px] leading-relaxed text-muted">
                      扫码直达短链并自动计入点击统计，支持导出高清 PNG 与矢量 SVG。
                    </p>
                    <div className="mt-0.5 flex flex-wrap items-center gap-1.5">
                      <Button size="sm" variant="secondary" onPress={() => setQrItem(selectedItem)}>
                        <QrCodeIcon className="h-3.5 w-3.5" />
                        <span>放大与下载</span>
                      </Button>
                    </div>
                  </div>
                </div>
                <Separator />
              </>
            )}

            {selectedItem && !isLink && selectedPixelSnippet && (
              <>
                <div className="flex flex-col gap-2.5 px-5 py-4">
                  <div className="text-xs font-medium text-foreground">像素嵌入代码</div>
                  <p className="text-[11px] leading-relaxed text-muted">
                    将该 1×1 透明图片标签插入邮件 HTML 或外部网页，加载即自动记录访问来源与客户端。
                  </p>
                  <CodeBlock className="my-0">
                    <CodeBlock.Header>
                      <span className="text-[11px] font-medium text-muted">HTML 像素标签</span>
                      <CodeBlock.CopyButton code={selectedPixelSnippet} aria-label="复制像素嵌入代码" />
                    </CodeBlock.Header>
                    <CodeBlock.Code code={selectedPixelSnippet} language="html" />
                  </CodeBlock>
                </div>
                <Separator />
              </>
            )}

            <div className="border-b border-border/60 bg-default/30 px-5 py-2 text-[11px] font-medium text-muted">
              最近访问记录（{hits.length} 条）
            </div>
            <Card.Content className="p-0">
              {hits.length === 0 ? (
                <EmptyState className="py-10 text-center text-xs text-muted">暂无访问记录</EmptyState>
              ) : (
                <ScrollShadow className="max-h-[420px] overflow-y-auto">
                  <Table variant="secondary" className="rounded-none shadow-none">
                    <Table.ScrollContainer>
                      <Table.Content aria-label="最近访问记录" className="text-xs">
                        <Table.Header>
                          <Table.Column isRowHeader>来源与客户端</Table.Column>
                          <Table.Column className="whitespace-nowrap text-right">时间</Table.Column>
                        </Table.Header>
                        <Table.Body>
                          {hits.map((h) => (
                            <Table.Row key={h.id} id={h.id}>
                              <Table.Cell className="max-w-[260px]">
                                <div className="truncate font-medium text-foreground">
                                  {h.referrer_domain || "(直接访问)"}
                                </div>
                                <div className="mt-0.5 truncate text-[11px] text-muted" title={h.user_agent || undefined}>
                                  {h.user_agent || "—"}
                                </div>
                              </Table.Cell>
                              <Table.Cell className="whitespace-nowrap text-right text-[11px] text-muted tabular-nums">
                                {formatShortDateTime(h.created_at)}
                              </Table.Cell>
                            </Table.Row>
                          ))}
                        </Table.Body>
                      </Table.Content>
                    </Table.ScrollContainer>
                  </Table>
                </ScrollShadow>
              )}
            </Card.Content>
          </Card>
        </div>
      )}

      <Modal.Backdrop isOpen={createOpen} onOpenChange={setCreateOpen}>
        <Modal.Container size="md">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>{isLink ? "创建短链" : "创建追踪像素"}</Modal.Heading>
            </Modal.Header>
            <Form onSubmit={(e) => void handleCreate(e)}>
              <Modal.Body className="flex flex-col gap-4">
                <TextField fullWidth variant="secondary" value={name} onChange={setName} isRequired>
                  <Label>名称</Label>
                  <Input placeholder={isLink ? "例如：春季推广短链" : "例如：Newsletter 打开追踪"} />
                </TextField>

                <TextField fullWidth variant="secondary" value={slug} onChange={setSlug}>
                  <Label>自定义短码（可选）</Label>
                  <Input placeholder="留空自动生成随机短码" className="font-mono text-xs" />
                </TextField>

                {isLink && (
                  <TextField fullWidth variant="secondary" type="url" value={targetUrl} onChange={setTargetUrl} isRequired>
                    <Label>目标跳转地址</Label>
                    <Input placeholder="https://example.com/landing" className="font-mono text-xs" />
                  </TextField>
                )}
              </Modal.Body>
              <Modal.Footer>
                <Button type="button" size="sm" variant="secondary" onPress={() => setCreateOpen(false)}>
                  取消
                </Button>
                <Button type="submit" size="sm" variant="primary" isDisabled={busy}>
                  {busy && <Spinner size="sm" color="current" />}
                  <span>{busy ? "创建中..." : "创建"}</span>
                </Button>
              </Modal.Footer>
            </Form>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      <ConfirmDialog
        isOpen={Boolean(deletingItem)}
        title={isLink ? "确认删除短链" : "确认删除追踪像素"}
        description={
          deletingItem
            ? `确定要永久删除${isLink ? "短链" : "追踪像素"}「${deletingItem.name}」（${prefix}${deletingItem.slug}）吗？关联的访问记录将不再可查，此操作不可撤销。`
            : ""
        }
        confirmLabel="确认删除"
        isPending={busy}
        onConfirm={confirmDelete}
        onClose={() => setDeletingItem(null)}
      />

      {isLink && (
        <ShortLinkQrModal
          item={qrItem}
          fullUrl={qrItem ? `${origin}${prefix}${qrItem.slug}` : ""}
          onClose={() => setQrItem(null)}
        />
      )}
    </div>
  );
}
