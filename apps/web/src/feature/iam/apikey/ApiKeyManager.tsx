import { Button, Card, Chip } from "@heroui/react";
import { useCallback, useEffect, useState } from "react";

import {
  type APIKeyItem,
  createAPIKey,
  fetchOverviewStats,
  listAPIKeys,
  revokeAPIKey,
} from "../../../shared/apiClient";

const ALL_SCOPES = [
  { id: "analytics:read", label: "analytics:read（概览与高级报表只读）" },
  { id: "websites:read", label: "websites:read（站点、分段与标注只读）" },
  { id: "websites:write", label: "websites:write（站点与分段/标注写入）" },
  { id: "teams:read", label: "teams:read（团队清单只读）" },
] as const;

export interface ApiKeyManagerProps {
  token: string;
  websiteId: string;
  startAt: string;
  endAt: string;
}

export function ApiKeyManager({ token, websiteId, startAt, endAt }: ApiKeyManagerProps) {
  const [keys, setKeys] = useState<APIKeyItem[]>([]);
  const [name, setName] = useState("BI 自动同步密钥");
  const [selectedScopes, setSelectedScopes] = useState<string[]>(["analytics:read", "websites:read"]);
  const [expiresDays, setExpiresDays] = useState<number>(90);
  const [issuedRawKey, setIssuedRawKey] = useState<string>("");
  const [probeResult, setProbeResult] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const loadKeys = useCallback(async () => {
    try {
      const res = await listAPIKeys(token);
      setKeys(res.items);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载 API Key 列表失败");
    }
  }, [token]);

  useEffect(() => {
    void loadKeys();
  }, [loadKeys]);

  const toggleScope = (scope: string) => {
    setSelectedScopes((prev) => (prev.includes(scope) ? prev.filter((s) => s !== scope) : [...prev, scope]));
  };

  const handleCreate = async () => {
    if (!name.trim() || selectedScopes.length === 0) return;
    setBusy(true);
    setError(null);
    setProbeResult(null);
    try {
      const issued = await createAPIKey(token, {
        name: name.trim(),
        scopes: selectedScopes,
        expires_in_days: expiresDays,
      });
      setIssuedRawKey(issued.raw_key);
      await loadKeys();
    } catch (err) {
      setError(err instanceof Error ? err.message : "签发 API Key 失败");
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
      setError(err instanceof Error ? err.message : "吊销 API Key 失败");
    } finally {
      setBusy(false);
    }
  };

  const handleLiveProbe = async () => {
    if (!issuedRawKey || !websiteId) return;
    setBusy(true);
    setError(null);
    try {
      const res = await fetchOverviewStats(issuedRawKey, websiteId, {
        startAt,
        endAt,
        tz: "Asia/Shanghai",
      });
      setProbeResult(
        `实测通过：使用 Bearer ${issuedRawKey.slice(0, 12)}… 调用 /v1/analytics/overview/me/${websiteId.slice(0, 8)}…/stats 返回 200（精确 UV=${res.visitors}、PV=${res.pageviews}、路由=${res.route_used}）`,
      );
    } catch (err) {
      setProbeResult(`实测拦截：${err instanceof Error ? err.message : "验证未通过"}`);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex flex-col gap-5">
      <Card className="border border-border">
        <Card.Header>
          <Card.Title className="text-base">签发开放生态 Bearer API Key（iam.apikey）</Card.Title>
          <Card.Description>
            密钥格式 umk_&lt;8hex&gt;_&lt;48hex&gt;（192 bit 随机熵），落库仅存 SHA-256 摘要，吊销即时生效且 API Key 会话禁止反向签发新密钥。
          </Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-3">
          <div className="flex flex-col gap-2 sm:flex-row">
            <input
              aria-label="API Key 名称"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="输入密钥用途名称"
              className="flex-1 rounded-lg border border-border bg-surface px-3 py-2 text-sm text-foreground outline-none focus:border-accent"
            />
            <select
              aria-label="有效期天数"
              value={expiresDays}
              onChange={(e) => setExpiresDays(Number(e.target.value))}
              className="rounded-lg border border-border bg-surface px-3 py-2 text-xs text-foreground"
            >
              <option value={30}>30 天有效</option>
              <option value={90}>90 天有效</option>
              <option value={365}>365 天有效</option>
            </select>
            <Button size="sm" variant="primary" isDisabled={busy || selectedScopes.length === 0} onPress={() => void handleCreate()}>
              签发新 API Key
            </Button>
          </div>
          <div className="flex flex-wrap gap-2">
            {ALL_SCOPES.map((sc) => {
              const checked = selectedScopes.includes(sc.id);
              return (
                <Button
                  key={sc.id}
                  size="sm"
                  variant={checked ? "primary" : "secondary"}
                  onPress={() => toggleScope(sc.id)}
                >
                  {sc.label}
                </Button>
              );
            })}
          </div>
        </Card.Content>
      </Card>

      {issuedRawKey && (
        <Card className="border border-success/50 bg-success/5">
          <Card.Header className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
            <div>
              <Card.Title className="text-sm text-success">新密钥已签发（明文仅展示本次）</Card.Title>
              <Card.Description>请立即妥善保存，刷新页面后系统无法再次找回明文。</Card.Description>
            </div>
            {websiteId && (
              <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleLiveProbe()}>
                用此 Key 实测调大盘 API
              </Button>
            )}
          </Card.Header>
          <Card.Content className="flex flex-col gap-2">
            <code className="block overflow-x-auto rounded-lg border border-border bg-surface px-3 py-2 font-mono text-xs text-foreground">
              {issuedRawKey}
            </code>
            {probeResult && (
              <div className="rounded-lg border border-accent/40 bg-accent/10 px-3 py-2 text-xs text-foreground">
                {probeResult}
              </div>
            )}
          </Card.Content>
        </Card>
      )}

      {error && (
        <div className="rounded-xl border border-danger/40 bg-danger/10 px-4 py-2.5 text-xs text-danger">{error}</div>
      )}

      <Card className="border border-border">
        <Card.Header>
          <Card.Title className="text-base">已签发密钥清单（{keys.length}）</Card.Title>
          <Card.Description>点击吊销后，该密钥在下一次 HTTP 请求即刻返回 401 UNAUTHORIZED</Card.Description>
        </Card.Header>
        <Card.Content>
          <div className="divide-y divide-border/60 rounded-lg border border-border">
            {keys.map((k) => {
              const revoked = Boolean(k.revoked_at);
              return (
                <div key={k.id} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2.5 text-xs">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium text-foreground">{k.name}</span>
                    <code className="rounded bg-surface px-1.5 py-0.5 font-mono text-muted">{k.key_prefix}…</code>
                    {k.scopes.map((sc) => (
                      <Chip key={sc} color="accent" variant="soft" size="sm">
                        <Chip.Label>{sc}</Chip.Label>
                      </Chip>
                    ))}
                    <Chip color={revoked ? "danger" : "success"} variant="soft" size="sm">
                      <Chip.Label>{revoked ? "已吊销" : "生效中"}</Chip.Label>
                    </Chip>
                  </div>
                  {!revoked && (
                    <Button size="sm" variant="tertiary" isDisabled={busy} onPress={() => void handleRevoke(k.id)}>
                      立即吊销
                    </Button>
                  )}
                </div>
              );
            })}
            {keys.length === 0 && (
              <div className="p-5 text-center text-xs text-muted">暂未签发任何开放 API Key。</div>
            )}
          </div>
        </Card.Content>
      </Card>
    </div>
  );
}
