import { toast } from "@heroui/react";

// 统一剪贴板复制工具：优先走 Clipboard API，不可用时安全降级，并通过全局 Toast 明确反馈成败。
export async function copyToClipboard(text: string, successMessage = "已复制到剪贴板"): Promise<boolean> {
  try {
    if (typeof navigator !== "undefined" && navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
      await navigator.clipboard.writeText(text);
    } else if (typeof document !== "undefined") {
      const textarea = document.createElement("textarea");
      textarea.value = text;
      textarea.setAttribute("readonly", "");
      textarea.style.position = "fixed";
      textarea.style.opacity = "0";
      document.body.appendChild(textarea);
      textarea.select();
      const copied = document.execCommand("copy");
      document.body.removeChild(textarea);
      if (!copied) {
        throw new Error("clipboard command rejected");
      }
    } else {
      throw new Error("clipboard unavailable");
    }
    toast.success(successMessage);
    return true;
  } catch {
    toast.danger("复制失败", {
      description: "当前浏览器未授予剪贴板权限，请手动选中复制。",
    });
    return false;
  }
}
