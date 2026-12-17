import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import "./styles/app.css";
import { App } from "./App";
import {
  getSafeSessionStorage,
  installChunkPreloadRecovery,
  resolveCanonicalHTTPSUpgrade,
} from "./shared/bootstrapGuard";

const safeStorage = getSafeSessionStorage();
const servedProto = document.querySelector('meta[name="umami-served-proto"]')?.getAttribute("content");
const upgradeTarget = resolveCanonicalHTTPSUpgrade(servedProto, window.location, safeStorage);

if (upgradeTarget) {
  window.location.replace(upgradeTarget);
} else {
  const rootEl = document.getElementById("root");
  // 防止宿主 WebView 在异常模块图下重复求值入口脚本导致多个 React Root 争抢同一 #root 节点。
  if (rootEl && rootEl.dataset.umamiMounted !== "1") {
    rootEl.dataset.umamiMounted = "1";
    installChunkPreloadRecovery(window, safeStorage);
    createRoot(rootEl).render(
      <StrictMode>
        <App />
      </StrictMode>,
    );
  }
}
