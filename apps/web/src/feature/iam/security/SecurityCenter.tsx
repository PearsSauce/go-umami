import { Button, Card, Chip } from "@heroui/react";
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

const BASE32_ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";

function decodeBase32(input: string): Uint8Array {
  const clean = input.toUpperCase().replace(/[^A-Z2-7]/g, "");
  let bits = 0;
  let value = 0;
  const out: number[] = [];
  for (let i = 0; i < clean.length; i++) {
    const idx = BASE32_ALPHABET.indexOf(clean[i]);
    if (idx < 0) continue;
    value = (value << 5) | idx;
    bits += 5;
    if (bits >= 8) {
      out.push((value >>> (bits - 8)) & 0xff);
      bits -= 8;
    }
  }
  return new Uint8Array(out);
}

// computeLocalTOTPSha256 在浏览器 WebCrypto 中按 RFC 6238 HMAC-SHA256 计算 6 位 TOTP，仅用于联调测试验证。
async function computeLocalTOTPSha256(base32Secret: string): Promise<string> {
  const keyBytes = decodeBase32(base32Secret);
  const keyBuf = keyBytes.buffer.slice(keyBytes.byteOffset, keyBytes.byteOffset + keyBytes.byteLength) as ArrayBuffer;
  const cryptoKey = await crypto.subtle.importKey("raw", keyBuf, { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  const step = Math.floor(Date.now() / 1000 / 30);
  const msg = new ArrayBuffer(8);
  const view = new DataView(msg);
  view.setUint32(0, Math.floor(step / 0x100000000), false);
  view.setUint32(4, step >>> 0, false);
  const sig = new Uint8Array(await crypto.subtle.sign("HMAC", cryptoKey, msg));
  const offset = sig[sig.length - 1] & 0x0f;
  const binary =
    ((sig[offset] & 0x7f) << 24) |
    ((sig[offset + 1] & 0xff) << 16) |
    ((sig[offset + 2] & 0xff) << 8) |
    (sig[offset + 3] & 0xff);
  return String(binary % 1_000_000).padStart(6, "0");
}

export function SecurityCenter({ token, username, onStepUpIssued }: SecurityCenterProps) {
  const [status, setStatus] = useState<Security2FAStatus | null>(null);
  const [enrollment, setEnrollment] = useState<TOTPEnrollmentResponse | null>(null);
  const [enableCode, setEnableCode] = useState("");
  const [recoveryCodes, setRecoveryCodes] = useState<string[]>([]);

  const [stepScene, setStepScene] = useState("platform.settings.write");
  const [stepMethod, setStepMethod] = useState<"totp" | "recovery_code">("recovery_code");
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
      setError(err instanceof Error ? err.message : "加载 2FA 安全状态失败");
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
      setNotice("已生成 RFC 6238 HMAC-SHA256 密钥并以 AES-256-GCM 密文落库，请核验 6 位动态码完成激活。");
      await loadStatus();
    } catch (err) {
      setError(err instanceof Error ? err.message : "发起 TOTP 绑定失败");
    } finally {
      setBusy(false);
    }
  };

  const handleComputeTestCode = async () => {
    if (!enrollment?.secret) return;
    try {
      const code = await computeLocalTOTPSha256(enrollment.secret);
      setEnableCode(code);
      setNotice(`已由本地 WebCrypto 计算当前 30s 窗口 6 位 TOTP：${code}。`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "本地计算测试动态码失败");
    }
  };

  const handleEnable = async () => {
    setBusy(true);
    setError(null);
    try {
      const res = await enableSecurityTOTP(token, enableCode);
      setRecoveryCodes(res.recovery_codes);
      if (res.recovery_codes[0]) {
        setStepCode(res.recovery_codes[0]);
      }
      setNotice("双因素认证已激活，下方 8 组一次性恢复码仅展示一次（服务端仅存 SHA-256 摘要）。");
      await loadStatus();
    } catch (err) {
      setError(err instanceof Error ? err.message : "激活 2FA 失败");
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
      setNotice(`已签发一次性 X-Umami-Step-Up 票据（场景 ${res.scene}，有效期 5 分钟，核验即销毁）。`);
      await loadStatus();
    } catch (err) {
      setError(err instanceof Error ? err.message : "签发 Step-Up 票据失败");
    } finally {
      setBusy(false);
    }
  };

  const handleDisable2FA = async () => {
    if (!issuedTicket || issuedTicket.scene !== "me.iam.security.write") {
      setError("停用 2FA 需先签发场景为 me.iam.security.write 的一次性 Step-Up 票据。");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await disableSecurityTOTP(token, issuedTicket.ticket);
      setIssuedTicket(null);
      setEnrollment(null);
      setRecoveryCodes([]);
      setNotice("已消费一次性 Step-Up 票据并停用双因素认证，历史恢复码已同步清除。");
      await loadStatus();
    } catch (err) {
      setError(err instanceof Error ? err.message : "停用 2FA 失败");
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex flex-col gap-5">
      <Card className="border border-border">
        <Card.Header className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <Card.Title className="text-base">账户安全中心（2FA TOTP 与高危二次确认 Step-Up）：{username}</Card.Title>
            <Card.Description>
              TOTP（6 位数字）与恢复码（XXXX-XXXX）分两条独立核验路径；Step-Up 按实时活跃因子动态计算且禁用登录口令；已登录链路核验失败自动降级 400（不误踢登出）。
            </Card.Description>
          </div>
          <div className="flex flex-wrap gap-1.5">
            <Chip color={status?.enabled ? "success" : "default"} variant="soft" size="sm">
              <Chip.Label>{status?.enabled ? "2FA 已启用" : "2FA 未启用"}</Chip.Label>
            </Chip>
            <Chip color="accent" variant="soft" size="sm">
              <Chip.Label>剩余恢复码：{status?.remaining_recovery_codes ?? 0}</Chip.Label>
            </Chip>
          </div>
        </Card.Header>
        <Card.Content className="flex flex-wrap items-center gap-2 text-xs text-muted">
          <span>当前实时可用 Step-Up 因子：</span>
          {status && status.available_step_up_methods.length > 0 ? (
            status.available_step_up_methods.map((m) => (
              <Chip key={m} color="success" variant="soft" size="sm">
                <Chip.Label>{m}</Chip.Label>
              </Chip>
            ))
          ) : (
            <span className="font-mono">[]（需先启用 TOTP 后开放，禁止回落登录口令）</span>
          )}
        </Card.Content>
      </Card>

      {notice && (
        <div className="rounded-xl border border-accent/40 bg-accent/10 px-4 py-2.5 text-xs text-foreground">
          {notice}
        </div>
      )}
      {error && (
        <div className="rounded-xl border border-danger/40 bg-danger/10 px-4 py-2.5 text-xs text-danger">{error}</div>
      )}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Card className="border border-border">
          <Card.Header>
            <Card.Title className="text-base">1. TOTP 双因素认证绑定（AES-256-GCM 密文落库）</Card.Title>
            <Card.Description>支持 Google Authenticator / 1Password（RFC 6238 SHA-256，30 秒步长防重放）。</Card.Description>
          </Card.Header>
          <Card.Content className="flex flex-col gap-3">
            {!status?.enabled && (
              <div>
                <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleEnroll()}>
                  生成 TOTP 绑定密钥
                </Button>
              </div>
            )}

            {enrollment && !status?.enabled && (
              <div className="flex flex-col gap-2.5 rounded-xl border border-border bg-black/25 p-3 text-xs">
                <div className="text-muted">一次性 Base32 密钥：</div>
                <code className="break-all rounded bg-black/40 p-2 font-mono text-foreground">{enrollment.secret}</code>
                <div className="text-muted">OTPAuth URI：</div>
                <code className="break-all rounded bg-black/40 p-2 font-mono text-[11px] text-muted">
                  {enrollment.otpauth_uri}
                </code>
                <div className="flex flex-wrap items-end gap-2 pt-1">
                  <label className="flex flex-col gap-1 text-xs text-muted">
                    输入 6 位 TOTP 验证码
                    <input
                      value={enableCode}
                      onChange={(e) => setEnableCode(e.target.value)}
                      placeholder="6 位数字"
                      className="w-36 rounded-lg border border-border bg-surface px-3 py-1.5 font-mono text-xs text-foreground"
                    />
                  </label>
                  <Button size="sm" variant="secondary" onPress={() => void handleComputeTestCode()}>
                    本地计算当前 6 位码
                  </Button>
                  <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleEnable()}>
                    验证并激活 2FA
                  </Button>
                </div>
              </div>
            )}

            {recoveryCodes.length > 0 && (
              <div className="flex flex-col gap-2 rounded-xl border border-success/40 bg-success/10 p-3 text-xs">
                <div className="font-medium text-foreground">一次性恢复码（仅展示此一次，请妥善保存）：</div>
                <div className="grid grid-cols-2 gap-1.5 font-mono text-foreground">
                  {recoveryCodes.map((c) => (
                    <div key={c} className="rounded bg-black/30 px-2.5 py-1 text-center">
                      {c}
                    </div>
                  ))}
                </div>
              </div>
            )}
          </Card.Content>
        </Card>

        <Card className="border border-border">
          <Card.Header>
            <Card.Title className="text-base">2. 签发一次性 Step-Up 二次确认票（X-Umami-Step-Up）</Card.Title>
            <Card.Description>
              用于高危操作（修改平台运行配置或停用 2FA），核验即在同一事务内原子认领，重放即失效。
            </Card.Description>
          </Card.Header>
          <Card.Content className="flex flex-col gap-3">
            <div className="flex flex-wrap gap-1.5">
              <Button
                size="sm"
                variant={stepScene === "platform.settings.write" ? "primary" : "secondary"}
                onPress={() => setStepScene("platform.settings.write")}
              >
                场景：platform.settings.write
              </Button>
              <Button
                size="sm"
                variant={stepScene === "me.iam.security.write" ? "primary" : "secondary"}
                onPress={() => setStepScene("me.iam.security.write")}
              >
                场景：me.iam.security.write
              </Button>
            </div>

            <div className="flex flex-wrap gap-1.5">
              <Button
                size="sm"
                variant={stepMethod === "totp" ? "primary" : "secondary"}
                onPress={() => setStepMethod("totp")}
              >
                方式：TOTP 6 位码
              </Button>
              <Button
                size="sm"
                variant={stepMethod === "recovery_code" ? "primary" : "secondary"}
                onPress={() => setStepMethod("recovery_code")}
              >
                方式：一次性恢复码
              </Button>
            </div>

            <div className="flex flex-wrap items-end gap-2">
              <label className="flex flex-col gap-1 text-xs text-muted">
                {stepMethod === "totp" ? "6 位 TOTP 验证码" : "一次性恢复码（XXXX-XXXX）"}
                <input
                  value={stepCode}
                  onChange={(e) => setStepCode(e.target.value)}
                  placeholder={stepMethod === "totp" ? "123456" : "ABCD-EFGH"}
                  className="w-48 rounded-lg border border-border bg-surface px-3 py-1.5 font-mono text-xs text-foreground"
                />
              </label>
              <Button
                size="sm"
                variant="primary"
                isDisabled={busy || !status?.enabled}
                onPress={() => void handleIssueStepUp()}
              >
                签发一次性 Step-Up 票
              </Button>
            </div>

            {issuedTicket && (
              <div className="flex flex-col gap-2 rounded-xl border border-accent/40 bg-black/25 p-3 text-xs">
                <div className="flex items-center justify-between gap-2 text-muted">
                  <span>已签发场景：{issuedTicket.scene}</span>
                  <span>方式：{issuedTicket.method}</span>
                </div>
                <code className="break-all rounded bg-black/40 p-2 font-mono text-[11px] text-foreground">
                  {issuedTicket.ticket}
                </code>
                {issuedTicket.scene === "me.iam.security.write" && (
                  <div>
                    <Button size="sm" variant="tertiary" isDisabled={busy} onPress={() => void handleDisable2FA()}>
                      使用此票据停用 2FA（附带 X-Umami-Confirm）
                    </Button>
                  </div>
                )}
              </div>
            )}
          </Card.Content>
        </Card>
      </div>
    </div>
  );
}
