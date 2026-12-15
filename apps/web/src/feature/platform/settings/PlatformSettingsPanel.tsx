import { Alert, Button, Card, EmptyState, Input, Label, Spinner, Surface, Switch, TextField } from "@heroui/react";
import { useCallback, useEffect, useState } from "react";

import {
  getPlatformSettings,
  type PlatformRuntimeSettings,
  type StepUpTicketResponse,
  updatePlatformSettings,
} from "../../../shared/apiClient";
import { formatDateTime } from "../../../shared/dateRange";

export interface PlatformSettingsPanelProps {
  token: string;
  latestStepUp?: StepUpTicketResponse | null;
}

export function PlatformSettingsPanel({ token, latestStepUp }: PlatformSettingsPanelProps) {
  const [settings, setSettings] = useState<PlatformRuntimeSettings | null>(null);
  const [domainsText, setDomainsText] = useState<string>("");
  const [stepUpTicket, setStepUpTicket] = useState<string>("");
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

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
      setDomainsText((res.settings.allowed_webhook_domains || []).join(", "));
    } catch (err) {
      setError(err instanceof Error ? err.message : "仅系统管理员可访问平台运行配置");
    }
  }, [token]);

  useEffect(() => {
    void loadSettings();
  }, [loadSettings]);

  const handleSave = async () => {
    if (!settings) return;
    setBusy(true);
    setError(null);
    setNotice(null);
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
      setDomainsText((res.settings.allowed_webhook_domains || []).join(", "));
      setStepUpTicket("");
      setNotice("系统配置已保存并即时生效。");
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存系统配置失败");
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex flex-col gap-5">
      {notice && (
        <Alert status="success">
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

      {settings ? (
        <Card>
          <Card.Header>
            <Card.Title className="text-base">实例运行参数</Card.Title>
            <Card.Description>修改后实时热更新生效，无需重启服务</Card.Description>
          </Card.Header>
          <Card.Content className="flex flex-col gap-5">
            <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
              <TextField
                fullWidth
                variant="secondary"
                type="number"
                value={String(settings.default_data_retention_days)}
                onChange={(v) => setSettings({ ...settings, default_data_retention_days: Number(v) || 0 })}
              >
                <Label>默认数据保留天数（7–3650）</Label>
                <Input className="font-mono" />
              </TextField>

              <TextField
                fullWidth
                variant="secondary"
                type="number"
                value={String(settings.max_events_per_minute_per_site)}
                onChange={(v) => setSettings({ ...settings, max_events_per_minute_per_site: Number(v) || 0 })}
              >
                <Label>单站每分钟采集上限</Label>
                <Input className="font-mono" />
              </TextField>

              <TextField
                fullWidth
                variant="secondary"
                type="number"
                value={String(settings.replay_sample_rate)}
                onChange={(v) => setSettings({ ...settings, replay_sample_rate: Number(v) })}
              >
                <Label>会话录屏采样率（0.0–1.0）</Label>
                <Input step="0.05" className="font-mono" />
              </TextField>
            </div>

            <TextField fullWidth variant="secondary" value={domainsText} onChange={setDomainsText}>
              <Label>Webhook 允许的公网域名白名单（逗号分隔）</Label>
              <Input placeholder="hooks.example.com, alerts.company.org" className="font-mono" />
            </TextField>

            <div className="flex flex-col gap-3">
              <Surface variant="secondary" className="flex items-center justify-between rounded-xl px-4 py-3">
                <div>
                  <div className="text-xs font-medium text-foreground">允许新用户自助注册</div>
                  <div className="text-[11px] text-muted">开启后，访问登录页的访客可直接创建标准成员账号</div>
                </div>
                <Switch
                  isSelected={settings.allow_public_registration}
                  onChange={(selected) => setSettings({ ...settings, allow_public_registration: selected })}
                  aria-label="允许新用户自助注册"
                >
                  <Switch.Content>
                    <Switch.Control>
                      <Switch.Thumb />
                    </Switch.Control>
                  </Switch.Content>
                </Switch>
              </Surface>

              <Surface variant="secondary" className="flex items-center justify-between rounded-xl px-4 py-3">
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
            </div>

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
                <span>{busy ? "保存中..." : "保存配置"}</span>
              </Button>
            </div>
          </Card.Content>
        </Card>
      ) : (
        <Card>
          <Card.Content>
            <EmptyState className="py-14 text-center text-xs text-muted">
              当前账号无权修改实例系统配置，请使用管理员账号登录。
            </EmptyState>
          </Card.Content>
        </Card>
      )}
    </div>
  );
}
