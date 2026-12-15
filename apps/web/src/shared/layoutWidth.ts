import type { AppRoute } from "./AppShell";

export type LayoutWidthTier = "standard" | "workbench";

export const LAYOUT_CONTAINER_CLASS: Record<LayoutWidthTier, string> = {
  standard: "max-w-[1280px]",
  workbench: "max-w-[1440px]",
};

// 表单阅读档最大宽度：用于设置页内部表单容器，左对齐于所属外层容器（标准 1280px 或工作台 1440px），避免切页时页头左边缘跳动。
export const FORM_READING_MAX_WIDTH_CLASS = "max-w-[960px]";

/**
 * 按当前路由映射外层画布宽度档位：
 * - 分析工作台档（1440px）：自定义看板、站点概览/实时/会话/事件/报表/体验分析，以及站点设置（外层保持与站点内兄弟 Tab 同一左基准线）。
 * - 标准管理档（1280px）：网站列表、短链、像素、团队、用户、分段与标注，以及全局设置（外层保持与全局导航兄弟页同一左基准线）。
 */
export function resolveLayoutWidthTier(route: AppRoute): LayoutWidthTier {
  if (route.section === "boards") {
    return "workbench";
  }
  if (route.section === "websites" && route.websiteId) {
    if (route.websiteTab === "segments") {
      return "standard";
    }
    return "workbench";
  }
  return "standard";
}
