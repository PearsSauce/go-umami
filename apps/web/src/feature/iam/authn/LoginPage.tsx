import { Alert, Button, Card, Form, Input, Label, Spinner, TextField, Tooltip } from "@heroui/react";
import { type FormEvent, useState } from "react";

import { loginWithPassword, type LoginResponse, registerWithPassword } from "../../../shared/apiClient";
import { MoonIcon, SunIcon, UmamiLogoIcon } from "../../../shared/icons";

export interface LoginPageProps {
  dark: boolean;
  onToggleDark: () => void;
  onSuccess: (username: string, session: LoginResponse) => void;
}

export function LoginPage({ dark, onToggleDark, onSuccess }: LoginPageProps) {
  const [mode, setMode] = useState<"login" | "register">("login");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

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
              {mode === "login" ? "输入账号与密码进入分析工作区" : "当管理员开启自助注册后，可直接创建成员账号"}
            </Card.Description>
          </Card.Header>
          <Card.Content>
            <Form onSubmit={(e) => void handleSubmit(e)} className="flex flex-col gap-4">
              <TextField fullWidth variant="secondary" value={username} onChange={setUsername} isRequired>
                <Label>用户名</Label>
                <Input autoComplete="username" autoFocus placeholder="输入用户名" />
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

              <Button type="submit" variant="primary" fullWidth isDisabled={submitting} className="mt-1">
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
          </Card.Content>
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
        </Card>
      </div>
    </div>
  );
}
