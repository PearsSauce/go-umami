import { Button, Card, Chip } from "@heroui/react";
import { useCallback, useEffect, useState } from "react";

import {
  createWorkspaceLink,
  deleteWorkspaceLink,
  listWorkspaceLinkHits,
  listWorkspaceLinks,
  updateWorkspaceLink,
  type WorkspaceLinkHitItem,
  type WorkspaceLinkItem,
} from "../../../shared/apiClient";

export interface LinkPixelManagerProps {
  token: string;
  websiteId: string;
  websiteName: string;
}

export function LinkPixelManager({ token, websiteId, websiteName }: LinkPixelManagerProps) {
  const [links, setLinks] = useState<WorkspaceLinkItem[]>([]);
  const [selectedLinkId, setSelectedLinkId] = useState<string>("");
  const [hits, setHits] = useState<WorkspaceLinkHitItem[]>([]);
  const [kind, setKind] = useState<"link" | "pixel">("link");
  const [name, setName] = useState("官网春季活动短链");
  const [slug, setSlug] = useState("");
  const [targetUrl, setTargetUrl] = useState("https://umami.is/docs?utm_source=shortlink");
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const loadLinks = useCallback(async () => {
    if (!websiteId) return;
    try {
      const res = await listWorkspaceLinks(token, websiteId);
      setLinks(res.items);
      setSelectedLinkId((prev) => {
        if (prev && res.items.some((item) => item.id === prev)) return prev;
        return res.items[0]?.id ?? "";
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载短链与像素清单失败");
    }
  }, [token, websiteId]);

  const loadHits = useCallback(
    async (linkId: string) => {
      if (!websiteId || !linkId) {
        setHits([]);
        return;
      }
      try {
        const res = await listWorkspaceLinkHits(token, websiteId, linkId);
        setHits(res.items);
      } catch (err) {
        setError(err instanceof Error ? err.message : "加载命中记录失败");
      }
    },
    [token, websiteId],
  );

  useEffect(() => {
    void loadLinks();
  }, [loadLinks]);

  useEffect(() => {
    if (selectedLinkId) {
      void loadHits(selectedLinkId);
    } else {
      setHits([]);
    }
  }, [selectedLinkId, loadHits]);

  const handleCreate = async () => {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const created = await createWorkspaceLink(token, websiteId, {
        kind,
        name,
        slug: slug.trim() || undefined,
        target_url: kind === "link" ? targetUrl : undefined,
      });
      setLinks((prev) => [created, ...prev]);
      setSelectedLinkId(created.id);
      setSlug("");
      setNotice(
        created.kind === "link"
          ? `已创建短链 /q/${created.slug}，指向 ${created.target_url}。`
          : `已创建追踪像素 /p/${created.slug}，返回 43 B 1×1 透明 GIF。`,
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : "创建短链或像素失败");
    } finally {
      setBusy(false);
    }
  };

  const handleToggleEnabled = async (item: WorkspaceLinkItem) => {
    setBusy(true);
    setError(null);
    try {
      const updated = await updateWorkspaceLink(token, websiteId, item.id, { enabled: !item.enabled });
      setLinks((prev) => prev.map((x) => (x.id === updated.id ? updated : x)));
      setNotice(`已将 /${updated.kind === "link" ? "q" : "p"}/${updated.slug} 状态切换为「${updated.enabled ? "启用" : "停用"}」。`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "更新状态失败");
    } finally {
      setBusy(false);
    }
  };

  const handleProbeHit = async (item: WorkspaceLinkItem) => {
    setBusy(true);
    setError(null);
    try {
      if (item.kind === "pixel") {
        const res = await fetch(`/p/${encodeURIComponent(item.slug)}?t=${Date.now()}`, { cache: "no-store" });
        const buf = await res.arrayBuffer();
        const ct = res.headers.get("content-type") || "";
        if (!res.ok) {
          throw new Error(`像素请求返回 HTTP ${res.status}`);
        }
        setNotice(`已实测像素 /p/${item.slug}：HTTP ${res.status}，${ct}，体积 ${buf.byteLength} B。`);
      } else {
        const res = await fetch(`/q/${encodeURIComponent(item.slug)}`, { redirect: "manual", cache: "no-store" });
        setNotice(`已实测短链 /q/${item.slug}：触发服务端跳转计数（响应类型 ${res.type}，状态 ${res.status}）。`);
      }
      setSelectedLinkId(item.id);
      await loadLinks();
      await loadHits(item.id);
    } catch (err) {
      setError(err instanceof Error ? err.message : "实测触发失败");
    } finally {
      setBusy(false);
    }
  };

  const handleDelete = async (item: WorkspaceLinkItem) => {
    setBusy(true);
    setError(null);
    try {
      await deleteWorkspaceLink(token, websiteId, item.id);
      setLinks((prev) => prev.filter((x) => x.id !== item.id));
      if (selectedLinkId === item.id) {
        setSelectedLinkId("");
      }
      setNotice(`已删除 /${item.kind === "link" ? "q" : "p"}/${item.slug}。`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "删除失败");
    } finally {
      setBusy(false);
    }
  };

  const selectedLink = links.find((item) => item.id === selectedLinkId) ?? null;

  return (
    <div className="flex flex-col gap-5">
      <Card className="border border-border">
        <Card.Header>
          <Card.Title className="text-base">短链（/q/:slug）与追踪像素（/p/:slug）：{websiteName}</Card.Title>
          <Card.Description>
            支持防开放重定向校验（仅放行 http/https）、1×1 透明 GIF 零脚本像素追踪、实时计数与命中来源留痕。
          </Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-3">
          <div className="flex flex-wrap gap-2">
            <Button
              size="sm"
              variant={kind === "link" ? "primary" : "secondary"}
              onPress={() => {
                setKind("link");
                setName("官网春季活动短链");
              }}
            >
              创建短链（/q/:slug）
            </Button>
            <Button
              size="sm"
              variant={kind === "pixel" ? "primary" : "secondary"}
              onPress={() => {
                setKind("pixel");
                setName("邮件打开率追踪像素");
              }}
            >
              创建追踪像素（/p/:slug）
            </Button>
          </div>

          <div className="grid grid-cols-1 gap-3 md:grid-cols-4">
            <label className="flex flex-col gap-1 text-xs text-muted">
              显示名称
              <input
                value={name}
                onChange={(e) => setName(e.target.value)}
                className="rounded-lg border border-border bg-surface px-3 py-2 text-xs text-foreground"
                placeholder="例如：公众号推文短链"
              />
            </label>
            <label className="flex flex-col gap-1 text-xs text-muted">
              自定义短码（留空自动随机 8 位）
              <input
                value={slug}
                onChange={(e) => setSlug(e.target.value)}
                className="rounded-lg border border-border bg-surface px-3 py-2 font-mono text-xs text-foreground"
                placeholder="例如：spring-2026"
              />
            </label>
            {kind === "link" ? (
              <label className="flex flex-col gap-1 text-xs text-muted md:col-span-2">
                目标跳转 URL（仅允许 http / https）
                <input
                  value={targetUrl}
                  onChange={(e) => setTargetUrl(e.target.value)}
                  className="rounded-lg border border-border bg-surface px-3 py-2 font-mono text-xs text-foreground"
                  placeholder="https://example.com/landing"
                />
              </label>
            ) : (
              <div className="flex items-end text-xs text-muted md:col-span-2">
                像素模式自动输出标准 43 字节 1×1 透明 GIF（image/gif），可直接嵌入邮件或外部落地页 img 标签。
              </div>
            )}
          </div>

          <div>
            <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleCreate()}>
              {kind === "link" ? "生成短链" : "生成追踪像素"}
            </Button>
          </div>
        </Card.Content>
      </Card>

      {notice && (
        <div className="rounded-xl border border-accent/40 bg-accent/10 px-4 py-2.5 text-xs text-foreground">
          {notice}
        </div>
      )}
      {error && (
        <div className="rounded-xl border border-danger/40 bg-danger/10 px-4 py-2.5 text-xs text-danger">{error}</div>
      )}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
        <Card className="border border-border lg:col-span-2">
          <Card.Header>
            <Card.Title className="text-base">已配置短链与像素（{links.length}）</Card.Title>
          </Card.Header>
          <Card.Content className="flex flex-col gap-2.5">
            {links.map((item) => {
              const pathPrefix = item.kind === "link" ? "/q/" : "/p/";
              const selected = item.id === selectedLinkId;
              return (
                <div
                  key={item.id}
                  className={`flex flex-col gap-2 rounded-xl border p-3.5 text-xs transition ${
                    selected ? "border-accent bg-accent/5" : "border-border bg-surface"
                  }`}
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <Chip color={item.kind === "link" ? "accent" : "success"} variant="soft" size="sm">
                        <Chip.Label>{item.kind === "link" ? "短链" : "像素"}</Chip.Label>
                      </Chip>
                      <span className="font-medium text-foreground">{item.name}</span>
                      <code className="rounded bg-black/30 px-2 py-0.5 font-mono text-[11px] text-foreground">
                        {pathPrefix}
                        {item.slug}
                      </code>
                      <Chip color={item.enabled ? "success" : "default"} variant="soft" size="sm">
                        <Chip.Label>{item.enabled ? "启用" : "停用"}</Chip.Label>
                      </Chip>
                    </div>
                    <span className="font-mono text-sm font-semibold tabular-nums text-foreground">
                      {item.hit_count} 命中
                    </span>
                  </div>

                  {item.kind === "link" && (
                    <div className="truncate font-mono text-[11px] text-muted">目标：{item.target_url}</div>
                  )}

                  <div className="flex flex-wrap gap-1.5">
                    <Button size="sm" variant="primary" isDisabled={busy || !item.enabled} onPress={() => void handleProbeHit(item)}>
                      实测触发命中
                    </Button>
                    <Button size="sm" variant="secondary" onPress={() => setSelectedLinkId(item.id)}>
                      查看命中留痕
                    </Button>
                    <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => void handleToggleEnabled(item)}>
                      {item.enabled ? "停用" : "启用"}
                    </Button>
                    <Button size="sm" variant="tertiary" isDisabled={busy} onPress={() => void handleDelete(item)}>
                      删除
                    </Button>
                  </div>
                </div>
              );
            })}
            {links.length === 0 && (
              <div className="rounded-xl border border-dashed border-border py-10 text-center text-xs text-muted">
                当前站点暂无短链或追踪像素，可在上方创建并一键实测计数与 1×1 GIF 像素响应。
              </div>
            )}
          </Card.Content>
        </Card>

        <Card className="border border-border">
          <Card.Header>
            <Card.Title className="text-base">
              命中留痕明细{selectedLink ? `（/${selectedLink.kind === "link" ? "q" : "p"}/${selectedLink.slug}）` : ""}
            </Card.Title>
            <Card.Description>记录最近 30 次公开访问来源域名、User-Agent 与时间戳。</Card.Description>
          </Card.Header>
          <Card.Content className="flex flex-col gap-2">
            {hits.map((h) => (
              <div key={h.id} className="rounded-lg border border-border bg-surface p-2.5 text-[11px]">
                <div className="flex items-center justify-between gap-2 font-mono text-muted">
                  <span>来源：{h.referrer_domain || "(direct)"}</span>
                  <span>{new Date(h.created_at).toLocaleTimeString()}</span>
                </div>
                <div className="mt-1 truncate font-mono text-foreground">{h.user_agent || "(no-ua)"}</div>
              </div>
            ))}
            {hits.length === 0 && (
              <div className="rounded-lg border border-dashed border-border p-4 text-center text-xs text-muted">
                暂无命中记录，点击左侧「实测触发命中」验证实时入库。
              </div>
            )}
          </Card.Content>
        </Card>
      </div>
    </div>
  );
}
