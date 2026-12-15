import { Alert, Button, Card, Chip, Link, Separator, Spinner, Surface, Switch } from "@heroui/react";
import { useState } from "react";

import { sendLiveBeaconEvent, updateWebsiteShare, type WebsiteItem } from "../../../shared/apiClient";
import { CopyIcon } from "../../../shared/icons";

export interface WebsiteSettingsPageProps {
  token: string;
  website: WebsiteItem;
  onWebsiteUpdated: (updated: WebsiteItem) => void;
}

export function WebsiteSettingsPage({ token, website, onWebsiteUpdated }: WebsiteSettingsPageProps) {
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [shareBusy, setShareBusy] = useState(false);
  const [testBusy, setTestBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const origin = window.location.origin;
  const baseScript = `<script defer src="${origin}/script.js" data-website-id="${website.ID}"></script>`;
  const experienceScript = `<script defer src="${origin}/recorder.js" data-website-id="${website.ID}"></script>\n<script defer src="${origin}/recorder-heatmap.js" data-website-id="${website.ID}"></script>`;
  const shareUrl = website.ShareID ? `${origin}/share/${website.ShareID}` : "";

  const copyText = async (id: string, value: string) => {
    try {
      await navigator.clipboard.writeText(value);
      setCopiedId(id);
      window.setTimeout(() => setCopiedId(null), 1800);
    } catch {
      // 忽略剪贴板权限拒绝。
    }
  };

  const handleToggleShare = async (nextEnabled: boolean) => {
    setShareBusy(true);
    setError(null);
    setNotice(null);
    try {
      const updated = await updateWebsiteShare(token, website.ID, nextEnabled);
      onWebsiteUpdated(updated);
      setNotice(updated.ShareID ? "已开启公开分享链接。" : "已关闭公开分享链接。");
    } catch (err) {
      setError(err instanceof Error ? err.message : "更新公开分享设置失败");
    } finally {
      setShareBusy(false);
    }
  };

  const handleSendTestEvent = async () => {
    setTestBusy(true);
    setError(null);
    setNotice(null);
    try {
      await sendLiveBeaconEvent(website.ID, `/verify?t=${Date.now() % 10000}`);
      setNotice("已发送一条测试访问，请稍候数秒后返回概览页查看实时变化。");
    } catch (err) {
      setError(err instanceof Error ? err.message : "发送测试访问失败");
    } finally {
      setTestBusy(false);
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

      {notice && (
        <Alert status="accent">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{notice}</Alert.Description>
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

      <Card>
        <Card.Header>
          <Card.Title className="text-base">基本信息</Card.Title>
        </Card.Header>
        <Card.Content className="flex flex-col gap-4">
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
            <div>
              <div className="text-xs text-muted">网站名称</div>
              <div className="mt-1 text-sm font-medium text-foreground">{website.Name}</div>
            </div>
            <div>
              <div className="text-xs text-muted">主域名</div>
              <div className="mt-1 text-sm font-medium text-foreground">{website.Domain}</div>
            </div>
            <div>
              <div className="text-xs text-muted">报表时区</div>
              <div className="mt-1 text-sm font-medium text-foreground">{website.ReportTimezone || "UTC"}</div>
            </div>
          </div>
          <Surface variant="secondary" className="flex flex-wrap items-center justify-between gap-2 rounded-xl px-4 py-2.5">
            <div>
              <span className="text-xs text-muted">Website ID：</span>
              <code className="font-mono text-xs text-foreground">{website.ID}</code>
            </div>
            <Button size="sm" variant="secondary" onPress={() => void copyText("id", website.ID)}>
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
          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between">
              <span className="text-xs font-medium text-foreground">基础统计脚本（轻量级）</span>
              <Button size="sm" variant="secondary" onPress={() => void copyText("base", baseScript)}>
                <CopyIcon className="h-3.5 w-3.5" />
                <span>{copiedId === "base" ? "已复制" : "复制代码"}</span>
              </Button>
            </div>
            <Surface variant="secondary" className="overflow-x-auto rounded-xl p-4">
              <pre className="font-mono text-xs text-foreground">{baseScript}</pre>
            </Surface>
          </div>

          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between">
              <span className="text-xs font-medium text-foreground">体验扩展脚本（含录屏、点击热图与前端错误）</span>
              <Button size="sm" variant="secondary" onPress={() => void copyText("exp", experienceScript)}>
                <CopyIcon className="h-3.5 w-3.5" />
                <span>{copiedId === "exp" ? "已复制" : "复制代码"}</span>
              </Button>
            </div>
            <Surface variant="secondary" className="overflow-x-auto rounded-xl p-4">
              <pre className="font-mono text-xs text-foreground">{experienceScript}</pre>
            </Surface>
          </div>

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
                开启后，任何人可通过只读链接查看本网站的访问趋势与热门页面，无需登录账号。
              </p>
            </div>
            <Switch
              isSelected={Boolean(website.ShareID)}
              isDisabled={shareBusy}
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
              <Button size="sm" variant="secondary" onPress={() => void copyText("share", shareUrl)}>
                <CopyIcon className="h-3.5 w-3.5" />
                <span>{copiedId === "share" ? "已复制" : "复制链接"}</span>
              </Button>
            </Surface>
          )}
        </Card.Content>
      </Card>
    </div>
  );
}
