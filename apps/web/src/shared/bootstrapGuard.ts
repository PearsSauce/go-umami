const HTTPS_UPGRADE_TS_KEY = "umami_https_upgrade_ts";
const HTTPS_UPGRADE_COOLDOWN_MS = 5000;
const CHUNK_RELOAD_TS_KEY = "umami_chunk_reload_ts";
const CHUNK_RELOAD_COOLDOWN_MS = 15000;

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

export interface PreloadEventLike {
  preventDefault(): void;
}

export interface PreloadEventTargetLike {
  addEventListener(type: string, listener: (event: PreloadEventLike) => void): void;
  removeEventListener(type: string, listener: (event: PreloadEventLike) => void): void;
}

/**
 * 安全获取 sessionStorage；在禁用本地存储或受限 WebView 环境中返回 null 而不中断启动。
 */
export function getSafeSessionStorage(): UpgradeStorageLike | null {
  try {
    return window.sessionStorage;
  } catch {
    return null;
  }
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

/**
 * 判定遇到 Vite 动态分片加载失败时是否允许自动整页刷新：
 * 仅在 sessionStorage 可用且距离上次分片自动刷新已超过冷却窗口（15 秒）时放行，
 * 避免离线、CDN 故障或禁存储隐私模式下陷入无限刷新循环。
 */
export function shouldReloadOnChunkPreloadError(
  storage?: UpgradeStorageLike | null,
  nowMs: number = Date.now(),
): boolean {
  if (!storage) {
    return false;
  }
  try {
    const prevRaw = storage.getItem(CHUNK_RELOAD_TS_KEY);
    if (prevRaw) {
      const prevTs = Number(prevRaw);
      if (Number.isFinite(prevTs) && nowMs - prevTs >= 0 && nowMs - prevTs < CHUNK_RELOAD_COOLDOWN_MS) {
        return false;
      }
    }
    storage.setItem(CHUNK_RELOAD_TS_KEY, String(nowMs));
    return true;
  } catch {
    return false;
  }
}

/**
 * 注册全局 vite:preloadError 兜底监听器：
 * 发版替换带哈希静态分片后，旧标签页切页触发分片 404 时静默执行一次整页刷新以拉取新版 index.html；
 * 同一时刻多个并发分片同时报错仅触发一次刷新；冷却期内不再自动刷新，交由 ErrorBoundary 呈现手动刷新入口。
 */
export function installChunkPreloadRecovery(
  target: PreloadEventTargetLike,
  storage?: UpgradeStorageLike | null,
  reload: () => void = () => window.location.reload(),
  now: () => number = () => Date.now(),
): () => void {
  let reloading = false;
  const onPreloadError = (event: PreloadEventLike) => {
    if (reloading) {
      event.preventDefault();
      return;
    }
    if (!shouldReloadOnChunkPreloadError(storage, now())) {
      return;
    }
    reloading = true;
    event.preventDefault();
    reload();
  };
  target.addEventListener("vite:preloadError", onPreloadError);
  return () => {
    target.removeEventListener("vite:preloadError", onPreloadError);
  };
}
