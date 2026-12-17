import { KPI } from "@heroui-pro/react/kpi";
import { KPIGroup } from "@heroui-pro/react/kpi-group";
import {
  Alert,
  Button,
  Card,
  Chip,
  Description,
  EmptyState,
  Input,
  Label,
  ListBox,
  NumberField,
  Select,
  Spinner,
  Surface,
  Switch,
  TextArea,
  TextField,
  toast,
} from "@heroui/react";
import { useCallback, useEffect, useMemo, useState } from "react";

import {
  getPlatformSettings,
  type PlatformRuntimeSettings,
  previewPlatformRetention,
  type PublicSiteSettings,
  type RetentionGCPreview,
  type RetentionGCReport,
  runPlatformRetention,
  type StepUpTicketResponse,
  updatePlatformSettings,
} from "../../../shared/apiClient";
import { ConfirmDialog } from "../../../shared/ConfirmDialog";
import { formatDate, formatDateTime, formatExactNumber, TIMEZONE_OPTIONS } from "../../../shared/dateRange";
import { BrandLogo } from "../../../shared/SiteBrand";

export interface PlatformSettingsPanelProps {
  token: string;
  latestStepUp?: StepUpTicketResponse | null;
  onSiteSettingsSaved?: (next: PublicSiteSettings) => void;
}

const OIDC_ROLE_OPTIONS = [
  { id: "user", label: "标准成员（可新建并管理个人站点）" },
  { id: "view-only", label: "只读访客（仅可查看授权站点，不可建站）" },
] as const;

export function PlatformSettingsPanel({
  token,
  latestStepUp,
  onSiteSettingsSaved,
}: PlatformSettingsPanelProps) {
  const [settings, setSettings] = useState<PlatformRuntimeSettings | null>(null);
  const [appEnv, setAppEnv] = useState<string>("prod");
  const [domainsText, setDomainsText] = useState<string>("");
  const [stepUpTicket, setStepUpTicket] = useState<string>("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [retentionPreview, setRetentionPreview] = useState<RetentionGCPreview | null>(null);
  const [previewBusy, setPreviewBusy] = useState(false);
  const [gcConfirmOpen, setGcConfirmOpen] = useState(false);
  const [gcRunning, setGcRunning] = useState(false);
  const [lastGcReport, setLastGcReport] = useState<RetentionGCReport | null>(null);

  useEffect(() => {
    if (latestStepUp && latestStepUp.scene === "platform.settings.write") {
      setStepUpTicket(latestStepUp.ticket);
    }
  }, [latestStepUp]);

  const loadSettings = useCallback(async () => {
    setError(null);
    try {
      const res = await getPlatformSettings(token);
      setSettings(res.settings);
      setAppEnv(res.app_env || "prod");
      setDomainsText((res.settings.allowed_webhook_domains || []).join(", "));
    } catch (err) {
      setError(err instanceof Error ? err.message : "仅系统管理员可访问平台运行配置");
    }
  }, [token]);

  useEffect(() => {
    void loadSettings();
  }, [loadSettings]);

  const timezoneChoices = useMemo(() => {
    const current = settings?.default_timezone || "Asia/Shanghai";
    if (TIMEZONE_OPTIONS.some((tz) => tz.id === current)) {
      return TIMEZONE_OPTIONS;
    }
    return [{ id: current, label: current }, ...TIMEZONE_OPTIONS];
  }, [settings?.default_timezone]);

  const handleSave = async () => {
    if (!settings) return;
    setBusy(true);
    setError(null);
    try {
      const parsedDomains = domainsText
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean);
      const res = await updatePlatformSettings(
        token,
        {
          ...settings,
          allowed_webhook_domains: parsedDomains,
        },
        stepUpTicket,
      );
      setSettings(res.settings);
      setAppEnv(res.app_env || appEnv);
      setDomainsText((res.settings.allowed_webhook_domains || []).join(", "));
      setStepUpTicket("");
      onSiteSettingsSaved?.({
        site_name: res.settings.site_name || "Umami",
        site_subtitle: res.settings.site_subtitle || "",
        site_logo_url: res.settings.site_logo_url || "",
        site_favicon_url: res.settings.site_favicon_url || "",
        site_url: res.settings.site_url || "",
        footer_copyright: res.settings.footer_copyright || "",
        icp_beian: res.settings.icp_beian || "",
        public_security_beian: res.settings.public_security_beian || "",
        login_notice: res.settings.login_notice || "",
        default_timezone: res.settings.default_timezone || "Asia/Shanghai",
        demo_mode: (res.app_env || appEnv) === "dev",
      });
      toast.success("网站与系统配置已保存并即时生效");
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存系统配置失败");
    } finally {
      setBusy(false);
    }
  };

  const handlePreviewRetention = async () => {
    if (!settings) return;
    setPreviewBusy(true);
    setError(null);
    try {
      const preview = await previewPlatformRetention(token, {
        detailDays: settings.default_data_retention_days,
        summaryDays: settings.summary_data_retention_days,
        hourlyDays: settings.hourly_summary_retention_days,
      });
      setRetentionPreview(preview);
    } catch (err) {
      setError(err instanceof Error ? err.message : "预估数据保留清理范围失败");
    } finally {
      setPreviewBusy(false);
    }
  };

  const handleRunRetention = async () => {
    setGcRunning(true);
    setError(null);
    try {
      const report = await runPlatformRetention(token, stepUpTicket);
      setLastGcReport(report);
      setGcConfirmOpen(false);
      setStepUpTicket("");
      toast.success(
        `分层清理已完成：清理事件 ${formatExactNumber(report.events_deleted)} 条、汇总 ${formatExactNumber(report.rollups_deleted)} 条${
          report.daily_rows_folded > 0 ? `（含折叠永久基线 ${formatExactNumber(report.daily_rows_folded)} 天）` : ""
        }`,
      );
      if (settings) {
        const refreshed = await previewPlatformRetention(token, {
          detailDays: settings.default_data_retention_days,
          summaryDays: settings.summary_data_retention_days,
          hourlyDays: settings.hourly_summary_retention_days,
        }).catch(() => null);
        if (refreshed) setRetentionPreview(refreshed);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "执行数据保留清理失败");
    } finally {
      setGcRunning(false);
    }
  };

  if (!settings) {
    return (
      <div className="flex flex-col gap-5">
        {error && (
          <Alert status="danger">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Description>{error}</Alert.Description>
            </Alert.Content>
          </Alert>
        )}
        <Card>
          <Card.Content>
            <EmptyState className="py-14 text-center text-xs text-muted">
              当前账号无权修改实例系统配置，请使用管理员账号登录。
            </EmptyState>
          </Card.Content>
        </Card>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-5">
      {error && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{error}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      <Card>
        <Card.Header className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <Card.Title className="text-base">网站品牌与页脚设置</Card.Title>
            <Card.Description>作用于登录页、侧边栏、浏览器标签页标题及公开分享页 OG 元数据</Card.Description>
          </div>
          <Chip size="sm" variant="soft" color={appEnv === "dev" ? "warning" : "success"}>
            <Chip.Label>{appEnv === "dev" ? "运行模式：开发（dev）" : "运行模式：生产（prod）"}</Chip.Label>
          </Chip>
        </Card.Header>
        <Card.Content className="flex flex-col gap-5">
          <Surface variant="secondary" className="flex items-center gap-3.5 rounded-xl px-4 py-3">
            <BrandLogo
              logoUrl={settings.site_logo_url}
              siteName={settings.site_name || "Umami"}
              className="h-10 w-10"
            />
            <div className="min-w-0">
              <div className="truncate text-sm font-semibold text-foreground">
                {settings.site_name.trim() || "Umami"}
              </div>
              <div className="truncate text-xs text-muted">
                {settings.site_subtitle.trim() || "隐私优先的自托管网站分析控制台"}
              </div>
            </div>
          </Surface>

          <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
            <TextField
              fullWidth
              variant="secondary"
              value={settings.site_name}
              onChange={(v) => setSettings({ ...settings, site_name: v })}
            >
              <Label>网站名称</Label>
              <Input placeholder="例如：青桔统计" />
            </TextField>

            <TextField
              fullWidth
              variant="secondary"
              value={settings.site_url}
              onChange={(v) => setSettings({ ...settings, site_url: v })}
            >
              <Label>站点规范公网地址</Label>
              <Input placeholder="https://tj.tqq.me" className="font-mono" />
              <Description>用于生成跟踪代码、短链/像素复制地址与分享页绝对链接</Description>
            </TextField>
          </div>

          <TextField
            fullWidth
            variant="secondary"
            value={settings.site_subtitle}
            onChange={(v) => setSettings({ ...settings, site_subtitle: v })}
          >
            <Label>网站副标题 / 简介</Label>
            <Input placeholder="展示在登录页标题下方与公开分享页简介中（最多 160 字）" />
          </TextField>

          <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
            <TextField
              fullWidth
              variant="secondary"
              value={settings.site_logo_url}
              onChange={(v) => setSettings({ ...settings, site_logo_url: v })}
            >
              <Label>自定义 Logo 地址（可选）</Label>
              <Input placeholder="https://example.com/logo.svg 或 /logo.png" className="font-mono" />
            </TextField>

            <TextField
              fullWidth
              variant="secondary"
              value={settings.site_favicon_url}
              onChange={(v) => setSettings({ ...settings, site_favicon_url: v })}
            >
              <Label>自定义 Favicon 地址（可选）</Label>
              <Input placeholder="https://example.com/favicon.ico" className="font-mono" />
            </TextField>
          </div>

          <TextField
            fullWidth
            variant="secondary"
            value={settings.login_notice}
            onChange={(v) => setSettings({ ...settings, login_notice: v })}
          >
            <Label>登录页公告提示（可选）</Label>
            <TextArea rows={2} placeholder="例如：请优先使用青桔通行证登录（留空不展示）" />
          </TextField>

          <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
            <TextField
              fullWidth
              variant="secondary"
              value={settings.footer_copyright}
              onChange={(v) => setSettings({ ...settings, footer_copyright: v })}
            >
              <Label>页脚版权文案</Label>
              <Input placeholder="© 2026 青桔统计" />
            </TextField>

            <TextField
              fullWidth
              variant="secondary"
              value={settings.icp_beian}
              onChange={(v) => setSettings({ ...settings, icp_beian: v })}
            >
              <Label>ICP 备案号</Label>
              <Input placeholder="粤ICP备xxxxxxxx号" />
            </TextField>

            <TextField
              fullWidth
              variant="secondary"
              value={settings.public_security_beian}
              onChange={(v) => setSettings({ ...settings, public_security_beian: v })}
            >
              <Label>公安网备号</Label>
              <Input placeholder="粤公网安备 xxxxxxxxxxxxxx 号" />
            </TextField>
          </div>
        </Card.Content>
      </Card>

      <Card>
        <Card.Header>
          <Card.Title className="text-base">认证与自动注册策略</Card.Title>
          <Card.Description>控制本地自助注册与青桔通行证首次登录自动建号及默认权限</Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-4">
          <Surface variant="secondary" className="flex items-center justify-between gap-4 rounded-xl px-4 py-3">
            <div>
              <div className="text-xs font-medium text-foreground">允许新用户本地自助注册</div>
              <div className="text-[11px] text-muted">开启后，登录页将展示「注册账号」标签页供访客创建标准成员</div>
            </div>
            <Switch
              isSelected={settings.allow_public_registration}
              onChange={(selected) => setSettings({ ...settings, allow_public_registration: selected })}
              aria-label="允许新用户本地自助注册"
            >
              <Switch.Content>
                <Switch.Control>
                  <Switch.Thumb />
                </Switch.Control>
              </Switch.Content>
            </Switch>
          </Surface>

          <Surface variant="secondary" className="flex items-center justify-between gap-4 rounded-xl px-4 py-3">
            <div>
              <div className="text-xs font-medium text-foreground">允许青桔通行证首次登录自动注册</div>
              <div className="text-[11px] text-muted">
                本地不存在对应主体且未命中已验证同邮箱账号时，自动创建本地用户并同步昵称、头像与邮箱
              </div>
            </div>
            <Switch
              isSelected={settings.oidc_auto_provision}
              onChange={(selected) => setSettings({ ...settings, oidc_auto_provision: selected })}
              aria-label="允许青桔通行证首次登录自动注册"
            >
              <Switch.Content>
                <Switch.Control>
                  <Switch.Thumb />
                </Switch.Control>
              </Switch.Content>
            </Switch>
          </Surface>

          <Select
            fullWidth
            variant="secondary"
            value={settings.oidc_default_role}
            onChange={(k) => {
              if (k != null) {
                const nextRole = String(k) === "view-only" ? "view-only" : "user";
                setSettings({ ...settings, oidc_default_role: nextRole });
              }
            }}
          >
            <Label>青桔通行证自动建号默认角色</Label>
            <Select.Trigger>
              <Select.Value />
              <Select.Indicator />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                {OIDC_ROLE_OPTIONS.map((opt) => (
                  <ListBox.Item key={opt.id} id={opt.id} textValue={opt.label}>
                    {opt.label}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
              </ListBox>
            </Select.Popover>
          </Select>
        </Card.Content>
      </Card>

      <Card>
        <Card.Header>
          <Card.Title className="text-base">数据分层保留与清理策略</Card.Title>
          <Card.Description>
            冷热四层留存：按期回收明细与 90 天热维度表释放磁盘，同时永久保留站点开站累计总 PV / 精确总 UV 与 6 项核心指标
          </Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-4">
          <Alert status="accent">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Description className="text-xs leading-relaxed">
                清理过期明细前会自动回填缺失的日级访问/跳出/停留指标并校对未汇总水位；若为按日汇总设置保留上限，超期日行会在删除前原子折叠进站点永久总计基线（Roaring Bitmap 精确并集），确保开站至今总 PV 与总 UV 永不丢失。
              </Alert.Description>
            </Alert.Content>
          </Alert>

          <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
            <NumberField
              fullWidth
              variant="secondary"
              minValue={7}
              maxValue={3650}
              step={1}
              formatOptions={{ useGrouping: false }}
              value={settings.default_data_retention_days}
              onChange={(v) =>
                setSettings({
                  ...settings,
                  default_data_retention_days: Number.isNaN(v) ? 7 : Math.max(7, Math.min(3650, Math.round(v))),
                })
              }
            >
              <Label>明细数据保留天数（7–3650）</Label>
              <NumberField.Group>
                <NumberField.DecrementButton />
                <NumberField.Input className="font-mono" />
                <NumberField.IncrementButton />
              </NumberField.Group>
              <Description>原始事件、会话明细、错误与性能样本；维度加速表自动收敛至近 90 天</Description>
            </NumberField>

            <NumberField
              fullWidth
              variant="secondary"
              minValue={0}
              maxValue={3650}
              step={1}
              formatOptions={{ useGrouping: false }}
              value={settings.hourly_summary_retention_days ?? 730}
              onChange={(v) =>
                setSettings({
                  ...settings,
                  hourly_summary_retention_days: Number.isNaN(v) ? 0 : Math.max(0, Math.min(3650, Math.round(v))),
                })
              }
            >
              <Label>跨时区小时汇总天数（0=永久）</Label>
              <NumberField.Group>
                <NumberField.DecrementButton />
                <NumberField.Input className="font-mono" />
                <NumberField.IncrementButton />
              </NumberField.Group>
              <Description>支撑非站点主时区精确按日拼接，推荐 730 天（每百万事件约 7 MB）</Description>
            </NumberField>

            <NumberField
              fullWidth
              variant="secondary"
              minValue={0}
              maxValue={3650}
              step={1}
              formatOptions={{ useGrouping: false }}
              value={settings.summary_data_retention_days ?? 0}
              onChange={(v) =>
                setSettings({
                  ...settings,
                  summary_data_retention_days: Number.isNaN(v) ? 0 : Math.max(0, Math.min(3650, Math.round(v))),
                })
              }
            >
              <Label>按日总体 PUV 保留天数（0=永久）</Label>
              <NumberField.Group>
                <NumberField.DecrementButton />
                <NumberField.Input className="font-mono" />
                <NumberField.IncrementButton />
              </NumberField.Group>
              <Description>默认 0 永久保留历史按日趋势；设天数时到期前自动折叠进永久总计基线</Description>
            </NumberField>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="text-[11px] text-muted">
              预估操作严格只读，按上方表单填入的天数试算；手动执行将按数据库中已保存的配置执行一轮安全短事务清理。
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                variant="secondary"
                isDisabled={previewBusy}
                onPress={() => void handlePreviewRetention()}
              >
                {previewBusy && <Spinner size="sm" color="current" />}
                <span>{previewBusy ? "试算中..." : "预估清理范围（Dry-Run）"}</span>
              </Button>
              <Button
                size="sm"
                variant="danger-soft"
                isDisabled={gcRunning}
                onPress={() => setGcConfirmOpen(true)}
              >
                <span>立即执行一轮清理</span>
              </Button>
            </div>
          </div>

          {retentionPreview && (
            <Surface variant="secondary" className="flex flex-col gap-3 rounded-xl p-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-xs font-semibold text-foreground">清理影响预估（只读试算）</span>
                <div className="flex flex-wrap items-center gap-1.5">
                  <Chip size="sm" variant="soft" color="default">
                    <Chip.Label className="font-mono text-[11px] tabular-nums">
                      明细水位：{formatDate(retentionPreview.effective_detail_cutoff)}
                    </Chip.Label>
                  </Chip>
                  <Chip size="sm" variant="soft" color="success">
                    <Chip.Label className="tabular-nums">
                      保留日汇总：{formatExactNumber(retentionPreview.daily_rows_preserved)} 天
                    </Chip.Label>
                  </Chip>
                  {retentionPreview.unprocessed_watermark_cap && (
                    <Chip size="sm" variant="soft" color="warning">
                      <Chip.Label>已受未汇总水位保护</Chip.Label>
                    </Chip>
                  )}
                </div>
              </div>
              <KPIGroup aria-label="清理影响预估统计">
                <KPI>
                  <KPI.Header>
                    <KPI.Title>待清原始事件</KPI.Title>
                  </KPI.Header>
                  <KPI.Content>
                    <KPI.Value value={retentionPreview.events_to_delete} className="tabular-nums">
                      {() => formatExactNumber(retentionPreview.events_to_delete)}
                    </KPI.Value>
                  </KPI.Content>
                </KPI>
                <KPIGroup.Separator />
                <KPI>
                  <KPI.Header>
                    <KPI.Title>待清 90 天热维度</KPI.Title>
                  </KPI.Header>
                  <KPI.Content>
                    <KPI.Value value={retentionPreview.dim_rows_to_delete} className="tabular-nums">
                      {() => formatExactNumber(retentionPreview.dim_rows_to_delete)}
                    </KPI.Value>
                  </KPI.Content>
                </KPI>
                <KPIGroup.Separator />
                <KPI>
                  <KPI.Header>
                    <KPI.Title>待清访次与月盐映射</KPI.Title>
                  </KPI.Header>
                  <KPI.Content>
                    <KPI.Value
                      value={retentionPreview.visit_rows_to_delete + retentionPreview.session_seq_to_delete}
                      className="tabular-nums"
                    >
                      {() =>
                        formatExactNumber(
                          retentionPreview.visit_rows_to_delete + retentionPreview.session_seq_to_delete,
                        )
                      }
                    </KPI.Value>
                  </KPI.Content>
                </KPI>
                <KPIGroup.Separator />
                <KPI>
                  <KPI.Header>
                    <KPI.Title>待折叠至永久基线日行</KPI.Title>
                  </KPI.Header>
                  <KPI.Content>
                    <KPI.Value value={retentionPreview.daily_rows_to_fold} className="tabular-nums">
                      {() => formatExactNumber(retentionPreview.daily_rows_to_fold)}
                    </KPI.Value>
                  </KPI.Content>
                </KPI>
              </KPIGroup>
            </Surface>
          )}

          {lastGcReport && (
            <Alert status="success">
              <Alert.Indicator />
              <Alert.Content>
                <Alert.Description className="text-xs leading-relaxed tabular-nums">
                  最近一次手动清理已完成：回填历史日访次 {formatExactNumber(lastGcReport.backfilled_daily_rows)} 天，清理原始事件{" "}
                  {formatExactNumber(lastGcReport.events_deleted)} 条、维度加速行 {formatExactNumber(lastGcReport.dim_rows_deleted)} 条、访次摘要{" "}
                  {formatExactNumber(lastGcReport.visit_rows_deleted)} 条、月盐映射 {formatExactNumber(lastGcReport.session_seq_deleted)} 条、折叠永久基线{" "}
                  {formatExactNumber(lastGcReport.daily_rows_folded)} 天
                  {lastGcReport.has_more ? "（已达单轮短事务批上限，剩余历史行将由下轮自动或手动继续平滑清理）" : ""}。
                </Alert.Description>
              </Alert.Content>
            </Alert>
          )}
        </Card.Content>
      </Card>

      <Card>
        <Card.Header>
          <Card.Title className="text-base">实例运行与安全参数</Card.Title>
          <Card.Description>修改后实时热更新生效，无需重启服务</Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-5">
          <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
            <Select
              fullWidth
              variant="secondary"
              value={settings.default_timezone || "Asia/Shanghai"}
              onChange={(k) => {
                if (k != null) {
                  setSettings({ ...settings, default_timezone: String(k) });
                }
              }}
            >
              <Label>新建站点默认时区</Label>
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

            <NumberField
              fullWidth
              variant="secondary"
              minValue={10}
              maxValue={1000000}
              step={100}
              formatOptions={{ useGrouping: false }}
              value={settings.max_events_per_minute_per_site}
              onChange={(v) =>
                setSettings({
                  ...settings,
                  max_events_per_minute_per_site: Number.isNaN(v) ? 10 : Math.max(10, Math.round(v)),
                })
              }
            >
              <Label>单站每分钟采集上限</Label>
              <NumberField.Group>
                <NumberField.DecrementButton />
                <NumberField.Input className="font-mono" />
                <NumberField.IncrementButton />
              </NumberField.Group>
            </NumberField>
          </div>

          <TextField fullWidth variant="secondary" value={domainsText} onChange={setDomainsText}>
            <Label>Webhook 允许的公网域名白名单（逗号分隔）</Label>
            <Input placeholder="hooks.example.com, alerts.company.org" className="font-mono" />
          </TextField>

          <Surface variant="secondary" className="flex items-center justify-between gap-4 rounded-xl px-4 py-3">
            <div>
              <div className="text-xs font-medium text-foreground">高危配置变更强制二次验证</div>
              <div className="text-[11px] text-muted">启用 2FA 的管理员修改系统配置时需携带一次性验证凭证</div>
            </div>
            <Switch
              isSelected={settings.require_step_up_for_admin_writes}
              onChange={(selected) => setSettings({ ...settings, require_step_up_for_admin_writes: selected })}
              aria-label="高危配置变更强制二次验证"
            >
              <Switch.Content>
                <Switch.Control>
                  <Switch.Thumb />
                </Switch.Control>
              </Switch.Content>
            </Switch>
          </Surface>

          <TextField fullWidth variant="secondary" value={stepUpTicket} onChange={setStepUpTicket}>
            <Label>高危操作验证凭证（在「账号与安全」签发后自动填入）</Label>
            <Input placeholder="若启用了 2FA 且开启强制二次确认，请填入验证凭证" className="font-mono" />
          </TextField>

          <div className="flex flex-wrap items-center justify-between gap-2 pt-2">
            <span className="text-xs text-muted tabular-nums">
              上次更新：{settings.updated_at ? formatDateTime(settings.updated_at) : "默认配置"}
            </span>
            <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleSave()}>
              {busy && <Spinner size="sm" color="current" />}
              <span>{busy ? "保存中..." : "保存全部配置"}</span>
            </Button>
          </div>
        </Card.Content>
      </Card>
      <ConfirmDialog
        isOpen={gcConfirmOpen}
        title="确认立即执行一轮分层数据清理"
        description="将按当前已保存的保留策略执行短事务分批清理：删除超出保留期的原始明细与 90 天热维度加速数据，同时完整保留按日总体 PUV 汇总（或在超限时原子折叠至站点永久总计基线），开站至今的总 PV 与精确总 UV 不会丢失。"
        confirmLabel="确认执行清理"
        status="warning"
        confirmVariant="primary"
        isPending={gcRunning}
        onConfirm={handleRunRetention}
        onClose={() => setGcConfirmOpen(false)}
      />
    </div>
  );
}
