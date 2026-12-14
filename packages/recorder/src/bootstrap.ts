// 两阶段录制引导壳：未命中采样率的访客仅下载此极轻脚本（gzip <= 0.7 KB），不拉取 rrweb 录屏核心。
(function () {
  const doc = document;
  const el = doc.currentScript as HTMLScriptElement | null;
  if (!el) return;

  const base = el.src.replace(/\/[^/]+$/, "");
  const sampleRate = Number(el.getAttribute("data-sample-rate") || "0.15");
  const enableHeatmap = el.getAttribute("data-heatmap") === "true";
  const enableReplay = el.getAttribute("data-replay") === "true";

  const loadChunk = (name: string) => {
    const s = doc.createElement("script");
    s.async = true;
    s.src = `${base}/${name}`;
    s.setAttribute("data-website-id", el.getAttribute("data-website-id") || "");
    doc.head.appendChild(s);
  };

  if (enableHeatmap) {
    loadChunk("recorder-heatmap.js");
  }
  if (enableReplay && Math.random() < sampleRate) {
    loadChunk("recorder-replay.js");
  }
})();
