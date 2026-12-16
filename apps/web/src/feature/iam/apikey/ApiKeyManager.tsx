import { CodeBlock } from "@heroui-pro/react/code-block";
import {
  Alert,
  Button,
  Card,
  Chip,
  EmptyState,
  Input,
  ListBox,
  ScrollShadow,
  Select,
  Spinner,
  Surface,
  Table,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  toast,
} from "@heroui/react";
import { useCallback, useEffect, useMemo, useState } from "react";

import {
  type APIKeyItem,
  type SystemRole,
  type WebsiteItem,
  createAPIKey,
  listAPIKeys,
  listAdminWebsites,
  listWebsites,
  revokeAPIKey,
} from "../../../shared/apiClient";
import { ConfirmDialog } from "../../../shared/ConfirmDialog";

const BASE_SCOPES = [
  { id: "analytics:read", label: "读取分析数据" },
  { id: "websites:read", label: "读取网站配置" },
  { id: "websites:write", label: "修改网站与分段" },
  { id: "teams:read", label: "读取团队列表" },
] as const;

const ADMIN_INSPECT_SCOPE = {
  id: "admin:analytics:read",
  label: "全站只读巡检（管理员）",
} as const;

const EXPIRES_OPTIONS = [
  { id: "30", label: "30 天有效" },
  { id: "90", label: "90 天有效" },
  { id: "365", label: "365 天有效" },
] as const;

export interface ApiKeyManagerProps {
  token: string;
  userRole: SystemRole;
}

export function ApiKeyManager({ token, userRole }: ApiKeyManagerProps) {
  const isAdmin = userRole === "admin";
  const [keys, setKeys] = useState<APIKeyItem[]>([]);
  const [websites, setWebsites] = useState<WebsiteItem[]>([]);
  const [name, setName] = useState("");
  const [selectedScopes, setSelectedScopes] = useState<string[]>(["analytics:read", "websites:read"]);
  const [websiteScopeMode, setWebsiteScopeMode] = useState<"all" | "selected">("all");
  const [selectedWebsiteIDs, setSelectedWebsiteIDs] = useState<string[]>([]);
  const [expiresDays, setExpiresDays] = useState<number>(90);
  const [issuedRawKey, setIssuedRawKey] = useState<string>("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [revokingKey, setRevokingKey] = useState<APIKeyItem | null>(null);

  const availableScopes = useMemo(
    () => (isAdmin ? [...BASE_SCOPES, ADMIN_INSPECT_SCOPE] : [...BASE_SCOPES]),
    [isAdmin],
  );
  const hasAdminInspectScope = selectedScopes.includes(ADMIN_INSPECT_SCOPE.id);

  const websiteMap = useMemo(() => {
    const m = new Map<string, WebsiteItem>();
    for (const w of websites) {
      m.set(w.ID, w);
    }
    return m;
  }, [websites]);

  const mcpEndpoint = `${window.location.origin}/mcp`;
  const mcpConfigSnippet = JSON.stringify(
    {
      mcpServers: {
        "go-umami": {
          url: mcpEndpoint,
          headers: {
            Authorization: `Bearer ${issuedRawKey || "umk_<YOUR_API_KEY>"}`,
          },
        },
      },
    },
    null,
    2,
  );

  const loadKeys = useCallback(async () => {
    try {
      const res = await listAPIKeys(token);
      setKeys(res.items);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载 API 密钥失败");
    }
  }, [token]);

  const loadWebsites = useCallback(async () => {
    try {
      if (isAdmin) {
        const res = await listAdminWebsites(token, 500, 0);
        setWebsites(res.items);
        return;
      }
      const res = await listWebsites(token);
      setWebsites(res.items);
    } catch {
      try {
        const fallback = await listWebsites(token);
        setWebsites(fallback.items);
      } catch {
        // 站点清单加载失败时保留默认全部可见站点模式，不阻断密钥管理。
      }
    }
  }, [token, isAdmin]);

  useEffect(() => {
    void loadKeys();
    void loadWebsites();
  }, [loadKeys, loadWebsites]);

  const handleCreate = async () => {
    if (!name.trim() || selectedScopes.length === 0) {
      setError("请填写密钥名称并至少选择一个权限范围");
      return;
    }
    if (websiteScopeMode === "selected" && selectedWebsiteIDs.length === 0) {
      setError("已选择「仅限指定站点」，请至少勾选一个目标站点");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const issued = await createAPIKey(token, {
        name: name.trim(),
        scopes: selectedScopes,
        website_ids: websiteScopeMode === "selected" ? selectedWebsiteIDs : undefined,
        expires_in_days: expiresDays,
      });
      setIssuedRawKey(issued.raw_key);
      setName("");
      setWebsiteScopeMode("all");
      setSelectedWebsiteIDs([]);
      toast.success(`已生成 API 密钥「${issued.key.name}」`, {
        description: "请立即复制保存完整明文密钥。",
      });
      await loadKeys();
    } catch (err) {
      setError(err instanceof Error ? err.message : "生成 API 密钥失败");
    } finally {
      setBusy(false);
    }
  };

  const confirmRevoke = async () => {
    if (!revokingKey) return;
    const target = revokingKey;
    setBusy(true);
    setError(null);
    try {
      await revokeAPIKey(token, target.id);
      setRevokingKey(null);
      toast.success(`已吊销 API 密钥「${target.name}」`);
      await loadKeys();
    } catch (err) {
      setError(err instanceof Error ? err.message : "吊销 API 密钥失败");
    } finally {
      setBusy(false);
    }
  };

  const renderWebsiteScopeCell = (k: APIKeyItem) => {
    const ids = k.website_ids ?? [];
    const hasAdminScope = k.scopes.includes(ADMIN_INSPECT_SCOPE.id);
    if (ids.length === 0) {
      return (
        <Chip color={hasAdminScope ? "warning" : "default"} variant="soft" size="sm">
          <Chip.Label>{hasAdminScope ? "全平台托管站点" : "全部可见站点"}</Chip.Label>
        </Chip>
      );
    }
    const labels = ids.map((id) => {
      const site = websiteMap.get(id);
      return site ? `${site.Name} (${site.Domain})` : id.slice(0, 8) + "…";
    });
    return (
      <Tooltip delay={150}>
        <Tooltip.Trigger>
          <span className="inline-flex cursor-default">
            <Chip color="accent" variant="soft" size="sm">
              <Chip.Label>限定 {ids.length} 个站点</Chip.Label>
            </Chip>
          </span>
        </Tooltip.Trigger>
        <Tooltip.Content className="max-w-xs text-xs">
          <div className="flex flex-col gap-0.5">
            {labels.slice(0, 8).map((item) => (
              <span key={item} className="truncate">
                {item}
              </span>
            ))}
            {labels.length > 8 && <span className="text-muted">另有 {labels.length - 8} 个站点…</span>}
          </div>
        </Tooltip.Content>
      </Tooltip>
    );
  };

  return (
    <div className="flex flex-col gap-5">
      <Card>
        <Card.Header>
          <Card.Title className="text-sm">创建 API 密钥</Card.Title>
          <Card.Description>用于自动化脚本、BI 工具或 AI Agent（MCP 只读运营分析）通过 Bearer 方式调用统计接口。</Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-4">
          <div className="flex flex-wrap items-center gap-2">
            <TextField
              aria-label="密钥名称"
              variant="secondary"
              value={name}
              onChange={setName}
              className="min-w-[200px] flex-1"
            >
              <Input placeholder="例如：运营复盘 AI 助手只读密钥" />
            </TextField>

            <Select
              aria-label="有效期"
              variant="secondary"
              value={String(expiresDays)}
              onChange={(k) => k != null && setExpiresDays(Number(k))}
              className="w-32"
            >
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  {EXPIRES_OPTIONS.map((opt) => (
                    <ListBox.Item key={opt.id} id={opt.id} textValue={opt.label}>
                      {opt.label}
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  ))}
                </ListBox>
              </Select.Popover>
            </Select>

            <Button
              size="sm"
              variant="primary"
              isDisabled={
                busy ||
                selectedScopes.length === 0 ||
                (websiteScopeMode === "selected" && selectedWebsiteIDs.length === 0)
              }
              onPress={() => void handleCreate()}
            >
              {busy && <Spinner size="sm" color="current" />}
              <span>生成密钥</span>
            </Button>
          </div>

          <div className="flex flex-col gap-2">
            <span className="text-xs font-medium text-muted">权限范围</span>
            <ToggleButtonGroup
              size="sm"
              isDetached
              selectionMode="multiple"
              selectedKeys={new Set(selectedScopes)}
              onSelectionChange={(keys) => setSelectedScopes([...keys].map(String))}
              className="flex-wrap justify-start"
            >
              {availableScopes.map((sc) => (
                <ToggleButton key={sc.id} id={sc.id}>
                  {sc.label}
                </ToggleButton>
              ))}
            </ToggleButtonGroup>
          </div>

          {hasAdminInspectScope && (
            <Alert status="warning">
              <Alert.Indicator />
              <Alert.Content>
                <Alert.Title>已开启管理员全站只读巡检（admin:analytics:read）</Alert.Title>
                <Alert.Description>
                  此密钥可跨租户只读查看本实例全部托管站点的聚合统计数据（不授予任何写操作权限，也不泄露其他用户邮箱或凭据）；若仅需巡检部分站点，建议配合下方「仅限指定站点」收敛范围。
                </Alert.Description>
              </Alert.Content>
            </Alert>
          )}

          <div className="flex flex-col gap-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-medium text-muted">授权站点范围</span>
              <ToggleButtonGroup
                size="sm"
                selectionMode="single"
                disallowEmptySelection
                selectedKeys={new Set([websiteScopeMode])}
                onSelectionChange={(keys) => {
                  const first = [...keys][0];
                  if (first === "all" || first === "selected") {
                    setWebsiteScopeMode(first);
                  }
                }}
              >
                <ToggleButton id="all">
                  {hasAdminInspectScope ? "全平台托管站点（默认）" : "全部可见站点（默认）"}
                </ToggleButton>
                <ToggleButton id="selected">仅限指定站点</ToggleButton>
              </ToggleButtonGroup>
            </div>

            {websiteScopeMode === "selected" && (
              <Surface variant="secondary" className="flex flex-col gap-2.5 rounded-xl p-3">
                <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted">
                  <span>
                    已勾选 <strong className="text-foreground">{selectedWebsiteIDs.length}</strong> / {websites.length} 个站点（运行时与账号实时权限取交集）
                  </span>
                  <div className="flex items-center gap-1.5">
                    <Button
                      size="sm"
                      variant="ghost"
                      isDisabled={websites.length === 0}
                      onPress={() => setSelectedWebsiteIDs(websites.slice(0, 100).map((w) => w.ID))}
                    >
                      全选
                    </Button>
                    <Button
                      size="sm"
                      variant="ghost"
                      isDisabled={selectedWebsiteIDs.length === 0}
                      onPress={() => setSelectedWebsiteIDs([])}
                    >
                      清空
                    </Button>
                  </div>
                </div>

                {websites.length === 0 ? (
                  <p className="py-3 text-center text-xs text-muted">当前暂无可选站点</p>
                ) : (
                  <ScrollShadow className="max-h-44 pr-1">
                    <ToggleButtonGroup
                      size="sm"
                      isDetached
                      selectionMode="multiple"
                      selectedKeys={new Set(selectedWebsiteIDs)}
                      onSelectionChange={(keys) => setSelectedWebsiteIDs([...keys].map(String))}
                      className="flex-wrap justify-start"
                    >
                      {websites.map((site) => (
                        <ToggleButton key={site.ID} id={site.ID}>
                          <span>{site.Name}</span>
                          <span className="ml-1 font-mono text-[11px] opacity-70">{site.Domain}</span>
                        </ToggleButton>
                      ))}
                    </ToggleButtonGroup>
                  </ScrollShadow>
                )}
              </Surface>
            )}
          </div>
        </Card.Content>
      </Card>

      {issuedRawKey && (
        <Alert status="success">
          <Alert.Indicator />
          <Alert.Content className="flex w-full flex-col gap-2.5">
            <div>
              <Alert.Title>新密钥已生成（仅展示这一次）</Alert.Title>
              <Alert.Description>请立即复制保存，关闭页面后将无法再次查看完整明文。</Alert.Description>
            </div>
            <CodeBlock className="my-0">
              <CodeBlock.Header>
                <span className="text-xs font-medium text-muted">Bearer API 密钥明文</span>
                <CodeBlock.CopyButton code={issuedRawKey} aria-label="复制 API 密钥" />
              </CodeBlock.Header>
              <CodeBlock.Code code={issuedRawKey} language="plaintext" />
            </CodeBlock>
          </Alert.Content>
        </Alert>
      )}

      {error && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{error}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      <div className="flex flex-col gap-3">
        <div className="flex items-center justify-between">
          <h2 className="text-sm font-semibold text-foreground">已创建的密钥（{keys.length}）</h2>
        </div>

        {keys.length === 0 ? (
          <Card>
            <Card.Content>
              <EmptyState className="py-12 text-center text-xs text-muted">尚未创建任何 API 密钥</EmptyState>
            </Card.Content>
          </Card>
        ) : (
          <Table>
            <Table.ScrollContainer>
              <Table.Content aria-label="已创建的 API 密钥列表">
                <Table.Header>
                  <Table.Column isRowHeader className="whitespace-nowrap">密钥名称</Table.Column>
                  <Table.Column className="whitespace-nowrap">前缀</Table.Column>
                  <Table.Column className="whitespace-nowrap">授权站点</Table.Column>
                  <Table.Column>权限范围</Table.Column>
                  <Table.Column className="whitespace-nowrap">状态</Table.Column>
                  <Table.Column className="whitespace-nowrap text-right">操作</Table.Column>
                </Table.Header>
                <Table.Body>
                  {keys.map((k) => {
                    const revoked = Boolean(k.revoked_at);
                    return (
                      <Table.Row key={k.id} id={k.id}>
                        <Table.Cell className="text-xs font-medium text-foreground">{k.name}</Table.Cell>
                        <Table.Cell className="whitespace-nowrap">
                          <Surface variant="secondary" className="inline-block rounded px-1.5 py-0.5 font-mono text-xs text-muted">
                            {k.key_prefix}…
                          </Surface>
                        </Table.Cell>
                        <Table.Cell className="whitespace-nowrap">{renderWebsiteScopeCell(k)}</Table.Cell>
                        <Table.Cell>
                          <div className="flex flex-wrap items-center gap-1.5">
                            {k.scopes.map((sc) => (
                              <Chip
                                key={sc}
                                color={sc === ADMIN_INSPECT_SCOPE.id ? "warning" : "default"}
                                variant="soft"
                                size="sm"
                              >
                                <Chip.Label className="font-mono text-[11px]">{sc}</Chip.Label>
                              </Chip>
                            ))}
                          </div>
                        </Table.Cell>
                        <Table.Cell className="whitespace-nowrap">
                          <Chip color={revoked ? "danger" : "success"} variant="soft" size="sm">
                            <Chip.Label>{revoked ? "已吊销" : "有效"}</Chip.Label>
                          </Chip>
                        </Table.Cell>
                        <Table.Cell className="whitespace-nowrap text-right">
                          {revoked ? (
                            <span className="text-xs text-muted">—</span>
                          ) : (
                            <Button size="sm" variant="danger-soft" isDisabled={busy} onPress={() => setRevokingKey(k)}>
                              吊销
                            </Button>
                          )}
                        </Table.Cell>
                      </Table.Row>
                    );
                  })}
                </Table.Body>
              </Table.Content>
            </Table.ScrollContainer>
          </Table>
        )}
      </div>

      <Card>
        <Card.Header className="gap-1.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Card.Title className="text-sm">AI Agent 运营分析接入（MCP）</Card.Title>
            <Chip color="accent" variant="soft" size="sm">
              <Chip.Label className="font-mono text-[11px]">POST /mcp</Chip.Label>
            </Chip>
          </div>
          <Card.Description>
            通过统一无状态 Streamable HTTP 入口接入 Claude、Cursor、Kettu、Dify 等客户端，内置 10 个只读运营分析工具与 3 个复盘 Prompts（需勾选{" "}
            <span className="font-mono text-foreground">analytics:read</span> 与{" "}
            <span className="font-mono text-foreground">websites:read</span>；支持按需限定指定站点
            {isAdmin && (
              <>
                ，亦可显式勾选 <span className="font-mono text-foreground">admin:analytics:read</span> 执行全平台只读巡检
              </>
            )}
            ）。
          </Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-3">
          <CodeBlock className="my-0">
            <CodeBlock.Header>
              <span className="text-xs font-medium text-muted">
                {issuedRawKey ? "MCP 客户端配置（已自动填入刚生成的明文密钥）" : "MCP 客户端配置模板（将占位符替换为明文 API 密钥）"}
              </span>
              <CodeBlock.CopyButton code={mcpConfigSnippet} aria-label="复制 MCP 接入配置" />
            </CodeBlock.Header>
            <CodeBlock.Code code={mcpConfigSnippet} language="json" />
          </CodeBlock>
        </Card.Content>
      </Card>

      <ConfirmDialog
        isOpen={Boolean(revokingKey)}
        title="确认吊销 API 密钥"
        description={
          revokingKey
            ? `吊销后，使用密钥「${revokingKey.name}」（${revokingKey.key_prefix}…）的自动化脚本和外部服务将立即被拒绝访问，此操作不可恢复。`
            : ""
        }
        confirmLabel="确认吊销"
        isPending={busy}
        onConfirm={confirmRevoke}
        onClose={() => setRevokingKey(null)}
      />
    </div>
  );
}
