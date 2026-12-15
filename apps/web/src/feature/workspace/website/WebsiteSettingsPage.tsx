import { CodeBlock } from "@heroui-pro/react/code-block";
import {
  Alert,
  AlertDialog,
  Button,
  Card,
  Chip,
  Form,
  Input,
  Label,
  Link,
  ListBox,
  Select,
  Separator,
  Spinner,
  Surface,
  Switch,
  TextField,
  toast,
} from "@heroui/react";
import { type FormEvent, useEffect, useMemo, useState } from "react";

import {
  deleteWebsite,
  resetWebsiteData,
  sendLiveBeaconEvent,
  type SystemRole,
  updateWebsite,
  updateWebsiteShare,
  type WebsiteItem,
} from "../../../shared/apiClient";
import { copyToClipboard } from "../../../shared/clipboard";
import { formatDateTime, TIMEZONE_OPTIONS } from "../../../shared/dateRange";
import { CopyIcon, RefreshIcon, TrashIcon } from "../../../shared/icons";

export interface WebsiteSettingsPageProps {
  token: string;
  userRole: SystemRole;
  website: WebsiteItem;
  onWebsiteUpdated: (updated: WebsiteItem) => void;
  onWebsiteDeleted: (websiteId: string) => void;
}

export function WebsiteSettingsPage({
  token,
  userRole,
  website,
  onWebsiteUpdated,
  onWebsiteDeleted,
}: WebsiteSettingsPageProps) {
  const [name, setName] = useState(website.Name);
  const [domain, setDomain] = useState(website.Domain);
  const [reportTimezone, setReportTimezone] = useState(website.ReportTimezone || "UTC");
  const [savingInfo, setSavingInfo] = useState(false);

  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [shareBusy, setShareBusy] = useState(false);
  const [testBusy, setTestBusy] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [deleteConfirmText, setDeleteConfirmText] = useState("");
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [resetOpen, setResetOpen] = useState(false);
  const [resetConfirmText, setResetConfirmText] = useState("");
  const [resetBusy, setResetBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const canWrite = userRole !== "view-only";

  useEffect(() => {
    setName(website.Name);
    setDomain(website.Domain);
    setReportTimezone(website.ReportTimezone || "UTC");
    setDeleteConfirmText("");
    setResetConfirmText("");
    setError(null);
  }, [website.ID, website.Name, website.Domain, website.ReportTimezone]);

  const timezoneChoices = useMemo(() => {
    const current = website.ReportTimezone || "UTC";
    if (TIMEZONE_OPTIONS.some((tz) => tz.id === current)) {
      return TIMEZONE_OPTIONS;
    }
    return [{ id: current, label: current }, ...TIMEZONE_OPTIONS];
  }, [website.ReportTimezone]);

  const normalizedDomain = domain.trim().replace(/^https?:\/\//i, "").replace(/\/+$/, "");
  const hasInfoChanges =
    name.trim() !== website.Name ||
    normalizedDomain !== website.Domain ||
    reportTimezone !== (website.ReportTimezone || "UTC");

  const origin = window.location.origin;
  const baseScript = `<script defer src="${origin}/script.js" data-website-id="${website.ID}"></script>`;
  const experienceScript = `<script defer src="${origin}/recorder.js" data-website-id="${website.ID}"></script>\n<script defer src="${origin}/recorder-heatmap.js" data-website-id="${website.ID}"></script>`;
  const shareUrl = website.ShareID ? `${origin}/share/${website.ShareID}` : "";

  const copyText = async (id: string, value: string, label: string) => {
    const ok = await copyToClipboard(value, label);
    if (ok) {
      setCopiedId(id);
      window.setTimeout(() => setCopiedId(null), 1800);
    }
  };

  const handleSaveInfo = async (e: FormEvent) => {
    e.preventDefault();
    if (!canWrite) return;
    if (!name.trim() || !normalizedDomain) {
      setError("请填写有效的网站名称与域名");
      return;
    }
    setSavingInfo(true);
    setError(null);
    try {
      const updated = await updateWebsite(token, website.ID, {
        name: name.trim(),
        domain: normalizedDomain,
        report_timezone: reportTimezone,
      });
      onWebsiteUpdated(updated);
      toast.success("网站基本信息已保存");
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存网站基本信息失败");
    } finally {
      setSavingInfo(false);
    }
  };

  const handleToggleShare = async (nextEnabled: boolean) => {
    if (!canWrite) return;
    setShareBusy(true);
    setError(null);
    try {
      const updated = await updateWebsiteShare(token, website.ID, nextEnabled);
      onWebsiteUpdated(updated);
      toast.success(updated.ShareID ? "已开启公开分享链接" : "已关闭公开分享链接");
    } catch (err) {
      setError(err instanceof Error ? err.message : "更新公开分享设置失败");
    } finally {
      setShareBusy(false);
    }
  };

  const handleSendTestEvent = async () => {
    setTestBusy(true);
    setError(null);
    try {
      await sendLiveBeaconEvent(website.ID, `/verify?t=${Date.now() % 10000}`);
      toast.success("已发送测试页面访问", {
        description: "数秒后可在站点概览与实时监控中查看记录。",
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "发送测试访问失败");
    } finally {
      setTestBusy(false);
    }
  };

  const handleConfirmDelete = async () => {
    if (!canWrite || deleteConfirmText.trim() !== website.Name) return;
    setDeleteBusy(true);
    setError(null);
    try {
      await deleteWebsite(token, website.ID);
      setDeleteOpen(false);
      toast.success(`已删除网站「${website.Name}」`);
      onWebsiteDeleted(website.ID);
    } catch (err) {
      setError(err instanceof Error ? err.message : "删除网站失败");
    } finally {
      setDeleteBusy(false);
    }
  };

  const handleConfirmReset = async () => {
    if (!canWrite || resetConfirmText.trim() !== website.Name) return;
    setResetBusy(true);
    setError(null);
    try {
      const updated = await resetWebsiteData(token, website.ID);
      setResetOpen(false);
      setResetConfirmText("");
      onWebsiteUpdated(updated);
      toast.success(`已清空「${website.Name}」的全部统计数据`, {
        description: "Website ID、公开分享链接与跟踪代码已原样保留。",
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "重置站点统计数据失败");
    } finally {
      setResetBusy(false);
    }
  };

  return (
    <div className="flex flex-col gap-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-foreground">网站设置</h1>
        <p className="mt-0.5 text-xs text-muted">
          {website.Name} · {website.Domain}
        </p>
      </div>

      {error && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{error}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      <Card>
        <Card.Header>
          <Card.Title className="text-base">基本信息</Card.Title>
          <Card.Description>
            修改网站名称、主域名或主报表时区；主报表时区决定自然日精确 UV 位图边界
          </Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-4">
          <Form onSubmit={(e) => void handleSaveInfo(e)} className="flex flex-col gap-4">
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
              <TextField
                fullWidth
                variant="secondary"
                value={name}
                onChange={setName}
                isRequired
                isDisabled={!canWrite || savingInfo}
              >
                <Label>网站名称</Label>
                <Input placeholder="例如：官方网站" />
              </TextField>

              <TextField
                fullWidth
                variant="secondary"
                value={domain}
                onChange={setDomain}
                isRequired
                isDisabled={!canWrite || savingInfo}
              >
                <Label>主域名</Label>
                <Input placeholder="例如：example.com" />
              </TextField>

              <Select
                fullWidth
                variant="secondary"
                value={reportTimezone}
                onChange={(k) => k != null && setReportTimezone(String(k))}
                isDisabled={!canWrite || savingInfo}
              >
                <Label>主报表时区</Label>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    {timezoneChoices.map((tz) => (
                      <ListBox.Item key={tz.id} id={tz.id} textValue={tz.label}>
                        {tz.label}
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                    ))}
                  </ListBox>
                </Select.Popover>
              </Select>
            </div>

            {canWrite && (
              <div className="flex items-center justify-end gap-2">
                {hasInfoChanges && (
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    isDisabled={savingInfo}
                    onPress={() => {
                      setName(website.Name);
                      setDomain(website.Domain);
                      setReportTimezone(website.ReportTimezone || "UTC");
                    }}
                  >
                    还原
                  </Button>
                )}
                <Button type="submit" size="sm" variant="primary" isDisabled={!hasInfoChanges || savingInfo}>
                  {savingInfo && <Spinner size="sm" color="current" />}
                  <span>{savingInfo ? "保存中..." : "保存修改"}</span>
                </Button>
              </div>
            )}
          </Form>

          <Separator />

          <Surface variant="secondary" className="flex flex-wrap items-center justify-between gap-2 rounded-xl px-4 py-2.5">
            <div>
              <span className="text-xs text-muted">Website ID：</span>
              <code className="font-mono text-xs text-foreground">{website.ID}</code>
            </div>
            <Button size="sm" variant="secondary" onPress={() => void copyText("id", website.ID, "Website ID 已复制")}>
              <CopyIcon className="h-3.5 w-3.5" />
              <span>{copiedId === "id" ? "已复制" : "复制"}</span>
            </Button>
          </Surface>
        </Card.Content>
      </Card>

      <Card>
        <Card.Header>
          <Card.Title className="text-base">跟踪代码</Card.Title>
          <Card.Description>
            将以下脚本嵌入网站 <code className="font-mono">&lt;head&gt;</code> 标签内即可自动采集浏览量、访客与自定义事件
          </Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-4">
          <CodeBlock className="my-0">
            <CodeBlock.Header>
              <span className="text-xs font-medium text-muted">基础统计脚本（轻量级 · HTML）</span>
              <CodeBlock.CopyButton code={baseScript} aria-label="复制基础统计脚本" />
            </CodeBlock.Header>
            <CodeBlock.Code code={baseScript} language="html" />
          </CodeBlock>

          <CodeBlock className="my-0">
            <CodeBlock.Header>
              <span className="text-xs font-medium text-muted">体验扩展脚本（含录屏、点击热图与前端错误 · HTML）</span>
              <CodeBlock.CopyButton code={experienceScript} aria-label="复制体验扩展脚本" />
            </CodeBlock.Header>
            <CodeBlock.Code code={experienceScript} language="html" />
          </CodeBlock>

          <Separator />

          <div className="flex items-center justify-between">
            <span className="text-xs text-muted">想要验证采集链路是否正常？可发送一条测试页面访问。</span>
            <Button size="sm" variant="secondary" isDisabled={testBusy} onPress={() => void handleSendTestEvent()}>
              {testBusy && <Spinner size="sm" color="current" />}
              <span>{testBusy ? "发送中..." : "发送测试访问"}</span>
            </Button>
          </div>
        </Card.Content>
      </Card>

      <Card>
        <Card.Content className="flex flex-col gap-4 py-5">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <div className="flex items-center gap-2">
                <h2 className="text-base font-semibold text-foreground">公开分享链接</h2>
                <Chip color={website.ShareID ? "success" : "default"} variant="soft" size="sm">
                  <Chip.Label>{website.ShareID ? "已开启" : "已关闭"}</Chip.Label>
                </Chip>
              </div>
              <p className="mt-1 text-xs text-muted">
                开启后，任何人可通过只读链接查看本网站的访问趋势、热门页面与 2D/3D 访客地理分布，无需登录账号。
              </p>
            </div>
            <Switch
              isSelected={Boolean(website.ShareID)}
              isDisabled={!canWrite || shareBusy}
              onChange={(selected) => void handleToggleShare(selected)}
              aria-label="公开分享开关"
            >
              <Switch.Content>
                <Switch.Control>
                  <Switch.Thumb />
                </Switch.Control>
              </Switch.Content>
            </Switch>
          </div>

          {shareUrl && (
            <Surface variant="secondary" className="flex flex-wrap items-center justify-between gap-2 rounded-xl px-4 py-2.5">
              <Link href={shareUrl} target="_blank" rel="noreferrer" className="font-mono text-xs text-accent">
                {shareUrl}
                <Link.Icon />
              </Link>
              <Button size="sm" variant="secondary" onPress={() => void copyText("share", shareUrl, "公开分享链接已复制")}>
                <CopyIcon className="h-3.5 w-3.5" />
                <span>{copiedId === "share" ? "已复制" : "复制链接"}</span>
              </Button>
            </Surface>
          )}
        </Card.Content>
      </Card>

      {canWrite && (
        <Card className="border border-danger/25">
          <Card.Header>
            <Card.Title className="text-base text-danger">危险操作</Card.Title>
            <Card.Description>此区域操作不可逆，执行前请仔细核对目标网站信息</Card.Description>
          </Card.Header>
          <Card.Content className="flex flex-col gap-3">
            <Surface
              variant="secondary"
              className="flex flex-col gap-3 rounded-xl px-4 py-3.5 sm:flex-row sm:items-center sm:justify-between"
            >
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-sm font-medium text-foreground">重置统计数据</span>
                  {website.ResetAt && (
                    <Chip size="sm" variant="soft" color="default">
                      <Chip.Label className="tabular-nums">
                        上次重置：{formatDateTime(website.ResetAt, website.ReportTimezone || "Asia/Shanghai")}
                      </Chip.Label>
                    </Chip>
                  )}
                </div>
                <p className="mt-0.5 text-xs leading-relaxed text-muted">
                  清空该站点的全部浏览、事件、位图汇总、录屏、热图、错误与性能数据，但保留 Website ID、分享配置与跟踪代码。
                </p>
              </div>
              <Button
                size="sm"
                variant="danger-soft"
                className="shrink-0 self-start sm:self-center"
                onPress={() => {
                  setResetConfirmText("");
                  setResetOpen(true);
                }}
              >
                <RefreshIcon className="h-3.5 w-3.5" />
                <span>重置数据</span>
              </Button>
            </Surface>

            <Surface
              variant="secondary"
              className="flex flex-col gap-3 rounded-xl px-4 py-3.5 sm:flex-row sm:items-center sm:justify-between"
            >
              <div className="min-w-0">
                <div className="text-sm font-medium text-foreground">删除当前网站</div>
                <p className="mt-0.5 text-xs leading-relaxed text-muted">
                  删除后将立即撤销公开分享链接、停止在控制台展示并拒绝后续新事件写入，无法通过界面直接恢复。
                </p>
              </div>
              <Button
                size="sm"
                variant="danger-soft"
                className="shrink-0 self-start sm:self-center"
                onPress={() => {
                  setDeleteConfirmText("");
                  setDeleteOpen(true);
                }}
              >
                <TrashIcon className="h-3.5 w-3.5" />
                <span>删除网站</span>
              </Button>
            </Surface>
          </Card.Content>
        </Card>
      )}

      <AlertDialog.Backdrop
        isOpen={resetOpen}
        onOpenChange={(open) => {
          if (!open && !resetBusy) {
            setResetOpen(false);
          }
        }}
        isDismissable={!resetBusy}
        isKeyboardDismissDisabled={resetBusy}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>确认重置统计数据</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="flex flex-col gap-3">
              <p className="text-xs leading-relaxed text-muted">
                即将永久清空网站 <strong className="text-foreground">{website.Name}</strong>（{website.Domain}
                ）的全部统计事件、汇总报表、录屏与热图数据，同时保留 Website ID 与跟踪代码。请输入完整网站名称以确认操作。
              </p>
              <TextField
                fullWidth
                variant="secondary"
                value={resetConfirmText}
                onChange={setResetConfirmText}
                isDisabled={resetBusy}
              >
                <Label>输入网站名称：{website.Name}</Label>
                <Input placeholder={website.Name} />
              </TextField>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button size="sm" variant="tertiary" isDisabled={resetBusy} onPress={() => setResetOpen(false)}>
                取消
              </Button>
              <Button
                size="sm"
                variant="danger"
                isDisabled={resetBusy || resetConfirmText.trim() !== website.Name}
                onPress={() => void handleConfirmReset()}
              >
                {resetBusy && <Spinner size="sm" color="current" />}
                <span>{resetBusy ? "重置中..." : "确认重置"}</span>
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>

      <AlertDialog.Backdrop
        isOpen={deleteOpen}
        onOpenChange={(open) => {
          if (!open && !deleteBusy) {
            setDeleteOpen(false);
          }
        }}
        isDismissable={!deleteBusy}
        isKeyboardDismissDisabled={deleteBusy}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>确认删除网站</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="flex flex-col gap-3">
              <p className="text-xs leading-relaxed text-muted">
                即将删除网站 <strong className="text-foreground">{website.Name}</strong>（{website.Domain}
                ）。请输入完整网站名称以确认操作。
              </p>
              <TextField
                fullWidth
                variant="secondary"
                value={deleteConfirmText}
                onChange={setDeleteConfirmText}
                isDisabled={deleteBusy}
              >
                <Label>输入网站名称：{website.Name}</Label>
                <Input placeholder={website.Name} />
              </TextField>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button size="sm" variant="tertiary" isDisabled={deleteBusy} onPress={() => setDeleteOpen(false)}>
                取消
              </Button>
              <Button
                size="sm"
                variant="danger"
                isDisabled={deleteBusy || deleteConfirmText.trim() !== website.Name}
                onPress={() => void handleConfirmDelete()}
              >
                {deleteBusy && <Spinner size="sm" color="current" />}
                <span>{deleteBusy ? "删除中..." : "确认删除"}</span>
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </div>
  );
}
