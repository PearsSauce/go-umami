export type ThemeMode = "auto" | "light" | "dark";

export const THEME_STORAGE_KEY = "umami_theme";

export const THEME_MODE_LABELS: Record<ThemeMode, string> = {
  auto: "自动（跟随系统）",
  light: "浅色",
  dark: "深色",
};

const MEDIA_QUERY = "(prefers-color-scheme: dark)";

export function parseThemeMode(raw: string | null | undefined): ThemeMode {
  if (raw === "light" || raw === "dark" || raw === "auto") {
    return raw;
  }
  return "auto";
}

export function resolveThemeDark(mode: ThemeMode, systemPrefersDark: boolean): boolean {
  if (mode === "dark") return true;
  if (mode === "light") return false;
  return systemPrefersDark;
}

export function cycleThemeMode(mode: ThemeMode): ThemeMode {
  if (mode === "auto") return "light";
  if (mode === "light") return "dark";
  return "auto";
}

export function loadStoredThemeMode(): ThemeMode {
  try {
    return parseThemeMode(window.localStorage.getItem(THEME_STORAGE_KEY));
  } catch {
    return "auto";
  }
}

export function saveStoredThemeMode(mode: ThemeMode): void {
  try {
    window.localStorage.setItem(THEME_STORAGE_KEY, mode);
  } catch {
    // 忽略隐私模式或存储配额限制。
  }
}

export function getSystemPrefersDark(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return false;
  }
  return window.matchMedia(MEDIA_QUERY).matches;
}

export function subscribeSystemTheme(listener: (prefersDark: boolean) => void): () => void {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return () => {};
  }
  const mql = window.matchMedia(MEDIA_QUERY);
  const handleChange = (event: MediaQueryListEvent) => {
    listener(event.matches);
  };
  if (typeof mql.addEventListener === "function") {
    mql.addEventListener("change", handleChange);
    return () => mql.removeEventListener("change", handleChange);
  }
  mql.addListener(handleChange);
  return () => mql.removeListener(handleChange);
}
