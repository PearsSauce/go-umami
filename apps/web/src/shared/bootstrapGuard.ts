const HTTPS_UPGRADE_TS_KEY = "umami_https_upgrade_ts";
const HTTPS_UPGRADE_COOLDOWN_MS = 5000;

export interface UpgradeLocationLike {
  protocol: string;
  host: string;
  pathname: string;
  search: string;
  hash: string;
}

export interface UpgradeStorageLike {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
}

/**
 * 检测服务端已通过 HTTPS 下发页面但宿主 WebView（如 iOS QQ 打开裸域名）仍残留 http:// 文档基址的场景。
 * 若命中则返回规范 https:// 目标地址并记录短冷却时间戳防止异常循环；否则返回 null。
 */
export function resolveCanonicalHTTPSUpgrade(
  servedProto: string | null | undefined,
  loc: UpgradeLocationLike,
  storage?: UpgradeStorageLike | null,
  nowMs: number = Date.now(),
): string | null {
  if (servedProto !== "https" || loc.protocol !== "http:" || !loc.host) {
    return null;
  }
  try {
    const prevRaw = storage?.getItem(HTTPS_UPGRADE_TS_KEY);
    if (prevRaw) {
      const prevTs = Number(prevRaw);
      if (Number.isFinite(prevTs) && nowMs - prevTs >= 0 && nowMs - prevTs < HTTPS_UPGRADE_COOLDOWN_MS) {
        return null;
      }
    }
    storage?.setItem(HTTPS_UPGRADE_TS_KEY, String(nowMs));
  } catch {
    // 忽略隐私模式存储限制，仍继续完成一次性协议纠偏。
  }
  return `https://${loc.host}${loc.pathname}${loc.search}${loc.hash}`;
}
