import { Button, Card, Chip } from "@heroui/react";
import { useCallback, useEffect, useState } from "react";

import {
  getPlatformSettings,
  type PlatformRuntimeSettings,
  type StepUpTicketResponse,
  updatePlatformSettings,
} from "../../../shared/apiClient";

export interface PlatformSettingsPanelProps {
  token: string;
  latestStepUp?: StepUpTicketResponse | null;
}

export function PlatformSettingsPanel({ token, latestStepUp }: PlatformSettingsPanelProps) {
  const [settings, setSettings] = useState<PlatformRuntimeSettings | null>(null);
  const [refreshSec, setRefreshSec] = useState<number>(15);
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
      setRefreshSec(res.refresh_interval_seconds);
      setDomainsText((res.settings.allowed_webhook_domains || []).join(", "));
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载平台运行配置失败（仅 admin 可访问）");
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
      setNotice("平台运行配置已原子落库并立即刷新全进程动态读取口（config.Source），同时保持 15 秒周期复读兜底。");
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存平台运行配置失败");
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex flex-col gap-5">
      <Card className="border border-border">
        <Card.Header className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <Card.Title className="text-base">平台运行时动态配置（/v1/platform/settings/admin）</Card.Title>
            <Card.Description>
              与环境变量严格二分：仅管理运营可热更新项，保存即刻在事务外刷新 config.Source，且强制校验 X-Umami-Confirm 与可选/强制 X-Umami-Step-Up。
            </Card.Description>
          </div>
          <Chip color="accent" variant="soft" size="sm">
            <Chip.Label>热刷新周期：{refreshSec}s + 保存即刷新</Chip.Label>
          </Chip>
        </Card.Header>
      </Card>

      {notice && (
        <div className="rounded-xl border border-accent/40 bg-accent/10 px-4 py-2.5 text-xs text-foreground">
          {notice}
        </div>
      )}
      {error && (
        <div className="rounded-xl border border-danger/40 bg-danger/10 px-4 py-2.5 text-xs text-danger">{error}</div>
      )}

      {settings ? (
        <Card className="border border-border">
          <Card.Content className="flex flex-col gap-4 pt-4">
            <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
              <label className="flex flex-col gap-1 text-xs text-muted">
                默认数据保留天数（7..3650）
                <input
                  type="number"
                  value={settings.default_data_retention_days}
                  onChange={(e) =>
                    setSettings({ ...settings, default_data_retention_days: Number(e.target.value) || 0 })
                  }
                  className="rounded-lg border border-border bg-surface px-3 py-2 font-mono text-xs text-foreground"
                />
              </label>

              <label className="flex flex-col gap-1 text-xs text-muted">
                单站每分钟事件采集限额（100..5000000）
                <input
                  type="number"
                  value={settings.max_events_per_minute_per_site}
                  onChange={(e) =>
                    setSettings({ ...settings, max_events_per_minute_per_site: Number(e.target.value) || 0 })
                  }
                  className="rounded-lg border border-border bg-surface px-3 py-2 font-mono text-xs text-foreground"
                />
              </label>

              <label className="flex flex-col gap-1 text-xs text-muted">
                录屏默认采样率（0.0..1.0）
                <input
                  type="number"
                  step="0.05"
                  value={settings.replay_sample_rate}
                  onChange={(e) => setSettings({ ...settings, replay_sample_rate: Number(e.target.value) })}
                  className="rounded-lg border border-border bg-surface px-3 py-2 font-mono text-xs text-foreground"
                />
              </label>
            </div>

            <label className="flex flex-col gap-1 text-xs text-muted">
              允许外发 Webhook 的公网域名白名单（逗号分隔，自动拒绝 localhost / 内网 IP / .local 防 SSRF）
              <input
                value={domainsText}
                onChange={(e) => setDomainsText(e.target.value)}
                placeholder="hooks.example.com, alerts.company.org"
                className="rounded-lg border border-border bg-surface px-3 py-2 font-mono text-xs text-foreground"
              />
            </label>

            <div className="flex flex-wrap gap-6 text-xs text-foreground">
              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={settings.allow_public_registration}
                  onChange={(e) => setSettings({ ...settings, allow_public_registration: e.target.checked })}
                />
                <span>开放自助注册（allow_public_registration）</span>
              </label>

              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={settings.require_step_up_for_admin_writes}
                  onChange={(e) => setSettings({ ...settings, require_step_up_for_admin_writes: e.target.checked })}
                />
                <span>2FA 管理员保存配置时强制 X-Umami-Step-Up 二次确认票</span>
              </label>
            </div>

            <label className="flex flex-col gap-1 text-xs text-muted">
              一次性 X-Umami-Step-Up 票据（开启强制二次确认或从安全中心签发后自动填入）
              <input
                value={stepUpTicket}
                onChange={(e) => setStepUpTicket(e.target.value)}
                placeholder="st_..."
                className="rounded-lg border border-border bg-surface px-3 py-2 font-mono text-xs text-foreground"
              />
            </label>

            <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
              <span className="font-mono text-[11px] text-muted">
                最近刷新：{settings.updated_at ? new Date(settings.updated_at).toLocaleString() : "默认基线值"}
              </span>
              <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleSave()}>
                保存平台运行配置（携带 X-Umami-Confirm）
              </Button>
            </div>
          </Card.Content>
        </Card>
      ) : (
        <div className="rounded-xl border border-dashed border-border py-10 text-center text-xs text-muted">
          当前账号无权查看管理面运行配置，请使用 admin 管理员账号登录。
        </div>
      )}
    </div>
  );
}
