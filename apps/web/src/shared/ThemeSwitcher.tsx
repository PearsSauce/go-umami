import { Button, Dropdown, Label } from "@heroui/react";
import type { ComponentProps } from "react";

import { MonitorIcon, MoonIcon, SunIcon } from "./icons";
import { THEME_MODE_LABELS, type ThemeMode } from "./theme";

export function ThemeModeIcon({ mode, className = "h-4 w-4" }: { mode: ThemeMode; className?: string }) {
  if (mode === "light") {
    return <SunIcon className={className} />;
  }
  if (mode === "dark") {
    return <MoonIcon className={className} />;
  }
  return <MonitorIcon className={className} />;
}

export interface ThemeSwitcherProps {
  mode: ThemeMode;
  onChange: (mode: ThemeMode) => void;
  variant?: ComponentProps<typeof Button>["variant"];
  size?: ComponentProps<typeof Button>["size"];
  placement?: ComponentProps<typeof Dropdown.Popover>["placement"];
}

export function ThemeSwitcher({
  mode,
  onChange,
  variant = "ghost",
  size = "sm",
  placement = "bottom end",
}: ThemeSwitcherProps) {
  const currentLabel = THEME_MODE_LABELS[mode];

  return (
    <Dropdown>
      <Button
        isIconOnly
        size={size}
        variant={variant}
        aria-label={`切换主题，当前：${currentLabel}`}
        data-theme-switcher="true"
        data-theme-mode={mode}
      >
        <ThemeModeIcon mode={mode} className="h-4 w-4" />
      </Button>
      <Dropdown.Popover placement={placement} className="min-w-[168px]">
        <Dropdown.Menu
          aria-label="选择界面主题"
          selectionMode="single"
          disallowEmptySelection
          selectedKeys={new Set([mode])}
          onSelectionChange={(keys) => {
            if (keys === "all") return;
            const next = Array.from(keys)[0];
            if (next === "auto" || next === "light" || next === "dark") {
              onChange(next);
            }
          }}
        >
          <Dropdown.Item id="auto" textValue="自动 跟随系统 auto system">
            <Dropdown.ItemIndicator />
            <MonitorIcon className="h-4 w-4 text-muted" />
            <Label>自动（跟随系统）</Label>
          </Dropdown.Item>
          <Dropdown.Item id="light" textValue="浅色主题 light">
            <Dropdown.ItemIndicator />
            <SunIcon className="h-4 w-4 text-muted" />
            <Label>浅色</Label>
          </Dropdown.Item>
          <Dropdown.Item id="dark" textValue="深色主题 dark">
            <Dropdown.ItemIndicator />
            <MoonIcon className="h-4 w-4 text-muted" />
            <Label>深色</Label>
          </Dropdown.Item>
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  );
}
