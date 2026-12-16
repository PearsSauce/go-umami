import { CodeBlock } from "@heroui-pro/react/code-block";
import {
  Alert,
  Button,
  Card,
  Chip,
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
import { useCallback, useEffect, useState } from "react";

import { type APIKeyItem, createAPIKey, listAPIKeys, revokeAPIKey } from "../../../shared/apiClient";
import { ConfirmDialog } from "../../../shared/ConfirmDialog";

const ALL_SCOPES = [
  { id: "analytics:read", label: "读取分析数据" },
  { id: "websites:read", label: "读取网站配置" },
  { id: "websites:write", label: "修改网站与分段" },
  { id: "teams:read", label: "读取团队列表" },
] as const;

const EXPIRES_OPTIONS = [
  { id: "30", label: "30 天有效" },
  { id: "90", label: "90 天有效" },
  { id: "365", label: "365 天有效" },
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
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [revokingKey, setRevokingKey] = useState<APIKeyItem | null>(null);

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

  return (
    <div className="flex flex-col gap-5">
      <Card>
        <Card.Header>
          <Card.Title className="text-sm">创建 API 密钥</Card.Title>
          <Card.Description>用于自动化脚本、BI 工具或服务端程序通过 Bearer 方式调用统计接口。</Card.Description>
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
              <Input placeholder="例如：数据仓库同步密钥" />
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
              isDisabled={busy || selectedScopes.length === 0}
              onPress={() => void handleCreate()}
            >
              {busy && <Spinner size="sm" color="current" />}
              <span>生成密钥</span>
            </Button>
          </div>

          <ToggleButtonGroup
            size="sm"
            isDetached
            selectionMode="multiple"
            selectedKeys={new Set(selectedScopes)}
            onSelectionChange={(keys) => setSelectedScopes([...keys].map(String))}
            className="flex-wrap"
          >
            {ALL_SCOPES.map((sc) => (
              <ToggleButton key={sc.id} id={sc.id}>
                {sc.label}
              </ToggleButton>
            ))}
          </ToggleButtonGroup>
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
                        <Table.Cell>
                          <div className="flex flex-wrap items-center gap-1.5">
                            {k.scopes.map((sc) => (
                              <Chip key={sc} color="default" variant="soft" size="sm">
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
