import { Button } from "@heroui/react";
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
        <div className="rounded-xl border border-accent/35 bg-accent/10 px-4 py-2.5 text-xs text-foreground">
          {notice}
        </div>
      )}
      {error && (
        <div className="rounded-xl border border-danger/35 bg-danger/10 px-4 py-2.5 text-xs text-danger">{error}</div>
      )}

      {settings ? (
        <section className="umami-card flex flex-col gap-5 p-6">
          <div>
            <h2 className="text-sm font-semibold text-foreground">实例运行参数</h2>
            <p className="mt-0.5 text-xs text-muted">修改后实时热更新生效，无需重启服务。</p>
          </div>

          <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
            <label className="flex flex-col gap-1.5 text-xs text-muted">
              默认数据保留天数（7–3650）
              <input
                type="number"
                value={settings.default_data_retention_days}
                onChange={(e) =>
                  setSettings({ ...settings, default_data_retention_days: Number(e.target.value) || 0 })
                }
                className="umami-input font-mono text-xs"
              />
            </label>

            <label className="flex flex-col gap-1.5 text-xs text-muted">
              单站每分钟采集上限
              <input
                type="number"
                value={settings.max_events_per_minute_per_site}
                onChange={(e) =>
                  setSettings({ ...settings, max_events_per_minute_per_site: Number(e.target.value) || 0 })
                }
                className="umami-input font-mono text-xs"
              />
            </label>

            <label className="flex flex-col gap-1.5 text-xs text-muted">
              会话录屏采样率（0.0–1.0）
              <input
                type="number"
                step="0.05"
                value={settings.replay_sample_rate}
                onChange={(e) => setSettings({ ...settings, replay_sample_rate: Number(e.target.value) })}
                className="umami-input font-mono text-xs"
              />
            </label>
          </div>

          <label className="flex flex-col gap-1.5 text-xs text-muted">
            Webhook 允许的公网域名白名单（逗号分隔）
            <input
              value={domainsText}
              onChange={(e) => setDomainsText(e.target.value)}
              placeholder="hooks.example.com, alerts.company.org"
              className="umami-input font-mono text-xs"
            />
          </label>

          <div className="flex flex-wrap gap-6 text-xs text-foreground">
            <label className="flex cursor-pointer items-center gap-2">
              <input
                type="checkbox"
                checked={settings.allow_public_registration}
                onChange={(e) => setSettings({ ...settings, allow_public_registration: e.target.checked })}
              />
              <span>允许新用户自助注册</span>
            </label>

            <label className="flex cursor-pointer items-center gap-2">
              <input
                type="checkbox"
                checked={settings.require_step_up_for_admin_writes}
                onChange={(e) => setSettings({ ...settings, require_step_up_for_admin_writes: e.target.checked })}
              />
              <span>启用 2FA 的管理员修改系统配置需二次验证凭证</span>
            </label>
          </div>

          <label className="flex flex-col gap-1.5 text-xs text-muted">
            高危操作验证凭证（已在「账号与安全」签发时自动填入）
            <input
              value={stepUpTicket}
              onChange={(e) => setStepUpTicket(e.target.value)}
              placeholder="若启用了 2FA 且开启强制二次确认，请填入验证凭证"
              className="umami-input font-mono text-xs"
            />
          </label>

          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-4">
            <span className="text-xs text-muted">
              上次更新：{settings.updated_at ? new Date(settings.updated_at).toLocaleString() : "默认配置"}
            </span>
            <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleSave()}>
              {busy ? "保存中..." : "保存配置"}
            </Button>
          </div>
        </section>
      ) : (
        <div className="umami-card py-14 text-center text-xs text-muted">
          当前账号无权修改实例系统配置，请使用管理员账号登录。
        </div>
      )}
    </div>
  );
}
