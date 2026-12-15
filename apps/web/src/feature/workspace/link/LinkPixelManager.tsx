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
  Select,
  Spinner,
  Surface,
  TextField,
  toast,
} from "@heroui/react";
import { type FormEvent, useCallback, useEffect, useState } from "react";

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
import { CopyIcon, PlusIcon } from "../../../shared/icons";

export interface LinkPixelManagerProps {
  token: string;
  mode: "link" | "pixel";
  websites: WebsiteItem[];
  selectedWebsiteId: string;
  onSelectWebsite: (websiteId: string) => void;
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
    try {
      const res = await listWorkspaceLinks(token, selectedWebsiteId, mode);
      setItems(res.items);
      setSelectedId((prev) => {
        if (prev && res.items.some((x) => x.id === prev)) return prev;
        return res.items[0]?.id ?? "";
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载列表失败");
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

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-foreground">{isLink ? "短链" : "像素"}</h1>
          <p className="mt-0.5 text-xs text-muted">
            {isLink ? "创建可追踪点击与来源的自定义短链接" : "创建无需脚本即可嵌入邮件或外站的 1×1 透明追踪像素"}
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
      ) : (
        <div className="grid grid-cols-1 gap-5 lg:grid-cols-3">
          <Card className="overflow-hidden p-0 lg:col-span-2">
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
              <Card.Content className="divide-y divide-border/70 p-0">
                {items.map((item) => {
                  const active = item.id === selectedId;
                  const fullUrl = `${origin}${prefix}${item.slug}`;
                  return (
                    <Surface
                      key={item.id}
                      variant={active ? "secondary" : "default"}
                      className="flex flex-col gap-2.5 px-5 py-4"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <Button
                          variant="ghost"
                          aria-pressed={active}
                          onPress={() => setSelectedId(item.id)}
                          className="h-auto min-w-0 justify-start gap-2 px-1.5 py-0.5 text-left"
                        >
                          <span className="text-sm font-medium text-foreground">{item.name}</span>
                          <Chip color={item.enabled ? "success" : "default"} variant="soft" size="sm">
                            <Chip.Label>{item.enabled ? "启用" : "停用"}</Chip.Label>
                          </Chip>
                        </Button>
                        <Button
                          size="sm"
                          variant={active ? "secondary" : "ghost"}
                          aria-label={`查看 ${item.name} 最近访问记录`}
                          onPress={() => setSelectedId(item.id)}
                          className="tabular-nums"
                        >
                          {formatExactNumber(item.hit_count)} 次访问
                        </Button>
                      </div>

                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="min-w-0 text-xs text-muted">
                          <div className="flex items-center gap-1.5 font-mono text-foreground">
                            {isLink ? (
                              <Link
                                href={fullUrl}
                                target="_blank"
                                rel="noreferrer"
                                className="font-mono text-xs text-foreground"
                              >
                                {prefix}
                                {item.slug}
                                <Link.Icon />
                              </Link>
                            ) : (
                              <span>
                                {prefix}
                                {item.slug}
                              </span>
                            )}
                          </div>
                          {isLink && <div className="mt-0.5 truncate">{item.target_url}</div>}
                        </div>

                        <div className="flex items-center gap-1.5">
                          <Button size="sm" variant="secondary" onPress={() => void handleCopy(item)}>
                            <CopyIcon className="h-3.5 w-3.5" />
                            <span>{copiedId === item.id ? "已复制" : isLink ? "复制链接" : "复制代码"}</span>
                          </Button>
                          <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => void handleToggle(item)}>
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

          <Card className="overflow-hidden p-0">
            <Card.Header className="border-b border-border/70 px-5 py-3.5">
              <Card.Title className="text-sm">
                最近访问记录{selectedItem ? ` · ${selectedItem.name}` : ""}
              </Card.Title>
            </Card.Header>
            <Card.Content className="divide-y divide-border/70 p-0">
              {hits.map((h) => (
                <div key={h.id} className="px-5 py-3 text-xs">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-medium text-foreground">{h.referrer_domain || "(直接访问)"}</span>
                    <span className="text-muted tabular-nums">{formatShortDateTime(h.created_at)}</span>
                  </div>
                  <div className="mt-0.5 truncate text-[11px] text-muted">{h.user_agent || "—"}</div>
                </div>
              ))}
              {hits.length === 0 && (
                <EmptyState className="py-12 text-center text-xs text-muted">暂无访问记录</EmptyState>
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
    </div>
  );
}
