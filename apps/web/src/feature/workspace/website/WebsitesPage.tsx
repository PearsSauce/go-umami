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
  SearchField,
  Select,
  Spinner,
  Surface,
  Table,
  TextField,
  Tooltip,
} from "@heroui/react";
import { type FormEvent, useMemo, useState } from "react";

import { createWebsite, type SystemRole, type WebsiteItem } from "../../../shared/apiClient";
import { TIMEZONE_OPTIONS } from "../../../shared/dateRange";
import { CodeIcon, CopyIcon, GlobeIcon, PlusIcon, SettingsIcon } from "../../../shared/icons";

export interface WebsitesPageProps {
  token: string;
  userRole: SystemRole;
  websites: WebsiteItem[];
  onRefresh: () => Promise<void>;
  onOpenWebsite: (websiteId: string, tab?: "overview" | "settings") => void;
}

export function WebsitesPage({ token, userRole, websites, onRefresh, onOpenWebsite }: WebsitesPageProps) {
  const [query, setQuery] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [codeModalSite, setCodeModalSite] = useState<WebsiteItem | null>(null);
  const [copied, setCopied] = useState(false);

  const [name, setName] = useState("");
  const [domain, setDomain] = useState("");
  const [timezone, setTimezone] = useState("Asia/Shanghai");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const canWrite = userRole !== "view-only";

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
      <div className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-foreground">网站</h1>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <SearchField
            aria-label="搜索网站"
            value={query}
            onChange={setQuery}
            variant="secondary"
            className="w-60"
          >
            <SearchField.Group>
              <SearchField.SearchIcon />
              <SearchField.Input placeholder="搜索网站或域名..." />
              <SearchField.ClearButton />
            </SearchField.Group>
          </SearchField>

          {canWrite && (
            <Button
              variant="primary"
              size="sm"
              onPress={() => {
                setError(null);
                setCreateOpen(true);
              }}
              className="h-9 px-4"
            >
              <PlusIcon className="h-4 w-4" />
              <span>添加网站</span>
            </Button>
          )}
        </div>
      </div>

      {filtered.length === 0 ? (
        <Card>
          <Card.Content>
            <EmptyState className="flex flex-col items-center justify-center gap-3 px-6 py-16 text-center">
              <Surface variant="secondary" className="flex h-12 w-12 items-center justify-center rounded-2xl text-muted">
                <GlobeIcon className="h-5 w-5" />
              </Surface>
              <div className="text-sm font-semibold text-foreground">
                {websites.length === 0 ? "还没有配置任何网站" : "未找到匹配的网站"}
              </div>
              <p className="max-w-sm text-xs text-muted">
                {websites.length === 0
                  ? canWrite
                    ? "添加一个网站并嵌入一行轻量级跟踪脚本，即可开始实时统计访问量与访客。"
                    : "当前账号暂无可见网站，请等待管理员或团队将站点授权给您。"
                  : "尝试修改搜索关键词，或清空搜索查看全部网站。"}
              </p>
              {websites.length === 0 && canWrite && (
                <Button variant="primary" size="sm" onPress={() => setCreateOpen(true)} className="mt-1">
                  添加第一个网站
                </Button>
              )}
            </EmptyState>
          </Card.Content>
        </Card>
      ) : (
        <Table>
          <Table.ScrollContainer>
            <Table.Content aria-label="网站列表">
              <Table.Header>
                <Table.Column isRowHeader>名称</Table.Column>
                <Table.Column>域名</Table.Column>
                <Table.Column>时区</Table.Column>
                <Table.Column>归属</Table.Column>
                <Table.Column className="text-right">操作</Table.Column>
              </Table.Header>
              <Table.Body>
                {filtered.map((site) => (
                  <Table.Row key={site.ID} id={site.ID}>
                    <Table.Cell>
                      <Button
                        variant="ghost"
                        onPress={() => onOpenWebsite(site.ID, "overview")}
                        className="h-auto justify-start gap-3 px-1.5 py-1 text-left"
                      >
                        <Surface
                          variant="secondary"
                          className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl text-muted"
                        >
                          <GlobeIcon className="h-4 w-4" />
                        </Surface>
                        <span className="flex flex-col">
                          <span className="font-medium text-foreground">{site.Name}</span>
                          {site.ShareID && <span className="text-[11px] font-normal text-muted">已开启公开分享</span>}
                        </span>
                      </Button>
                    </Table.Cell>
                    <Table.Cell>
                      <Link
                        href={`https://${site.Domain}`}
                        target="_blank"
                        rel="noreferrer"
                        className="text-sm text-muted hover:text-foreground"
                      >
                        {site.Domain}
                        <Link.Icon />
                      </Link>
                    </Table.Cell>
                    <Table.Cell>
                      <span className="text-xs text-muted">{site.ReportTimezone || "UTC"}</span>
                    </Table.Cell>
                    <Table.Cell>
                      <Chip color={site.TeamID ? "accent" : "default"} variant="soft" size="sm">
                        <Chip.Label>{site.TeamID ? "团队" : "个人"}</Chip.Label>
                      </Chip>
                    </Table.Cell>
                    <Table.Cell>
                      <div className="flex items-center justify-end gap-2">
                        <Button size="sm" variant="secondary" onPress={() => setCodeModalSite(site)}>
                          <CodeIcon className="h-3.5 w-3.5" />
                          <span>跟踪代码</span>
                        </Button>
                        <Tooltip delay={0}>
                          <Button
                            isIconOnly
                            size="sm"
                            variant="secondary"
                            onPress={() => onOpenWebsite(site.ID, "settings")}
                            aria-label={`编辑 ${site.Name} 设置`}
                          >
                            <SettingsIcon className="h-3.5 w-3.5" />
                          </Button>
                          <Tooltip.Content>
                            <p>网站设置</p>
                          </Tooltip.Content>
                        </Tooltip>
                        <Button size="sm" variant="primary" onPress={() => onOpenWebsite(site.ID, "overview")}>
                          查看
                        </Button>
                      </div>
                    </Table.Cell>
                  </Table.Row>
                ))}
              </Table.Body>
            </Table.Content>
          </Table.ScrollContainer>
        </Table>
      )}

      {/* 添加网站弹窗（HeroUI Modal 原生入场/退场动效） */}
      <Modal.Backdrop isOpen={createOpen} onOpenChange={setCreateOpen}>
        <Modal.Container size="md">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>添加网站</Modal.Heading>
            </Modal.Header>
            <Form onSubmit={(e) => void handleCreate(e)}>
              <Modal.Body className="flex flex-col gap-4">
                <TextField fullWidth variant="secondary" value={name} onChange={setName} isRequired>
                  <Label>名称</Label>
                  <Input placeholder="例如：我的博客" />
                </TextField>

                <TextField fullWidth variant="secondary" value={domain} onChange={setDomain} isRequired>
                  <Label>域名</Label>
                  <Input placeholder="例如：example.com" />
                </TextField>

                <Select
                  fullWidth
                  variant="secondary"
                  value={timezone}
                  onChange={(k) => k != null && setTimezone(String(k))}
                >
                  <Label>报表时区</Label>
                  <Select.Trigger>
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      {TIMEZONE_OPTIONS.map((tz) => (
                        <ListBox.Item key={tz.id} id={tz.id} textValue={tz.label}>
                          {tz.label}
                          <ListBox.ItemIndicator />
                        </ListBox.Item>
                      ))}
                    </ListBox>
                  </Select.Popover>
                </Select>

                {error && (
                  <Alert status="danger">
                    <Alert.Indicator />
                    <Alert.Content>
                      <Alert.Description>{error}</Alert.Description>
                    </Alert.Content>
                  </Alert>
                )}
              </Modal.Body>
              <Modal.Footer>
                <Button type="button" size="sm" variant="secondary" onPress={() => setCreateOpen(false)}>
                  取消
                </Button>
                <Button type="submit" size="sm" variant="primary" isDisabled={saving}>
                  {saving && <Spinner size="sm" color="current" />}
                  <span>{saving ? "保存中..." : "保存"}</span>
                </Button>
              </Modal.Footer>
            </Form>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {/* 跟踪代码弹窗 */}
      <Modal.Backdrop
        isOpen={Boolean(codeModalSite)}
        onOpenChange={(open) => {
          if (!open) setCodeModalSite(null);
        }}
      >
        <Modal.Container size="lg">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            {codeModalSite && (
              <>
                <Modal.Header>
                  <Modal.Heading>跟踪代码 · {codeModalSite.Name}</Modal.Heading>
                  <p className="mt-1 text-xs text-muted">
                    将以下代码添加到网站的 <code className="font-mono">&lt;head&gt;</code> 标签中即可开始采集统计
                  </p>
                </Modal.Header>
                <Modal.Body className="flex flex-col gap-3">
                  <Surface variant="secondary" className="overflow-x-auto rounded-xl p-4">
                    <pre className="font-mono text-xs leading-relaxed text-foreground">
                      {buildTrackingScript(codeModalSite)}
                    </pre>
                  </Surface>
                  <div className="font-mono text-[11px] text-muted">ID: {codeModalSite.ID}</div>
                </Modal.Body>
                <Modal.Footer>
                  <Button size="sm" variant="secondary" onPress={() => setCodeModalSite(null)}>
                    关闭
                  </Button>
                  <Button size="sm" variant="primary" onPress={() => void handleCopyScript(codeModalSite)}>
                    <CopyIcon className="h-3.5 w-3.5" />
                    <span>{copied ? "已复制" : "复制代码"}</span>
                  </Button>
                </Modal.Footer>
              </>
            )}
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </div>
  );
}
