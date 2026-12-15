import {
  Alert,
  Avatar,
  Button,
  Card,
  Chip,
  Form,
  Input,
  Label,
  Separator,
  Spinner,
  Surface,
  TextField,
  Tooltip,
  toast,
} from "@heroui/react";
import { type FormEvent, useCallback, useEffect, useState } from "react";

import {
  type AuthProvidersResponse,
  changeMyPassword,
  fetchAuthProviders,
  fetchMyProfile,
  startOIDCLink,
  type SystemRole,
  unlinkExternalIdentity,
  type UserProfile,
} from "../../../shared/apiClient";
import { ConfirmDialog } from "../../../shared/ConfirmDialog";
import { ExternalLinkIcon, LinkIcon, UserShieldIcon } from "../../../shared/icons";

export interface ProfilePasswordCardProps {
  token: string;
  username: string;
  role: SystemRole;
  onProfileChanged?: () => void | Promise<void>;
}

const ROLE_BADGE: Record<SystemRole, { label: string; color: "accent" | "default" | "warning" }> = {
  admin: { label: "系统管理员", color: "accent" },
  user: { label: "标准成员", color: "default" },
  "view-only": { label: "只读访客", color: "warning" },
};

const LINK_ERROR_MESSAGES: Record<string, string> = {
  cancelled: "已取消青桔通行证绑定",
  invalid_state: "本次绑定请求已过期或失效，请重新发起绑定",
  identity_conflict: "该青桔通行证账号已绑定至其他用户，或当前用户已绑定另一个外部主体",
  disabled: "当前实例尚未启用青桔通行证服务",
  provider_error: "青桔通行证校验未通过，请稍后重试",
};

export function ProfilePasswordCard({ token, username, role, onProfileChanged }: ProfilePasswordCardProps) {
  const [profile, setProfile] = useState<UserProfile | null>(null);
  const [providers, setProviders] = useState<AuthProvidersResponse | null>(null);
  const [loadingProfile, setLoadingProfile] = useState(true);

  const [currentPassword, setCurrentPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [ssoBusy, setSsoBusy] = useState(false);
  const [ssoError, setSsoError] = useState<string | null>(null);
  const [unlinkDialogOpen, setUnlinkDialogOpen] = useState(false);

  const loadAccountState = useCallback(async () => {
    setLoadingProfile(true);
    try {
      const [me, prov] = await Promise.all([
        fetchMyProfile(token),
        fetchAuthProviders().catch(() => null),
      ]);
      setProfile(me);
      if (prov) {
        setProviders(prov);
      }
    } catch {
      // 档案加载失败时仍保持本地改密表单可用。
    } finally {
      setLoadingProfile(false);
    }
  }, [token]);

  useEffect(() => {
    void loadAccountState();
  }, [loadAccountState]);

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const linked = params.get("sso_linked");
    const errCode = params.get("sso_error");
    if (!linked && !errCode) return;

    if (linked === "1") {
      toast.success("已成功绑定青桔通行证", {
        description: "已同步昵称、头像与邮箱资料，后续可直接单点登录控制台。",
      });
      void loadAccountState();
      void onProfileChanged?.();
    } else if (errCode) {
      setSsoError(LINK_ERROR_MESSAGES[errCode] ?? LINK_ERROR_MESSAGES.provider_error);
    }
    params.delete("sso_linked");
    params.delete("sso_error");
    const nextSearch = params.toString();
    const nextUrl = `${window.location.pathname}${nextSearch ? `?${nextSearch}` : ""}${window.location.hash}`;
    window.history.replaceState({}, "", nextUrl);
  }, [loadAccountState, onProfileChanged]);

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setError(null);
    if (hasLocalPassword && !currentPassword) {
      setError("请输入当前密码");
      return;
    }
    if (!newPassword) {
      setError("请输入新密码");
      return;
    }
    if (newPassword.length < 8) {
      setError("新密码长度至少为 8 个字符");
      return;
    }
    if (newPassword !== confirmPassword) {
      setError("两次输入的新密码不一致");
      return;
    }
    setBusy(true);
    try {
      await changeMyPassword(token, {
        current_password: hasLocalPassword ? currentPassword : "",
        new_password: newPassword,
      });
      setCurrentPassword("");
      setNewPassword("");
      setConfirmPassword("");
      toast.success(hasLocalPassword ? "密码已更新" : "本地登录密码已设置", {
        description: hasLocalPassword
          ? "其余已登录设备会话已自动下线。"
          : "现在除青桔通行证外，也可使用用户名与该密码本地登录。",
      });
      if (!hasLocalPassword) {
        await loadAccountState();
        await onProfileChanged?.();
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : hasLocalPassword ? "修改密码失败" : "设置本地密码失败");
    } finally {
      setBusy(false);
    }
  };

  const handleStartOIDCLink = async () => {
    setSsoBusy(true);
    setSsoError(null);
    try {
      const res = await startOIDCLink(token, "/settings");
      window.location.assign(res.authorize_url);
    } catch (err) {
      setSsoError(err instanceof Error ? err.message : "发起统一身份认证绑定失败");
      setSsoBusy(false);
    }
  };

  const handleConfirmUnlink = async () => {
    const providerKey = linkedIdentity?.provider || "tqqsso";
    setSsoBusy(true);
    setSsoError(null);
    try {
      await unlinkExternalIdentity(token, providerKey);
      setUnlinkDialogOpen(false);
      toast.success("已解除外部身份绑定");
      await loadAccountState();
      await onProfileChanged?.();
    } catch (err) {
      setSsoError(err instanceof Error ? err.message : "解除绑定失败");
      setUnlinkDialogOpen(false);
    } finally {
      setSsoBusy(false);
    }
  };

  const badge = ROLE_BADGE[role];
  const hasLocalPassword = profile?.has_local_password ?? true;
  const identities = profile?.identities ?? [];
  const linkedIdentity = identities.find((item) => item.provider === "tqqsso") ?? identities[0] ?? null;
  const oidcEnabled = providers?.oidc.enabled ?? false;
  const oidcName = providers?.oidc.display_name || "青桔通行证";
  const oidcIssuer = linkedIdentity?.issuer || providers?.oidc.issuer || "https://accounts.tqq.me";
  const localLoginEnabled = providers?.local_login_enabled ?? true;
  const showSSOSection = oidcEnabled || Boolean(linkedIdentity);
  const canUnlink = Boolean(linkedIdentity) && hasLocalPassword && localLoginEnabled;
  const unlinkBlockedReason = !localLoginEnabled
    ? `当前实例已关闭本地口令登录，禁止解绑${oidcName}`
    : !hasLocalPassword
      ? "当前账号未配置本地登录口令，禁止解绑唯一登录方式"
      : "";

  const displayName = profile?.display_name || linkedIdentity?.display_name || username;
  const avatarUrl = profile?.avatar_url || linkedIdentity?.avatar_url || "";
  const syncedEmail = profile?.email || linkedIdentity?.email || "";
  const syncedEmailVerified = Boolean(profile?.email_verified ?? linkedIdentity?.email_verified);

  return (
    <>
      <Card>
        <Card.Header className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex items-center gap-3.5">
            <Avatar size="lg" color="accent" variant="soft">
              {avatarUrl ? <Avatar.Image src={avatarUrl} alt={displayName} /> : null}
              <Avatar.Fallback>{displayName.slice(0, 1).toUpperCase() || "U"}</Avatar.Fallback>
            </Avatar>
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <Card.Title className="text-base">{displayName}</Card.Title>
                {displayName !== username && (
                  <span className="font-mono text-xs text-muted">@{username}</span>
                )}
                <Chip size="sm" variant="soft" color={badge.color}>
                  <Chip.Label>{badge.label}</Chip.Label>
                </Chip>
                {linkedIdentity && (
                  <Chip size="sm" variant="soft" color="success">
                    <Chip.Label>{`已绑定 ${oidcName}`}</Chip.Label>
                  </Chip>
                )}
              </div>
              <Card.Description className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5">
                {syncedEmail ? (
                  <>
                    <span>{syncedEmail}</span>
                    {syncedEmailVerified && <span className="text-accent">（邮箱已验证）</span>}
                    <span>·</span>
                  </>
                ) : null}
                <span>
                  {hasLocalPassword
                    ? "支持青桔通行证与本地口令登录；修改口令后其余设备将立即下线"
                    : `当前账号通过 ${oidcName} 登录，未配置本地独立口令`}
                </span>
              </Card.Description>
            </div>
          </div>
        </Card.Header>

        <Card.Content className="flex flex-col gap-5">
          {showSSOSection && (
            <div className="flex flex-col gap-3">
              <div className="flex items-center justify-between">
                <span className="text-xs font-medium text-muted">统一身份认证（SSO）</span>
                {loadingProfile && <Spinner size="sm" />}
              </div>

              <Surface
                variant="secondary"
                className="flex flex-col gap-3 rounded-xl px-4 py-3.5 sm:flex-row sm:items-center sm:justify-between"
              >
                <div className="flex min-w-0 items-center gap-3">
                  <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-surface text-foreground">
                    <UserShieldIcon className="h-4 w-4" />
                  </div>
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-sm font-medium text-foreground">{oidcName}</span>
                      <Chip size="sm" variant="soft" color={linkedIdentity ? "success" : "default"}>
                        <Chip.Label>{linkedIdentity ? "已绑定" : "未绑定"}</Chip.Label>
                      </Chip>
                      {linkedIdentity?.email_verified && (
                        <Chip size="sm" variant="soft" color="accent">
                          <Chip.Label>邮箱已验证</Chip.Label>
                        </Chip>
                      )}
                    </div>
                    {linkedIdentity ? (
                      <p className="mt-0.5 truncate text-xs text-muted">
                        {[
                          linkedIdentity.display_name,
                          linkedIdentity.email,
                          `标识 ${linkedIdentity.subject.slice(0, 12)}...`,
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                      </p>
                    ) : (
                      <p className="mt-0.5 text-xs text-muted">
                        绑定后可使用 {oidcName} 单点登录并自动同步昵称、头像、邮箱与跨端注销状态
                      </p>
                    )}
                  </div>
                </div>

                <div className="flex shrink-0 items-center gap-2">
                  {linkedIdentity ? (
                    canUnlink ? (
                      <Button
                        size="sm"
                        variant="danger-soft"
                        isDisabled={ssoBusy}
                        onPress={() => setUnlinkDialogOpen(true)}
                      >
                        解除绑定
                      </Button>
                    ) : (
                      <Tooltip delay={0}>
                        <Button size="sm" variant="tertiary" isDisabled>
                          解除绑定
                        </Button>
                        <Tooltip.Content>
                          <p>{unlinkBlockedReason}</p>
                        </Tooltip.Content>
                      </Tooltip>
                    )
                  ) : (
                    <Button
                      size="sm"
                      variant="secondary"
                      isDisabled={ssoBusy || !oidcEnabled}
                      onPress={() => void handleStartOIDCLink()}
                    >
                      {ssoBusy ? <Spinner size="sm" color="current" /> : <LinkIcon className="h-3.5 w-3.5" />}
                      <span>{ssoBusy ? "跳转中..." : `绑定 ${oidcName} 账号`}</span>
                    </Button>
                  )}
                </div>
              </Surface>

              {ssoError && (
                <Alert status="danger">
                  <Alert.Indicator />
                  <Alert.Content>
                    <Alert.Description>{ssoError}</Alert.Description>
                  </Alert.Content>
                </Alert>
              )}
            </div>
          )}

          {showSSOSection && <Separator />}

          {hasLocalPassword ? (
            <Form onSubmit={(e) => void handleSubmit(e)} className="flex flex-col gap-4">
              <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
                <TextField
                  fullWidth
                  variant="secondary"
                  type="password"
                  value={currentPassword}
                  onChange={setCurrentPassword}
                >
                  <Label>当前密码</Label>
                  <Input autoComplete="current-password" placeholder="输入当前登录密码" />
                </TextField>
                <TextField fullWidth variant="secondary" type="password" value={newPassword} onChange={setNewPassword}>
                  <Label>新密码</Label>
                  <Input autoComplete="new-password" placeholder="至少 8 位字符" />
                </TextField>
                <TextField
                  fullWidth
                  variant="secondary"
                  type="password"
                  value={confirmPassword}
                  onChange={setConfirmPassword}
                >
                  <Label>确认新密码</Label>
                  <Input autoComplete="new-password" placeholder="再次输入新密码" />
                </TextField>
              </div>

              {error && (
                <Alert status="danger">
                  <Alert.Indicator />
                  <Alert.Content>
                    <Alert.Description>{error}</Alert.Description>
                  </Alert.Content>
                </Alert>
              )}

              <div className="flex justify-end">
                <Button type="submit" size="sm" variant="primary" isDisabled={busy}>
                  {busy && <Spinner size="sm" color="current" />}
                  <span>{busy ? "更新中..." : "更新密码"}</span>
                </Button>
              </div>
            </Form>
          ) : (
            <div className="flex flex-col gap-4">
              <Alert status="accent">
                <Alert.Indicator />
                <Alert.Content className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                  <div>
                    <Alert.Title>当前账号由 {oidcName} 托管认证凭据</Alert.Title>
                    <Alert.Description>
                      你可前往 {oidcName} 账号中心管理主凭据，或在下方按需设置一个本地备用登录密码。
                    </Alert.Description>
                  </div>
                  <Button
                    size="sm"
                    variant="secondary"
                    className="shrink-0"
                    onPress={() => {
                      window.open(oidcIssuer, "_blank", "noopener,noreferrer");
                    }}
                  >
                    <span>前往账号中心</span>
                    <ExternalLinkIcon className="h-3.5 w-3.5" />
                  </Button>
                </Alert.Content>
              </Alert>

              {localLoginEnabled && (
                <Form onSubmit={(e) => void handleSubmit(e)} className="flex flex-col gap-4">
                  <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                    <TextField
                      fullWidth
                      variant="secondary"
                      type="password"
                      value={newPassword}
                      onChange={setNewPassword}
                    >
                      <Label>设置本地备用密码（可选）</Label>
                      <Input autoComplete="new-password" placeholder="至少 8 位字符" />
                    </TextField>
                    <TextField
                      fullWidth
                      variant="secondary"
                      type="password"
                      value={confirmPassword}
                      onChange={setConfirmPassword}
                    >
                      <Label>确认本地密码</Label>
                      <Input autoComplete="new-password" placeholder="再次输入以确认" />
                    </TextField>
                  </div>

                  {error && (
                    <Alert status="danger">
                      <Alert.Indicator />
                      <Alert.Content>
                        <Alert.Description>{error}</Alert.Description>
                      </Alert.Content>
                    </Alert>
                  )}

                  <div className="flex justify-end">
                    <Button type="submit" size="sm" variant="secondary" isDisabled={busy}>
                      {busy && <Spinner size="sm" color="current" />}
                      <span>{busy ? "保存中..." : "设置本地密码"}</span>
                    </Button>
                  </div>
                </Form>
              )}
            </div>
          )}
        </Card.Content>
      </Card>

      <ConfirmDialog
        isOpen={unlinkDialogOpen}
        title={`解除 ${oidcName} 绑定`}
        description={`解除后将无法继续使用该 ${oidcName} 账号直接登录 ${username}，但仍可使用本地用户名与密码登录。`}
        confirmLabel="确认解除绑定"
        status="warning"
        isPending={ssoBusy}
        onConfirm={handleConfirmUnlink}
        onClose={() => setUnlinkDialogOpen(false)}
      />
    </>
  );
}
