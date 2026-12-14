// 热图采集分包：随点击事件落库权威页面几何元数据与双策略坐标（全页比例 + CSS Selector 相对偏移）。
(function () {
  const doc = document;
  const el = doc.currentScript as HTMLScriptElement | null;
  if (!el) return;

  const website = el.getAttribute("data-website-id") || "";
  if (!website) return;
  const endpoint = `${el.src.replace(/\/[^/]+$/, "")}/api/record`;

  const stableSelector = (node: Element | null): string => {
    if (!node) return "";
    if (node.id) return `#${CSS.escape(node.id)}`;
    const parts: string[] = [];
    let cur: Element | null = node;
    for (let depth = 0; cur && depth < 4 && cur !== doc.body; depth++) {
      const tag = cur.tagName.toLowerCase();
      const parent = cur.parentElement;
      if (!parent) break;
      const siblings = Array.from(parent.children).filter((c) => c.tagName === cur?.tagName);
      const idx = siblings.indexOf(cur) + 1;
      parts.unshift(siblings.length > 1 ? `${tag}:nth-of-type(${idx})` : tag);
      cur = parent;
    }
    return parts.join(">");
  };

  const queue: Record<string, unknown>[] = [];
  const flush = () => {
    if (queue.length === 0) return;
    const payload = JSON.stringify({ website, kind: "heatmap", events: queue.splice(0, queue.length) });
    if (navigator.sendBeacon) {
      navigator.sendBeacon(endpoint, payload);
    }
  };

  doc.addEventListener(
    "click",
    (e) => {
      const target = e.target instanceof Element ? e.target : null;
      const root = doc.documentElement;
      const pageW = Math.max(root.scrollWidth, window.innerWidth);
      const pageH = Math.max(root.scrollHeight, window.innerHeight);
      const rect = target?.getBoundingClientRect();
      queue.push({
        ts: Date.now(),
        url: location.pathname,
        pageW,
        pageH,
        viewportW: window.innerWidth,
        viewportH: window.innerHeight,
        dpr: window.devicePixelRatio || 1,
        rx: +(e.pageX / pageW).toFixed(5),
        ry: +(e.pageY / pageH).toFixed(5),
        selector: stableSelector(target),
        elRelX: rect && rect.width > 0 ? +((e.clientX - rect.left) / rect.width).toFixed(4) : 0,
        elRelY: rect && rect.height > 0 ? +((e.clientY - rect.top) / rect.height).toFixed(4) : 0,
      });
      if (queue.length >= 10) flush();
    },
    { passive: true },
  );

  window.addEventListener("visibilitychange", () => {
    if (doc.visibilityState === "hidden") flush();
  });
})();
