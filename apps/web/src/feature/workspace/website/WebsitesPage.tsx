import { Button, Chip } from "@heroui/react";
import { type FormEvent, useMemo, useState } from "react";

import { createWebsite, type WebsiteItem } from "../../../shared/apiClient";
import { TIMEZONE_OPTIONS } from "../../../shared/dateRange";
import { CloseIcon, CodeIcon, CopyIcon, ExternalLinkIcon, GlobeIcon, PlusIcon, SettingsIcon } from "../../../shared/icons";

export interface WebsitesPageProps {
  token: string;
  websites: WebsiteItem[];
  onRefresh: () => Promise<void>;
  onOpenWebsite: (websiteId: string, tab?: "overview" | "settings") => void;
}

export function WebsitesPage({ token, websites, onRefresh, onOpenWebsite }: WebsitesPageProps) {
  const [query, setQuery] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [codeModalSite, setCodeModalSite] = useState<WebsiteItem | null>(null);
  const [copied, setCopied] = useState(false);

  const [name, setName] = useState("");
  const [domain, setDomain] = useState("");
  const [timezone, setTimezone] = useState("Asia/Shanghai");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return websites;
    return websites.filter(
      (w) => w.Name.toLowerCase().includes(q) || w.Domain.toLowerCase().includes(q),
    );
  }, [websites, query]);

  const handleCreate = async (e: FormEvent) => {
    e.preventDefault();
    if (!name.trim() || !domain.trim()) {
      setError("请填写网站名称与域名");
      return;
    }
    setSaving(true);
    setError(null);
    try {
      await createWebsite(token, {
        name: name.trim(),
        domain: domain.trim().replace(/^https?:\/\//, "").replace(/\/+$/, ""),
        report_timezone: timezone,
      });
      setName("");
      setDomain("");
      setCreateOpen(false);
      await onRefresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : "添加网站失败");
    } finally {
      setSaving(false);
    }
  };

  const buildTrackingScript = (site: WebsiteItem) =>
    `<script defer src="${window.location.origin}/script.js" data-website-id="${site.ID}"></script>`;

  const handleCopyScript = async (site: WebsiteItem) => {
    try {
      await navigator.clipboard.writeText(buildTrackingScript(site));
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      // 忽略剪贴板权限拒绝。
    }
  };

  return (
    <div className="flex flex-col gap-6">
      {/* 页面顶栏 */}
      <div className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-foreground">网站</h1>
        </div>
        <div className="flex items-center gap-3">
          <input
            type="search"
            aria-label="搜索网站"
            placeholder="搜索网站或域名..."
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            className="umami-input w-56"
          />
          <Button variant="primary" size="sm" onPress={() => { setError(null); setCreateOpen(true); }} className="h-9 px-3.5">
            <PlusIcon className="h-4 w-4" />
            <span>添加网站</span>
          </Button>
        </div>
      </div>

      {/* 网站列表主表 */}
      <div className="umami-card overflow-hidden">
        {filtered.length === 0 ? (
          <div className="flex flex-col items-center justify-center gap-3 px-6 py-16 text-center">
            <div className="flex h-11 w-11 items-center justify-center rounded-full bg-surface-secondary text-muted">
              <GlobeIcon className="h-5 w-5" />
            </div>
            <div className="text-sm font-medium text-foreground">
              {websites.length === 0 ? "还没有配置任何网站" : "未找到匹配的网站"}
            </div>
            <p className="max-w-sm text-xs text-muted">
              {websites.length === 0
                ? "添加一个网站并嵌入一行轻量级跟踪脚本，即可开始实时统计访问量与访客。"
                : "尝试修改搜索关键词，或清空搜索查看全部网站。"}
            </p>
            {websites.length === 0 && (
              <Button variant="primary" size="sm" onPress={() => setCreateOpen(true)} className="mt-1">
                添加第一个网站
              </Button>
            )}
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full border-collapse text-left text-[13.5px]">
              <thead>
                <tr className="border-b border-border text-xs font-medium text-muted">
                  <th className="px-5 py-3.5 font-medium">名称</th>
                  <th className="px-5 py-3.5 font-medium">域名</th>
                  <th className="px-5 py-3.5 font-medium">时区</th>
                  <th className="px-5 py-3.5 font-medium">归属</th>
                  <th className="px-5 py-3.5 text-right font-medium">操作</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border/70">
                {filtered.map((site) => (
                  <tr
                    key={site.ID}
                    className="group transition-colors hover:bg-surface-secondary/60"
                  >
                    <td className="px-5 py-4">
                      <button
                        type="button"
                        onClick={() => onOpenWebsite(site.ID, "overview")}
                        className="flex cursor-pointer items-center gap-3 text-left font-medium text-foreground hover:text-accent"
                      >
                        <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-border bg-background text-muted">
                          <GlobeIcon className="h-4 w-4" />
                        </span>
                        <span className="flex flex-col">
                          <span>{site.Name}</span>
                          {site.ShareID && (
                            <span className="text-[11px] font-normal text-muted">已开启公开分享</span>
                          )}
                        </span>
                      </button>
                    </td>
                    <td className="px-5 py-4 text-muted">
                      <a
                        href={`https://${site.Domain}`}
                        target="_blank"
                        rel="noreferrer"
                        className="inline-flex items-center gap-1 hover:text-foreground"
                      >
                        <span>{site.Domain}</span>
                        <ExternalLinkIcon className="h-3 w-3 opacity-60" />
                      </a>
                    </td>
                    <td className="px-5 py-4 text-xs text-muted">{site.ReportTimezone || "UTC"}</td>
                    <td className="px-5 py-4">
                      <Chip color={site.TeamID ? "accent" : "default"} variant="soft" size="sm">
                        <Chip.Label>{site.TeamID ? "团队" : "个人"}</Chip.Label>
                      </Chip>
                    </td>
                    <td className="px-5 py-4">
                      <div className="flex items-center justify-end gap-1.5">
                        <Button
                          size="sm"
                          variant="secondary"
                          onPress={() => setCodeModalSite(site)}
                          className="h-8 px-2.5 text-xs"
                        >
                          <CodeIcon className="h-3.5 w-3.5" />
                          <span>跟踪代码</span>
                        </Button>
                        <Button
                          size="sm"
                          variant="secondary"
                          onPress={() => onOpenWebsite(site.ID, "settings")}
                          aria-label={`编辑 ${site.Name} 设置`}
                          className="h-8 w-8 min-w-8 px-0"
                        >
                          <SettingsIcon className="h-3.5 w-3.5" />
                        </Button>
                        <Button
                          size="sm"
                          variant="primary"
                          onPress={() => onOpenWebsite(site.ID, "overview")}
                          className="h-8 px-3 text-xs"
                        >
                          查看
                        </Button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {/* 添加网站弹窗 */}
      {createOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4">
          <div className="umami-card w-full max-w-md p-6 shadow-xl">
            <div className="mb-5 flex items-center justify-between">
              <h2 className="text-base font-semibold text-foreground">添加网站</h2>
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
                <label htmlFor="site-name" className="text-xs font-medium text-foreground">
                  名称
                </label>
                <input
                  id="site-name"
                  required
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder="例如：我的博客"
                  className="umami-input w-full"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <label htmlFor="site-domain" className="text-xs font-medium text-foreground">
                  域名
                </label>
                <input
                  id="site-domain"
                  required
                  value={domain}
                  onChange={(e) => setDomain(e.target.value)}
                  placeholder="例如：example.com"
                  className="umami-input w-full"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <label htmlFor="site-tz" className="text-xs font-medium text-foreground">
                  报表时区
                </label>
                <select
                  id="site-tz"
                  value={timezone}
                  onChange={(e) => setTimezone(e.target.value)}
                  className="umami-select h-9 w-full"
                >
                  {TIMEZONE_OPTIONS.map((tz) => (
                    <option key={tz.id} value={tz.id}>
                      {tz.label}
                    </option>
                  ))}
                </select>
              </div>
              {error && (
                <div className="rounded-lg border border-danger/30 bg-danger/10 px-3 py-2 text-xs text-danger">
                  {error}
                </div>
              )}
              <div className="mt-2 flex items-center justify-end gap-2">
                <Button type="button" size="sm" variant="secondary" onPress={() => setCreateOpen(false)}>
                  取消
                </Button>
                <Button type="submit" size="sm" variant="primary" isDisabled={saving}>
                  {saving ? "保存中..." : "保存"}
                </Button>
              </div>
            </form>
          </div>
        </div>
      )}

      {/* 跟踪代码弹窗 */}
      {codeModalSite && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4">
          <div className="umami-card w-full max-w-lg p-6 shadow-xl">
            <div className="mb-4 flex items-center justify-between">
              <div>
                <h2 className="text-base font-semibold text-foreground">跟踪代码 · {codeModalSite.Name}</h2>
                <p className="mt-0.5 text-xs text-muted">
                  将以下代码添加到网站的 <code className="font-mono">&lt;head&gt;</code> 标签中即可开始采集统计。
                </p>
              </div>
              <button
                type="button"
                aria-label="关闭弹窗"
                onClick={() => setCodeModalSite(null)}
                className="cursor-pointer rounded-md p-1 text-muted hover:bg-surface-secondary hover:text-foreground"
              >
                <CloseIcon className="h-4 w-4" />
              </button>
            </div>
            <pre className="overflow-x-auto rounded-lg border border-border bg-surface-secondary p-3.5 font-mono text-xs leading-relaxed text-foreground">
              {buildTrackingScript(codeModalSite)}
            </pre>
            <div className="mt-4 flex items-center justify-between">
              <span className="font-mono text-[11px] text-muted">ID: {codeModalSite.ID}</span>
              <div className="flex items-center gap-2">
                <Button size="sm" variant="secondary" onPress={() => setCodeModalSite(null)}>
                  关闭
                </Button>
                <Button size="sm" variant="primary" onPress={() => void handleCopyScript(codeModalSite)}>
                  <CopyIcon className="h-3.5 w-3.5" />
                  <span>{copied ? "已复制" : "复制代码"}</span>
                </Button>
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
