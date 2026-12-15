import { describe, expect, it } from "vitest";

import { cycleThemeMode, parseThemeMode, resolveThemeDark } from "./theme";

describe("theme", () => {
  it("defaults empty or unknown persisted values to auto", () => {
    expect(parseThemeMode(null)).toBe("auto");
    expect(parseThemeMode(undefined)).toBe("auto");
    expect(parseThemeMode("")).toBe("auto");
    expect(parseThemeMode("sepia")).toBe("auto");
    expect(parseThemeMode("auto")).toBe("auto");
    expect(parseThemeMode("light")).toBe("light");
    expect(parseThemeMode("dark")).toBe("dark");
  });

  it("resolves effective dark mode across auto, light, and dark preferences", () => {
    expect(resolveThemeDark("auto", false)).toBe(false);
    expect(resolveThemeDark("auto", true)).toBe(true);
    expect(resolveThemeDark("light", false)).toBe(false);
    expect(resolveThemeDark("light", true)).toBe(false);
    expect(resolveThemeDark("dark", false)).toBe(true);
    expect(resolveThemeDark("dark", true)).toBe(true);
  });

  it("cycles cleanly through auto -> light -> dark -> auto", () => {
    expect(cycleThemeMode("auto")).toBe("light");
    expect(cycleThemeMode("light")).toBe("dark");
    expect(cycleThemeMode("dark")).toBe("auto");
  });
});
