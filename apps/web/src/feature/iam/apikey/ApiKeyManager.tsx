import { Button, Chip } from "@heroui/react";
import { useCallback, useEffect, useState } from "react";

import {
  type APIKeyItem,
  createAPIKey,
  listAPIKeys,
  revokeAPIKey,
} from "../../../shared/apiClient";
import { CopyIcon } from "../../../shared/icons";

const ALL_SCOPES = [
  { id: "analytics:read", label: "读取分析数据" },
  { id: "websites:read", label: "读取网站配置" },
  { id: "websites:write", label: "修改网站与分段" },
  { id: "teams:read", label: "读取团队列表" },
] as const;

export interface ApiKeyManagerProps {
  token: string;
}

export function ApiKeyManager({ token }: ApiKeyManagerProps) {
  const [keys, setKeys] = useState<APIKeyItem[]>([]);
  const [name, setName] = useState("");
  const [selectedScopes, setSelectedScopes] = useState<string[]>(["analytics:read", "websites:read"]);
  const [expiresDays, setExpiresDays] = useState<number>(90);
  const [issuedRawKey, setIssuedRawKey] = useState<string>("");
  const [copied, setCopied] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const loadKeys = useCallback(async () => {
    try {
      const res = await listAPIKeys(token);
      setKeys(res.items);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载 API 密钥失败");
    }
  }, [token]);

  useEffect(() => {
    void loadKeys();
  }, [loadKeys]);

  const toggleScope = (scope: string) => {
    setSelectedScopes((prev) => (prev.includes(scope) ? prev.filter((s) => s !== scope) : [...prev, scope]));
  };

  const handleCreate = async () => {
    if (!name.trim() || selectedScopes.length === 0) {
      setError("请填写密钥名称并至少选择一个权限范围");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const issued = await createAPIKey(token, {
        name: name.trim(),
        scopes: selectedScopes,
        expires_in_days: expiresDays,
      });
      setIssuedRawKey(issued.raw_key);
      setName("");
      await loadKeys();
    } catch (err) {
      setError(err instanceof Error ? err.message : "生成 API 密钥失败");
    } finally {
      setBusy(false);
    }
  };

  const handleRevoke = async (keyId: string) => {
    setBusy(true);
    setError(null);
    try {
      await revokeAPIKey(token, keyId);
      await loadKeys();
    } catch (err) {
      setError(err instanceof Error ? err.message : "吊销 API 密钥失败");
    } finally {
      setBusy(false);
    }
  };

  const handleCopy = async () => {
    if (!issuedRawKey) return;
    try {
      await navigator.clipboard.writeText(issuedRawKey);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      // 忽略剪贴板异常。
    }
  };

  return (
    <div className="flex flex-col gap-5">
      <section className="umami-card flex flex-col gap-4 p-5">
        <div>
          <h2 className="text-sm font-semibold text-foreground">创建 API 密钥</h2>
          <p className="mt-0.5 text-xs text-muted">用于自动化脚本、BI 工具或服务端程序通过 Bearer 方式调用统计接口。</p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <input
            aria-label="密钥名称"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="例如：数据仓库同步密钥"
            className="umami-input min-w-[200px] flex-1"
          />
          <select
            aria-label="有效期"
            value={expiresDays}
            onChange={(e) => setExpiresDays(Number(e.target.value))}
            className="umami-select h-9"
          >
            <option value={30}>30 天有效</option>
            <option value={90}>90 天有效</option>
            <option value={365}>365 天有效</option>
          </select>
          <Button size="sm" variant="primary" isDisabled={busy || selectedScopes.length === 0} onPress={() => void handleCreate()}>
            生成密钥
          </Button>
        </div>

        <div className="flex flex-wrap gap-2">
          {ALL_SCOPES.map((sc) => {
            const checked = selectedScopes.includes(sc.id);
            return (
              <button
                key={sc.id}
                type="button"
                onClick={() => toggleScope(sc.id)}
                className={`cursor-pointer rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors ${
                  checked
                    ? "border-accent bg-accent/10 text-accent"
                    : "border-border bg-surface text-muted hover:text-foreground"
                }`}
              >
                {sc.label}
              </button>
            );
          })}
        </div>
      </section>

      {issuedRawKey && (
        <section className="rounded-xl border border-emerald-500/40 bg-emerald-500/10 p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <div className="text-xs font-semibold text-foreground">新密钥已生成（仅展示这一次）</div>
              <div className="mt-0.5 text-[11px] text-muted">请立即复制保存，关闭页面后将无法再次查看完整明文。</div>
            </div>
            <Button size="sm" variant="primary" onPress={() => void handleCopy()}>
              <CopyIcon className="h-3.5 w-3.5" />
              <span>{copied ? "已复制" : "复制密钥"}</span>
            </Button>
          </div>
          <code className="mt-2.5 block overflow-x-auto rounded-lg border border-border bg-surface px-3 py-2 font-mono text-xs text-foreground">
            {issuedRawKey}
          </code>
        </section>
      )}

      {error && (
        <div className="rounded-xl border border-danger/35 bg-danger/10 px-4 py-2.5 text-xs text-danger">{error}</div>
      )}

      <section className="umami-card overflow-hidden">
        <div className="border-b border-border px-5 py-3.5 text-sm font-semibold text-foreground">
          已创建的密钥（{keys.length}）
        </div>
        <div className="divide-y divide-border/70">
          {keys.map((k) => {
            const revoked = Boolean(k.revoked_at);
            return (
              <div key={k.id} className="flex flex-wrap items-center justify-between gap-2 px-5 py-3.5 text-xs">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium text-foreground">{k.name}</span>
                  <code className="rounded bg-surface-secondary px-1.5 py-0.5 font-mono text-muted">{k.key_prefix}…</code>
                  {k.scopes.map((sc) => (
                    <Chip key={sc} color="default" variant="soft" size="sm">
                      <Chip.Label>{sc}</Chip.Label>
                    </Chip>
                  ))}
                  <Chip color={revoked ? "danger" : "success"} variant="soft" size="sm">
                    <Chip.Label>{revoked ? "已吊销" : "有效"}</Chip.Label>
                  </Chip>
                </div>
                {!revoked && (
                  <Button size="sm" variant="tertiary" isDisabled={busy} onPress={() => void handleRevoke(k.id)}>
                    吊销
                  </Button>
                )}
              </div>
            );
          })}
          {keys.length === 0 && (
            <div className="py-12 text-center text-xs text-muted">尚未创建任何 API 密钥</div>
          )}
        </div>
      </section>
    </div>
  );
}
