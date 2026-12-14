import { Button, Chip } from "@heroui/react";
import { useCallback, useEffect, useState } from "react";

import {
  disableSecurityTOTP,
  enableSecurityTOTP,
  enrollSecurityTOTP,
  getSecurity2FAStatus,
  issueStepUpTicket,
  type Security2FAStatus,
  type StepUpTicketResponse,
  type TOTPEnrollmentResponse,
} from "../../../shared/apiClient";

export interface SecurityCenterProps {
  token: string;
  username: string;
  onStepUpIssued?: (ticket: StepUpTicketResponse) => void;
}

export function SecurityCenter({ token, username, onStepUpIssued }: SecurityCenterProps) {
  const [status, setStatus] = useState<Security2FAStatus | null>(null);
  const [enrollment, setEnrollment] = useState<TOTPEnrollmentResponse | null>(null);
  const [enableCode, setEnableCode] = useState("");
  const [recoveryCodes, setRecoveryCodes] = useState<string[]>([]);

  const [stepScene, setStepScene] = useState("platform.settings.write");
  const [stepMethod, setStepMethod] = useState<"totp" | "recovery_code">("totp");
  const [stepCode, setStepCode] = useState("");
  const [issuedTicket, setIssuedTicket] = useState<StepUpTicketResponse | null>(null);

  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const loadStatus = useCallback(async () => {
    try {
      const res = await getSecurity2FAStatus(token);
      setStatus(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载安全状态失败");
    }
  }, [token]);

  useEffect(() => {
    void loadStatus();
  }, [loadStatus]);

  const handleEnroll = async () => {
    setBusy(true);
    setError(null);
    try {
      const res = await enrollSecurityTOTP(token, username);
      setEnrollment(res);
      setRecoveryCodes([]);
      setNotice("请在验证器应用中录入下方密钥，并输入 6 位验证码完成绑定。");
      await loadStatus();
    } catch (err) {
      setError(err instanceof Error ? err.message : "发起双因素绑定失败");
    } finally {
      setBusy(false);
    }
  };

  const handleEnable = async () => {
    setBusy(true);
    setError(null);
    try {
      const res = await enableSecurityTOTP(token, enableCode);
      setRecoveryCodes(res.recovery_codes);
      setNotice("双因素认证已启用，请妥善保存下方一次性恢复码。");
      await loadStatus();
    } catch (err) {
      setError(err instanceof Error ? err.message : "验证码核验失败");
    } finally {
      setBusy(false);
    }
  };

  const handleIssueStepUp = async () => {
    setBusy(true);
    setError(null);
    try {
      const res = await issueStepUpTicket(token, {
        scene: stepScene,
        method: stepMethod,
        code: stepCode,
      });
      setIssuedTicket(res);
      onStepUpIssued?.(res);
      setNotice("已生成一次性高危操作验证凭证（有效期 5 分钟）。");
      await loadStatus();
    } catch (err) {
      setError(err instanceof Error ? err.message : "二次验证失败");
    } finally {
      setBusy(false);
    }
  };

  const handleDisable2FA = async () => {
    if (!issuedTicket || issuedTicket.scene !== "me.iam.security.write") {
      setError("停用双因素认证前，请先为「停用 2FA」场景完成一次二次验证。");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await disableSecurityTOTP(token, issuedTicket.ticket);
      setIssuedTicket(null);
      setEnrollment(null);
      setRecoveryCodes([]);
      setNotice("双因素认证已停用。");
      await loadStatus();
    } catch (err) {
      setError(err instanceof Error ? err.message : "停用双因素认证失败");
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

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
        {/* 双因素认证 */}
        <section className="umami-card flex flex-col gap-4 p-5">
          <div className="flex items-start justify-between gap-2">
            <div>
              <h2 className="text-sm font-semibold text-foreground">双因素认证（2FA）</h2>
              <p className="mt-0.5 text-xs text-muted">为账号「{username}」启用基于 TOTP 验证器应用的二次保护。</p>
            </div>
            <Chip color={status?.enabled ? "success" : "default"} variant="soft" size="sm">
              <Chip.Label>{status?.enabled ? "已启用" : "未启用"}</Chip.Label>
            </Chip>
          </div>

          <div className="text-xs text-muted">
            剩余一次性恢复码：<strong className="text-foreground tabular-nums">{status?.remaining_recovery_codes ?? 0}</strong>
          </div>

          {!status?.enabled && (
            <div>
              <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleEnroll()}>
                配置验证器应用
              </Button>
            </div>
          )}

          {enrollment && !status?.enabled && (
            <div className="flex flex-col gap-3 rounded-lg border border-border bg-surface-secondary p-4 text-xs">
              <div>
                <div className="text-muted">绑定密钥</div>
                <code className="mt-1 block break-all rounded border border-border bg-surface p-2 font-mono text-foreground">
                  {enrollment.secret}
                </code>
              </div>
              <div className="flex flex-wrap items-end gap-2">
                <input
                  aria-label="6 位动态验证码"
                  value={enableCode}
                  onChange={(e) => setEnableCode(e.target.value)}
                  placeholder="输入 6 位动态码"
                  className="umami-input w-40 font-mono text-xs"
                />
                <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleEnable()}>
                  验证并启用
                </Button>
              </div>
            </div>
          )}

          {recoveryCodes.length > 0 && (
            <div className="flex flex-col gap-2 rounded-lg border border-emerald-500/40 bg-emerald-500/10 p-3.5 text-xs">
              <div className="font-medium text-foreground">一次性恢复码（请妥善离线保存）</div>
              <div className="grid grid-cols-2 gap-1.5 font-mono text-foreground">
                {recoveryCodes.map((c) => (
                  <div key={c} className="rounded border border-border bg-surface px-2.5 py-1 text-center">
                    {c}
                  </div>
                ))}
              </div>
            </div>
          )}
        </section>

        {/* 高危操作二次确认 */}
        <section className="umami-card flex flex-col gap-4 p-5">
          <div>
            <h2 className="text-sm font-semibold text-foreground">高危操作二次验证</h2>
            <p className="mt-0.5 text-xs text-muted">修改系统配置或停用 2FA 时，使用动态码或恢复码获取一次性验证凭证。</p>
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="flex flex-col gap-1 text-xs text-muted">
              操作场景
              <select
                value={stepScene}
                onChange={(e) => setStepScene(e.target.value)}
                className="umami-select h-9"
              >
                <option value="platform.settings.write">修改系统配置</option>
                <option value="me.iam.security.write">停用双因素认证</option>
              </select>
            </label>
            <label className="flex flex-col gap-1 text-xs text-muted">
              验证方式
              <select
                value={stepMethod}
                onChange={(e) => setStepMethod(e.target.value as "totp" | "recovery_code")}
                className="umami-select h-9"
              >
                <option value="totp">验证器 6 位动态码</option>
                <option value="recovery_code">一次性恢复码</option>
              </select>
            </label>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <input
              aria-label="验证码"
              value={stepCode}
              onChange={(e) => setStepCode(e.target.value)}
              placeholder={stepMethod === "totp" ? "输入 6 位数字" : "输入 XXXX-XXXX"}
              className="umami-input w-48 font-mono text-xs"
            />
            <Button
              size="sm"
              variant="primary"
              isDisabled={busy || !status?.enabled}
              onPress={() => void handleIssueStepUp()}
            >
              验证并生成凭证
            </Button>
          </div>

          {issuedTicket && (
            <div className="flex flex-col gap-2 rounded-lg border border-border bg-surface-secondary p-3.5 text-xs">
              <div className="text-muted">已生成验证凭证（自动同步至系统配置页）：</div>
              <code className="break-all rounded border border-border bg-surface p-2 font-mono text-[11px] text-foreground">
                {issuedTicket.ticket}
              </code>
              {issuedTicket.scene === "me.iam.security.write" && (
                <div>
                  <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => void handleDisable2FA()}>
                    确认停用双因素认证
                  </Button>
                </div>
              )}
            </div>
          )}
        </section>
      </div>
    </div>
  );
}
