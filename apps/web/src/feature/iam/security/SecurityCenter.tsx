import {
  Alert,
  Button,
  Card,
  Chip,
  Input,
  InputOTP,
  Label,
  ListBox,
  REGEXP_ONLY_DIGITS,
  Select,
  Spinner,
  Surface,
  TextField,
  toast,
} from "@heroui/react";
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
import { copyToClipboard } from "../../../shared/clipboard";
import { ConfirmDialog } from "../../../shared/ConfirmDialog";
import { CopyIcon } from "../../../shared/icons";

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
  const [error, setError] = useState<string | null>(null);
  const [disableConfirmOpen, setDisableConfirmOpen] = useState(false);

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
      toast.info("已生成绑定密钥", {
        description: "请在验证器应用中录入密钥，并输入 6 位动态码完成绑定。",
      });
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
      toast.success("双因素认证已启用", {
        description: "请妥善保存页面展示的一次性恢复码。",
      });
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
      toast.success("已生成一次性高危操作验证凭证", {
        description: "有效期 5 分钟，已自动同步至系统配置页。",
      });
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
      setDisableConfirmOpen(false);
      toast.success("双因素认证已停用");
      await loadStatus();
    } catch (err) {
      setError(err instanceof Error ? err.message : "停用双因素认证失败");
    } finally {
      setBusy(false);
    }
  };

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

      <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-2">
        <Card>
          <Card.Header className="flex flex-row items-start justify-between gap-2">
            <div>
              <Card.Title className="text-sm">双因素认证（2FA）</Card.Title>
              <Card.Description>为账号「{username}」启用基于 TOTP 验证器应用的二次保护。</Card.Description>
            </div>
            <Chip color={status?.enabled ? "success" : "default"} variant="soft" size="sm">
              <Chip.Label>{status?.enabled ? "已启用" : "未启用"}</Chip.Label>
            </Chip>
          </Card.Header>

          <Card.Content className="flex flex-col gap-4">
            <div className="text-xs text-muted">
              剩余一次性恢复码：
              <strong className="text-foreground tabular-nums">{status?.remaining_recovery_codes ?? 0}</strong>
            </div>

            {!status?.enabled && (
              <div>
                <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleEnroll()}>
                  {busy && <Spinner size="sm" color="current" />}
                  <span>配置验证器应用</span>
                </Button>
              </div>
            )}

            {enrollment && !status?.enabled && (
              <Surface variant="secondary" className="flex flex-col gap-3 rounded-xl p-4 text-xs">
                <div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted">绑定密钥</span>
                    <Button
                      size="sm"
                      variant="ghost"
                      onPress={() => void copyToClipboard(enrollment.secret, "2FA 绑定密钥已复制")}
                    >
                      <CopyIcon className="h-3.5 w-3.5" />
                      <span>复制密钥</span>
                    </Button>
                  </div>
                  <Surface variant="default" className="mt-1 break-all rounded-lg p-2.5 font-mono text-foreground">
                    {enrollment.secret}
                  </Surface>
                </div>
                <div className="flex flex-col gap-2">
                  <span className="text-muted">输入验证器生成的 6 位动态码</span>
                  <div className="flex flex-wrap items-center gap-3">
                    <InputOTP
                      aria-label="6 位动态验证码"
                      maxLength={6}
                      pattern={REGEXP_ONLY_DIGITS}
                      variant="primary"
                      value={enableCode}
                      onChange={setEnableCode}
                    >
                      <InputOTP.Group>
                        <InputOTP.Slot index={0} />
                        <InputOTP.Slot index={1} />
                        <InputOTP.Slot index={2} />
                      </InputOTP.Group>
                      <InputOTP.Separator />
                      <InputOTP.Group>
                        <InputOTP.Slot index={3} />
                        <InputOTP.Slot index={4} />
                        <InputOTP.Slot index={5} />
                      </InputOTP.Group>
                    </InputOTP>
                    <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleEnable()}>
                      {busy && <Spinner size="sm" color="current" />}
                      <span>验证并启用</span>
                    </Button>
                  </div>
                </div>
              </Surface>
            )}

            {recoveryCodes.length > 0 && (
              <Alert status="success">
                <Alert.Indicator />
                <Alert.Content className="flex w-full flex-col gap-2">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <Alert.Title>一次性恢复码（请妥善离线保存）</Alert.Title>
                    <Button
                      size="sm"
                      variant="secondary"
                      onPress={() => void copyToClipboard(recoveryCodes.join("\n"), "全部恢复码已复制")}
                    >
                      <CopyIcon className="h-3.5 w-3.5" />
                      <span>复制全部</span>
                    </Button>
                  </div>
                  <div className="grid grid-cols-2 gap-1.5 font-mono text-xs text-foreground">
                    {recoveryCodes.map((c) => (
                      <Surface key={c} variant="default" className="rounded-lg px-2.5 py-1 text-center">
                        {c}
                      </Surface>
                    ))}
                  </div>
                </Alert.Content>
              </Alert>
            )}
          </Card.Content>
        </Card>

        <Card>
          <Card.Header>
            <Card.Title className="text-sm">高危操作二次验证</Card.Title>
            <Card.Description>修改系统配置或停用 2FA 时，使用动态码或恢复码获取一次性验证凭证。</Card.Description>
          </Card.Header>

          <Card.Content className="flex flex-col gap-4">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Select
                fullWidth
                variant="secondary"
                value={stepScene}
                onChange={(k) => k != null && setStepScene(String(k))}
              >
                <Label>操作场景</Label>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    <ListBox.Item id="platform.settings.write" textValue="修改系统配置">
                      修改系统配置
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                    <ListBox.Item id="me.iam.security.write" textValue="停用双因素认证">
                      停用双因素认证
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  </ListBox>
                </Select.Popover>
              </Select>

              <Select
                fullWidth
                variant="secondary"
                value={stepMethod}
                onChange={(k) => {
                  if (k != null) {
                    setStepMethod(String(k) as "totp" | "recovery_code");
                    setStepCode("");
                  }
                }}
              >
                <Label>验证方式</Label>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    <ListBox.Item id="totp" textValue="验证器 6 位动态码">
                      验证器 6 位动态码
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                    <ListBox.Item id="recovery_code" textValue="一次性恢复码">
                      一次性恢复码
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  </ListBox>
                </Select.Popover>
              </Select>
            </div>

            <div className="flex flex-wrap items-center gap-3">
              {stepMethod === "totp" ? (
                <InputOTP
                  aria-label="6 位动态验证码"
                  maxLength={6}
                  pattern={REGEXP_ONLY_DIGITS}
                  variant="secondary"
                  isDisabled={busy || !status?.enabled}
                  value={stepCode}
                  onChange={setStepCode}
                >
                  <InputOTP.Group>
                    <InputOTP.Slot index={0} />
                    <InputOTP.Slot index={1} />
                    <InputOTP.Slot index={2} />
                  </InputOTP.Group>
                  <InputOTP.Separator />
                  <InputOTP.Group>
                    <InputOTP.Slot index={3} />
                    <InputOTP.Slot index={4} />
                    <InputOTP.Slot index={5} />
                  </InputOTP.Group>
                </InputOTP>
              ) : (
                <TextField aria-label="一次性恢复码" variant="secondary" value={stepCode} onChange={setStepCode} className="w-48">
                  <Input placeholder="输入 XXXX-XXXX" className="font-mono text-xs" />
                </TextField>
              )}
              <Button
                size="sm"
                variant="primary"
                isDisabled={busy || !status?.enabled}
                onPress={() => void handleIssueStepUp()}
              >
                {busy && <Spinner size="sm" color="current" />}
                <span>验证并生成凭证</span>
              </Button>
            </div>

            {issuedTicket && (
              <Surface variant="secondary" className="flex flex-col gap-2 rounded-xl p-3.5 text-xs">
                <div className="text-muted">已生成验证凭证（自动同步至系统配置页）：</div>
                <Surface variant="default" className="break-all rounded-lg p-2 font-mono text-[11px] text-foreground">
                  {issuedTicket.ticket}
                </Surface>
                {issuedTicket.scene === "me.iam.security.write" && (
                  <div>
                    <Button size="sm" variant="danger-soft" isDisabled={busy} onPress={() => setDisableConfirmOpen(true)}>
                      停用双因素认证
                    </Button>
                  </div>
                )}
              </Surface>
            )}
          </Card.Content>
        </Card>
      </div>

      <ConfirmDialog
        isOpen={disableConfirmOpen}
        title="确认停用双因素认证"
        description={`停用后，账号「${username}」将不再受 TOTP 动态码与恢复码保护，确定继续吗？`}
        confirmLabel="确认停用"
        isPending={busy}
        onConfirm={handleDisable2FA}
        onClose={() => setDisableConfirmOpen(false)}
      />
    </div>
  );
}
