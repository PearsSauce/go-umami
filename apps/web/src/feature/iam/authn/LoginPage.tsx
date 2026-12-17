import {
  Alert,
  Button,
  Card,
  Chip,
  Description,
  Form,
  Input,
  Label,
  Separator,
  Spinner,
  Tabs,
  TextField,
} from "@heroui/react";
import { type FormEvent, useEffect, useState } from "react";

import {
  type AuthProvidersResponse,
  DEFAULT_PUBLIC_SITE_SETTINGS,
  fetchAuthProviders,
  loginWithPassword,
  type LoginResponse,
  type PublicSiteSettings,
  registerWithPassword,
} from "../../../shared/apiClient";
import { UserShieldIcon } from "../../../shared/icons";
import { BrandLogo, ComplianceFooter } from "../../../shared/SiteBrand";
import type { ThemeMode } from "../../../shared/theme";
import { ThemeSwitcher } from "../../../shared/ThemeSwitcher";

export interface LoginPageProps {
  themeMode: ThemeMode;
  siteSettings?: PublicSiteSettings;
  onThemeModeChange: (mode: ThemeMode) => void;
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
  demo_mode: false,
  local_login_enabled: true,
  public_registration_enabled: false,
  oidc: {
    enabled: false,
    provider: "tqqsso",
    display_name: "青桔通行证",
    auto_provision: true,
  },
};

export function LoginPage({
  themeMode,
  siteSettings = DEFAULT_PUBLIC_SITE_SETTINGS,
  onThemeModeChange,
  onSuccess,
}: LoginPageProps) {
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
          if (!cfg.public_registration_enabled) {
            setMode("login");
          }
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
    const cleanUser = username.trim();
    if (!cleanUser || !password) {
      setError("请输入用户名与密码");
      return;
    }
    if (mode === "register") {
      if (password.length < 8) {
        setError("密码长度至少需要 8 位字符");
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
          ? await registerWithPassword(cleanUser, password)
          : await loginWithPassword(cleanUser, password);
      onSuccess(res.username || cleanUser, res);
    } catch (err) {
      setError(err instanceof Error ? err.message : mode === "register" ? "注册失败" : "用户名或密码不正确");
    } finally {
      setSubmitting(false);
    }
  };

  const siteName = siteSettings.site_name?.trim() || "Umami";
  const siteSubtitle = siteSettings.site_subtitle?.trim() || "";
  const loginNotice = siteSettings.login_notice?.trim() || "";
  const oidcEnabled = providers.oidc.enabled;
  const oidcName = providers.oidc.display_name || "青桔通行证";
  const oidcAutoProvision = providers.oidc.auto_provision ?? true;
  const localLoginEnabled = providers.local_login_enabled || !oidcEnabled;
  const canRegister = localLoginEnabled && providers.public_registration_enabled;
  const effectiveMode: "login" | "register" = canRegister ? mode : "login";
  // 演示快捷填充仅在后端显式运行于 APP_ENV=dev 时启用，生产模式严禁渲染任何演示入口。
  const showDemoQuickFill = Boolean(providers.demo_mode || siteSettings.demo_mode);

  const showCardHeader = canRegister || !localLoginEnabled;

  return (
    <div className="relative flex min-h-[100dvh] flex-col justify-between bg-background px-5 py-4 sm:px-6 sm:py-8">
      <div className="mx-auto flex w-full max-w-[1280px] items-center justify-end gap-2">
        {showDemoQuickFill && (
          <Chip size="sm" variant="soft" color="warning">
            <Chip.Label>本地开发模式（dev）</Chip.Label>
          </Chip>
        )}
        <ThemeSwitcher mode={themeMode} onChange={onThemeModeChange} variant="secondary" placement="bottom end" />
      </div>

      <main className="mx-auto flex w-full max-w-[420px] flex-1 flex-col justify-center gap-5 py-3 sm:my-auto sm:flex-none sm:gap-6 sm:py-8">
        <div className="flex items-center gap-3.5 text-left sm:flex-col sm:items-center sm:gap-3 sm:text-center">
          <BrandLogo logoUrl={siteSettings.site_logo_url} siteName={siteName} className="h-12 w-12 sm:h-14 sm:w-14" />
          <div className="flex min-w-0 flex-col gap-0.5 sm:gap-1">
            <h1 className="truncate text-xl font-semibold tracking-tight text-foreground sm:text-2xl">{siteName}</h1>
            <p className="text-xs text-muted sm:text-sm">
              {siteSubtitle || "隐私优先的自托管网站分析控制台"}
            </p>
          </div>
        </div>

        {loginNotice && (
          <Alert status="accent">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Description>{loginNotice}</Alert.Description>
            </Alert.Content>
          </Alert>
        )}

        <Card className="rounded-none border-none bg-transparent p-0 shadow-none sm:rounded-3xl sm:bg-surface sm:p-6 sm:shadow-surface">
          <Card.Header className={showCardHeader ? "flex flex-col gap-3 pb-3" : "hidden sm:flex sm:flex-col sm:gap-1 sm:pb-3"}>
            {canRegister ? (
              <Tabs
                selectedKey={effectiveMode}
                onSelectionChange={(k) => {
                  const next = String(k) === "register" ? "register" : "login";
                  setMode(next);
                  setError(null);
                }}
                className="w-full"
              >
                <Tabs.ListContainer>
                  <Tabs.List aria-label="登录或注册模式" className="w-full">
                    <Tabs.Tab id="login" className="flex-1">
                      账号登录
                      <Tabs.Indicator />
                    </Tabs.Tab>
                    <Tabs.Tab id="register" className="flex-1">
                      注册账号
                      <Tabs.Indicator />
                    </Tabs.Tab>
                  </Tabs.List>
                </Tabs.ListContainer>
              </Tabs>
            ) : (
              <div>
                <Card.Title className="text-base">登录控制台</Card.Title>
                <Card.Description className="mt-0.5">
                  {!localLoginEnabled
                    ? `通过 ${oidcName} 统一身份认证安全进入分析工作区`
                    : oidcEnabled
                      ? `输入本地账号密码登录，或使用下方 ${oidcName}`
                      : "输入管理员或成员账号进入分析工作区"}
                </Card.Description>
              </div>
            )}
          </Card.Header>

          <Card.Content className="flex flex-col gap-4">
            {localLoginEnabled && (
              <Form onSubmit={(e) => void handleSubmit(e)} className="flex flex-col gap-4">
                <TextField fullWidth variant="secondary" value={username} onChange={setUsername} isRequired>
                  <Label>用户名</Label>
                  <Input
                    autoComplete="username"
                    autoFocus
                    placeholder={effectiveMode === "register" ? "3–64 位字母、数字或 . _ -" : "输入用户名"}
                  />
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
                    autoComplete={effectiveMode === "register" ? "new-password" : "current-password"}
                    placeholder={effectiveMode === "register" ? "设置至少 8 位安全密码" : "输入密码"}
                  />
                  {effectiveMode === "register" && <Description>密码长度需为 8 至 128 位字符</Description>}
                </TextField>

                {effectiveMode === "register" && (
                  <TextField
                    fullWidth
                    variant="secondary"
                    type="password"
                    value={confirmPassword}
                    onChange={setConfirmPassword}
                    isRequired
                  >
                    <Label>确认密码</Label>
                    <Input autoComplete="new-password" placeholder="再次输入以确认密码" />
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

                <Button
                  type="submit"
                  variant="primary"
                  size="lg"
                  fullWidth
                  isDisabled={submitting || ssoRedirecting}
                  className="mt-1"
                >
                  {submitting && <Spinner size="sm" color="current" />}
                  <span>
                    {submitting
                      ? effectiveMode === "register"
                        ? "正在创建账号..."
                        : "正在登录..."
                      : effectiveMode === "register"
                        ? "创建账号并登录"
                        : "登录"}
                  </span>
                </Button>
              </Form>
            )}

            {localLoginEnabled && oidcEnabled && effectiveMode === "login" && (
              <div className="flex items-center gap-3 py-0.5 text-xs text-muted">
                <Separator className="flex-1" />
                <span className="shrink-0">其他登录方式</span>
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

            {oidcEnabled && (effectiveMode === "login" || !localLoginEnabled) && (
              <div className="flex flex-col gap-2">
                <Button
                  variant={localLoginEnabled ? "secondary" : "primary"}
                  size="lg"
                  fullWidth
                  isDisabled={ssoRedirecting || submitting}
                  onPress={handleOIDCLogin}
                >
                  {ssoRedirecting ? <Spinner size="sm" color="current" /> : <UserShieldIcon className="h-4 w-4" />}
                  <span>{ssoRedirecting ? `正在跳转至 ${oidcName}...` : `使用 ${oidcName} 登录`}</span>
                </Button>
                <p className="text-center text-[11px] leading-relaxed text-muted">
                  {oidcAutoProvision
                    ? `首次使用 ${oidcName} 登录将自动建号并同步昵称、头像与邮箱`
                    : `仅支持已预先绑定 ${oidcName} 的成员账号登录`}
                </p>
              </div>
            )}

            {!providersLoaded && !localLoginEnabled && (
              <div className="flex justify-center py-2">
                <Spinner size="sm" />
              </div>
            )}
          </Card.Content>

          {showDemoQuickFill && localLoginEnabled && effectiveMode === "login" && (
            <Card.Footer className="mt-1 flex items-center justify-between border-t border-border/50 pt-3">
              <span className="text-xs text-muted">开发模式快捷填充</span>
              <div className="flex items-center gap-1">
                <Button
                  size="sm"
                  variant="ghost"
                  onPress={() => {
                    setUsername("admin");
                    if (import.meta.env.DEV) {
                      setPassword("UmamiDev2026!");
                    }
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
                    if (import.meta.env.DEV) {
                      setPassword("UmamiAnalyst2026!");
                    }
                    setError(null);
                  }}
                  className="h-7 min-w-0 px-2 text-xs font-medium text-foreground"
                >
                  analyst
                </Button>
              </div>
            </Card.Footer>
          )}
        </Card>
      </main>

      <ComplianceFooter siteSettings={siteSettings} className="pb-1 pt-4 sm:pb-2" />
    </div>
  );
}
