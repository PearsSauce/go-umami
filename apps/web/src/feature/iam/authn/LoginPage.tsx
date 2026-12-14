import { Button } from "@heroui/react";
import { type FormEvent, useState } from "react";

import { loginWithPassword, type LoginResponse } from "../../../shared/apiClient";
import { MoonIcon, SunIcon, UmamiLogoIcon } from "../../../shared/icons";

export interface LoginPageProps {
  dark: boolean;
  onToggleDark: () => void;
  onSuccess: (username: string, session: LoginResponse) => void;
}

// Umami 极简居中登录页：图标 + 品牌字标 + 账号密码表单。
export function LoginPage({ dark, onToggleDark, onSuccess }: LoginPageProps) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!username.trim() || !password) {
      setError("请输入用户名与密码");
      return;
    }
    setSubmitting(true);
    setError(null);
    try {
      const res = await loginWithPassword(username.trim(), password);
      onSuccess(username.trim(), res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "用户名或密码不正确");
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="relative flex min-h-screen flex-col items-center justify-center bg-background px-4 py-12">
      <button
        type="button"
        onClick={onToggleDark}
        aria-label={dark ? "切换浅色主题" : "切换深色主题"}
        title={dark ? "切换浅色主题" : "切换深色主题"}
        className="absolute right-5 top-5 flex h-9 w-9 cursor-pointer items-center justify-center rounded-lg border border-border bg-surface text-muted hover:text-foreground"
      >
        {dark ? <SunIcon className="h-4 w-4" /> : <MoonIcon className="h-4 w-4" />}
      </button>

      <div className="w-full max-w-[360px]">
        <div className="mb-8 flex flex-col items-center gap-3">
          <UmamiLogoIcon className="h-10 w-10 text-foreground" />
          <h1 className="text-2xl font-bold tracking-tight text-foreground">umami</h1>
        </div>

        <form onSubmit={(e) => void handleSubmit(e)} className="umami-card flex flex-col gap-4 p-6">
          <div className="flex flex-col gap-1.5">
            <label htmlFor="umami-username" className="text-[13px] font-medium text-foreground">
              用户名
            </label>
            <input
              id="umami-username"
              type="text"
              autoComplete="username"
              autoFocus
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              placeholder="输入用户名"
              className="umami-input w-full"
            />
          </div>

          <div className="flex flex-col gap-1.5">
            <label htmlFor="umami-password" className="text-[13px] font-medium text-foreground">
              密码
            </label>
            <input
              id="umami-password"
              type="password"
              autoComplete="current-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder="输入密码"
              className="umami-input w-full"
            />
          </div>

          {error && (
            <div className="rounded-lg border border-danger/30 bg-danger/10 px-3 py-2 text-xs text-danger">
              {error}
            </div>
          )}

          <Button type="submit" variant="primary" isDisabled={submitting} className="mt-1 h-10 w-full font-medium">
            {submitting ? "正在登录..." : "登录"}
          </Button>
        </form>

        <div className="mt-5 flex items-center justify-center gap-3 text-xs text-muted">
          <span>本地演示账号：</span>
          <button
            type="button"
            onClick={() => {
              setUsername("admin");
              setPassword("UmamiDev2026!");
              setError(null);
            }}
            className="cursor-pointer font-medium text-foreground underline-offset-4 hover:underline"
          >
            admin
          </button>
          <span>·</span>
          <button
            type="button"
            onClick={() => {
              setUsername("analyst");
              setPassword("UmamiAnalyst2026!");
              setError(null);
            }}
            className="cursor-pointer font-medium text-foreground underline-offset-4 hover:underline"
          >
            analyst
          </button>
        </div>
      </div>
    </div>
  );
}
