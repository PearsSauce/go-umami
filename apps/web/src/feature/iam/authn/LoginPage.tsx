import { Alert, Button, Card, Form, Input, Label, Separator, Spinner, TextField, Tooltip } from "@heroui/react";
import { type FormEvent, useEffect, useState } from "react";

import {
  type AuthProvidersResponse,
  fetchAuthProviders,
  loginWithPassword,
  type LoginResponse,
  registerWithPassword,
} from "../../../shared/apiClient";
import { MoonIcon, SunIcon, UmamiLogoIcon, UserShieldIcon } from "../../../shared/icons";

export interface LoginPageProps {
  dark: boolean;
  onToggleDark: () => void;
  onSuccess: (username: string, session: LoginResponse) => void;
}

const SSO_ERROR_MESSAGES: Record<string, string> = {
  cancelled: "已取消统一身份认证登录，请重试",
  invalid_state: "本次统一身份认证会话已失效或超时，请重新发起登录",
  auto_provision_disabled: "当前实例已关闭首次自动建号，请联系管理员预先创建并绑定账号",
  identity_conflict: "该统一身份账号已绑定至其他用户，请联系管理员核对",
  account_disabled: "该账号已被管理员停用，暂时无法登录",
  disabled: "当前实例尚未启用统一身份认证登录",
  provider_unavailable: "暂时无法连接统一身份认证服务，请稍后重试",
  provider_error: "统一身份认证校验未通过，请重新发起登录",
};

const DEFAULT_PROVIDERS: AuthProvidersResponse = {
  local_login_enabled: true,
  public_registration_enabled: false,
  oidc: {
    enabled: false,
    provider: "tqqsso",
    display_name: "青桔通行证",
  },
};

export function LoginPage({ dark, onToggleDark, onSuccess }: LoginPageProps) {
  const [providers, setProviders] = useState<AuthProvidersResponse>(DEFAULT_PROVIDERS);
  const [providersLoaded, setProvidersLoaded] = useState(false);
  const [mode, setMode] = useState<"login" | "register">("login");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [ssoRedirecting, setSsoRedirecting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const ssoErr = params.get("sso_error");
    if (ssoErr) {
      setError(SSO_ERROR_MESSAGES[ssoErr] ?? SSO_ERROR_MESSAGES.provider_error);
      params.delete("sso_error");
      const nextSearch = params.toString();
      const nextUrl = `${window.location.pathname}${nextSearch ? `?${nextSearch}` : ""}${window.location.hash}`;
      window.history.replaceState({}, "", nextUrl);
    }

    let cancelled = false;
    void (async () => {
      try {
        const cfg = await fetchAuthProviders();
        if (!cancelled) {
          setProviders(cfg);
        }
      } catch {
        // 读取认证提供方失败时保留默认本地登录模式，避免阻断控制台入口。
      } finally {
        if (!cancelled) {
          setProvidersLoaded(true);
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  const handleOIDCLogin = () => {
    if (!providers.oidc.enabled) return;
    setSsoRedirecting(true);
    setError(null);
    const currentPath = window.location.pathname;
    const returnTo = currentPath && currentPath !== "/login" ? currentPath : "/";
    const startBase = providers.oidc.start_url || "/v1/iam/authn/me/oidc/start";
    window.location.assign(`${startBase}?return_to=${encodeURIComponent(returnTo)}`);
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!username.trim() || !password) {
      setError("请输入用户名与密码");
      return;
    }
    if (mode === "register") {
      if (password.length < 8) {
        setError("密码长度至少需要 8 位");
        return;
      }
      if (password !== confirmPassword) {
        setError("两次输入的密码不一致");
        return;
      }
    }
    setSubmitting(true);
    setError(null);
    try {
      const res =
        mode === "register"
          ? await registerWithPassword(username.trim(), password)
          : await loginWithPassword(username.trim(), password);
      onSuccess(res.username || username.trim(), res);
    } catch (err) {
      setError(err instanceof Error ? err.message : mode === "register" ? "注册失败" : "用户名或密码不正确");
    } finally {
      setSubmitting(false);
    }
  };

  const oidcEnabled = providers.oidc.enabled;
  const oidcName = providers.oidc.display_name || "青桔通行证";
  const localLoginEnabled = providers.local_login_enabled || !oidcEnabled;

  return (
    <div className="relative flex min-h-screen flex-col items-center justify-center bg-background px-4 py-12">
      <div className="absolute right-5 top-5">
        <Tooltip delay={0}>
          <Button
            isIconOnly
            size="sm"
            variant="secondary"
            onPress={onToggleDark}
            aria-label={dark ? "切换浅色主题" : "切换深色主题"}
          >
            {dark ? <SunIcon className="h-4 w-4" /> : <MoonIcon className="h-4 w-4" />}
          </Button>
          <Tooltip.Content>
            <p>{dark ? "切换浅色主题" : "切换深色主题"}</p>
          </Tooltip.Content>
        </Tooltip>
      </div>

      <div className="w-full max-w-[384px]">
        <div className="mb-8 flex flex-col items-center gap-3">
          <UmamiLogoIcon className="h-10 w-10 text-foreground" />
          <h1 className="text-2xl font-bold tracking-tight text-foreground">umami</h1>
        </div>

        <Card className="p-2">
          <Card.Header className="pb-2">
            <Card.Title className="text-base">{mode === "login" ? "登录控制台" : "注册新账号"}</Card.Title>
            <Card.Description>
              {!localLoginEnabled
                ? `通过 ${oidcName} 统一身份认证安全进入分析工作区`
                : mode === "login"
                  ? "选择统一身份认证或输入本地账号进入分析工作区"
                  : "当管理员开启自助注册后，可直接创建成员账号"}
            </Card.Description>
          </Card.Header>
          <Card.Content className="flex flex-col gap-4">
            {oidcEnabled && mode === "login" && (
              <Button
                variant={localLoginEnabled ? "secondary" : "primary"}
                fullWidth
                isDisabled={ssoRedirecting || submitting}
                onPress={handleOIDCLogin}
              >
                {ssoRedirecting ? <Spinner size="sm" color="current" /> : <UserShieldIcon className="h-4 w-4" />}
                <span>{ssoRedirecting ? `正在跳转至 ${oidcName}...` : `使用 ${oidcName} 登录`}</span>
              </Button>
            )}

            {oidcEnabled && localLoginEnabled && mode === "login" && (
              <div className="flex items-center gap-3 text-xs text-muted">
                <Separator className="flex-1" />
                <span className="shrink-0">或使用本地账号</span>
                <Separator className="flex-1" />
              </div>
            )}

            {!localLoginEnabled && error && (
              <Alert status="danger">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description>{error}</Alert.Description>
                </Alert.Content>
              </Alert>
            )}

            {localLoginEnabled && (
              <Form onSubmit={(e) => void handleSubmit(e)} className="flex flex-col gap-4">
                <TextField fullWidth variant="secondary" value={username} onChange={setUsername} isRequired>
                  <Label>用户名</Label>
                  <Input autoComplete="username" autoFocus={!oidcEnabled} placeholder="输入用户名" />
                </TextField>

                <TextField
                  fullWidth
                  variant="secondary"
                  type="password"
                  value={password}
                  onChange={setPassword}
                  isRequired
                >
                  <Label>密码</Label>
                  <Input
                    autoComplete={mode === "register" ? "new-password" : "current-password"}
                    placeholder={mode === "register" ? "至少 8 位密码" : "输入密码"}
                  />
                </TextField>

                {mode === "register" && (
                  <TextField
                    fullWidth
                    variant="secondary"
                    type="password"
                    value={confirmPassword}
                    onChange={setConfirmPassword}
                    isRequired
                  >
                    <Label>确认密码</Label>
                    <Input autoComplete="new-password" placeholder="再次输入密码" />
                  </TextField>
                )}

                {error && (
                  <Alert status="danger">
                    <Alert.Indicator />
                    <Alert.Content>
                      <Alert.Description>{error}</Alert.Description>
                    </Alert.Content>
                  </Alert>
                )}

                <Button type="submit" variant="primary" fullWidth isDisabled={submitting || ssoRedirecting} className="mt-1">
                  {submitting && <Spinner size="sm" color="current" />}
                  <span>
                    {submitting
                      ? mode === "register"
                        ? "正在注册..."
                        : "正在登录..."
                      : mode === "register"
                        ? "创建账号并登录"
                        : "登录"}
                  </span>
                </Button>
              </Form>
            )}

            {!providersLoaded && !localLoginEnabled && (
              <div className="flex justify-center py-2">
                <Spinner size="sm" />
              </div>
            )}
          </Card.Content>
          {localLoginEnabled && (
            <Card.Footer className="flex items-center justify-between pt-1">
              <Button
                size="sm"
                variant="ghost"
                onPress={() => {
                  setMode(mode === "login" ? "register" : "login");
                  setError(null);
                }}
                className="px-2 text-xs text-accent"
              >
                {mode === "login" ? "注册新账号" : "返回账号登录"}
              </Button>

              {mode === "login" && (
                <div className="flex items-center gap-1 text-xs text-muted">
                  <span>演示：</span>
                  <Button
                    size="sm"
                    variant="ghost"
                    onPress={() => {
                      setUsername("admin");
                      setPassword("UmamiDev2026!");
                      setError(null);
                    }}
                    className="h-7 min-w-0 px-2 text-xs font-medium text-foreground"
                  >
                    admin
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    onPress={() => {
                      setUsername("analyst");
                      setPassword("UmamiAnalyst2026!");
                      setError(null);
                    }}
                    className="h-7 min-w-0 px-2 text-xs font-medium text-foreground"
                  >
                    analyst
                  </Button>
                </div>
              )}
            </Card.Footer>
          )}
        </Card>
      </div>
    </div>
  );
}
