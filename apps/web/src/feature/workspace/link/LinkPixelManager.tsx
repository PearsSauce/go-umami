import { Button, Chip } from "@heroui/react";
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
import { CloseIcon, CopyIcon, ExternalLinkIcon, PlusIcon } from "../../../shared/icons";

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
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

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
    setNotice(null);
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
      setNotice(isLink ? `已创建短链 ${prefix}${created.slug}` : `已创建追踪像素 ${prefix}${created.slug}`);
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
    } catch (err) {
      setError(err instanceof Error ? err.message : "更新状态失败");
    } finally {
      setBusy(false);
    }
  };

  const handleDelete = async (item: WorkspaceLinkItem) => {
    setBusy(true);
    setError(null);
    try {
      await deleteWorkspaceLink(token, selectedWebsiteId, item.id);
      setItems((prev) => prev.filter((x) => x.id !== item.id));
      if (selectedId === item.id) setSelectedId("");
    } catch (err) {
      setError(err instanceof Error ? err.message : "删除失败");
    } finally {
      setBusy(false);
    }
  };

  const handleCopy = async (item: WorkspaceLinkItem) => {
    const fullUrl = `${origin}${prefix}${item.slug}`;
    const value = isLink ? fullUrl : `<img src="${fullUrl}" width="1" height="1" alt="" />`;
    try {
      await navigator.clipboard.writeText(value);
      setCopiedId(item.id);
      window.setTimeout(() => setCopiedId(null), 1800);
    } catch {
      // 忽略剪贴板异常。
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
        <div className="flex items-center gap-2.5">
          {websites.length > 0 && (
            <select
              aria-label="选择归属网站"
              value={selectedWebsiteId}
              onChange={(e) => onSelectWebsite(e.target.value)}
              className="umami-select"
            >
              {websites.map((w) => (
                <option key={w.ID} value={w.ID}>
                  {w.Name}
                </option>
              ))}
            </select>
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

      {notice && (
        <div className="rounded-xl border border-accent/35 bg-accent/10 px-4 py-2.5 text-xs text-foreground">
          {notice}
        </div>
      )}
      {error && (
        <div className="rounded-xl border border-danger/35 bg-danger/10 px-4 py-2.5 text-xs text-danger">{error}</div>
      )}

      {!selectedWebsiteId ? (
        <div className="umami-card py-16 text-center text-sm text-muted">请先在「网站」中创建一个网站。</div>
      ) : (
        <div className="grid grid-cols-1 gap-5 lg:grid-cols-3">
          <div className="umami-card overflow-hidden lg:col-span-2">
            {items.length === 0 ? (
              <div className="flex flex-col items-center gap-2 py-16 text-center">
                <div className="text-sm font-medium text-foreground">
                  {isLink ? "暂无短链" : "暂无追踪像素"}
                </div>
                <p className="text-xs text-muted">
                  {isLink ? "点击右上角创建一条短链并追踪点击转化。" : "点击右上角创建一个透明像素并获取嵌入代码。"}
                </p>
              </div>
            ) : (
              <div className="divide-y divide-border/70">
                {items.map((item) => {
                  const active = item.id === selectedId;
                  const fullUrl = `${origin}${prefix}${item.slug}`;
                  return (
                    <div
                      key={item.id}
                      onClick={() => setSelectedId(item.id)}
                      className={`flex cursor-pointer flex-col gap-2.5 px-5 py-4 transition-colors ${
                        active ? "bg-surface-secondary/80" : "hover:bg-surface-secondary/50"
                      }`}
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="text-sm font-medium text-foreground">{item.name}</span>
                          <Chip color={item.enabled ? "success" : "default"} variant="soft" size="sm">
                            <Chip.Label>{item.enabled ? "启用" : "停用"}</Chip.Label>
                          </Chip>
                        </div>
                        <span className="text-sm font-semibold text-foreground tabular-nums">
                          {item.hit_count.toLocaleString()} 次访问
                        </span>
                      </div>

                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="min-w-0 text-xs text-muted">
                          <div className="flex items-center gap-1.5 font-mono text-foreground">
                            <span>{prefix}{item.slug}</span>
                            {isLink && (
                              <a
                                href={fullUrl}
                                target="_blank"
                                rel="noreferrer"
                                onClick={(e) => e.stopPropagation()}
                                className="text-muted hover:text-accent"
                                title="打开短链"
                              >
                                <ExternalLinkIcon className="h-3.5 w-3.5" />
                              </a>
                            )}
                          </div>
                          {isLink && <div className="mt-0.5 truncate">{item.target_url}</div>}
                        </div>

                        <div className="flex items-center gap-1.5" onClick={(e) => e.stopPropagation()}>
                          <Button size="sm" variant="secondary" onPress={() => void handleCopy(item)}>
                            <CopyIcon className="h-3.5 w-3.5" />
                            <span>{copiedId === item.id ? "已复制" : isLink ? "复制链接" : "复制代码"}</span>
                          </Button>
                          <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => void handleToggle(item)}>
                            {item.enabled ? "停用" : "启用"}
                          </Button>
                          <Button size="sm" variant="tertiary" isDisabled={busy} onPress={() => void handleDelete(item)}>
                            删除
                          </Button>
                        </div>
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </div>

          <div className="umami-card flex flex-col overflow-hidden">
            <div className="border-b border-border px-5 py-3.5">
              <h2 className="text-sm font-semibold text-foreground">
                最近访问记录{selectedItem ? ` · ${selectedItem.name}` : ""}
              </h2>
            </div>
            <div className="divide-y divide-border/70">
              {hits.map((h) => (
                <div key={h.id} className="px-5 py-3 text-xs">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-medium text-foreground">{h.referrer_domain || "(直接访问)"}</span>
                    <span className="text-muted tabular-nums">{new Date(h.created_at).toLocaleTimeString()}</span>
                  </div>
                  <div className="mt-0.5 truncate text-[11px] text-muted">{h.user_agent || "—"}</div>
                </div>
              ))}
              {hits.length === 0 && (
                <div className="py-12 text-center text-xs text-muted">暂无访问记录</div>
              )}
            </div>
          </div>
        </div>
      )}

      {/* 创建弹窗 */}
      {createOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4">
          <div className="umami-card w-full max-w-md p-6 shadow-xl">
            <div className="mb-4 flex items-center justify-between">
              <h2 className="text-base font-semibold text-foreground">{isLink ? "创建短链" : "创建追踪像素"}</h2>
              <button
                type="button"
                aria-label="关闭弹窗"
                onClick={() => setCreateOpen(false)}
                className="cursor-pointer rounded-md p-1 text-muted hover:bg-surface-secondary hover:text-foreground"
              >
                <CloseIcon className="h-4 w-4" />
              </button>
            </div>
            <form onSubmit={(e) => void handleCreate(e)} className="flex flex-col gap-4">
              <div className="flex flex-col gap-1.5">
                <label className="text-xs font-medium text-foreground">名称</label>
                <input
                  required
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder={isLink ? "例如：春季推广短链" : "例如：Newsletter 打开追踪"}
                  className="umami-input w-full"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <label className="text-xs font-medium text-foreground">自定义短码（可选）</label>
                <input
                  value={slug}
                  onChange={(e) => setSlug(e.target.value)}
                  placeholder="留空自动生成随机短码"
                  className="umami-input w-full font-mono text-xs"
                />
              </div>
              {isLink && (
                <div className="flex flex-col gap-1.5">
                  <label className="text-xs font-medium text-foreground">目标跳转地址</label>
                  <input
                    required
                    type="url"
                    value={targetUrl}
                    onChange={(e) => setTargetUrl(e.target.value)}
                    placeholder="https://example.com/landing"
                    className="umami-input w-full font-mono text-xs"
                  />
                </div>
              )}
              <div className="mt-2 flex justify-end gap-2">
                <Button type="button" size="sm" variant="secondary" onPress={() => setCreateOpen(false)}>
                  取消
                </Button>
                <Button type="submit" size="sm" variant="primary" isDisabled={busy}>
                  {busy ? "创建中..." : "创建"}
                </Button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
}
