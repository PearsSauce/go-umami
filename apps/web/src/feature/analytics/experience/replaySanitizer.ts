// Replay 事件流白名单净化器（规范 §9.2、评估总报告 T5）。
// rrweb Replayer 回放 iframe 含 allow-same-origin，Shadow DOM 仅隔离样式、不是安全边界，
// 因此所有全量快照与增量 DOM 变更在进入 Replayer 前必须经过本净化器彻底剥离脚本与危险 URI。

export interface RrwebSerializedNode {
  type: number;
  id?: number;
  tagName?: string;
  attributes?: Record<string, unknown>;
  textContent?: string;
  childNodes?: RrwebSerializedNode[];
  [key: string]: unknown;
}

export interface RrwebEventLike {
  type: number;
  timestamp: number;
  data: Record<string, unknown>;
}

export interface SanitizeStats {
  strippedNodes: number;
  strippedAttributes: number;
  blockedURIs: number;
}

const BLOCKED_TAGS = new Set(["script", "object", "embed", "applet", "base", "noscript"]);
const URI_ATTRS = new Set(["href", "src", "xlink:href", "action", "formaction", "poster", "data"]);

function isDangerousURI(raw: unknown): boolean {
  if (typeof raw !== "string") return false;
  const normalized = raw.replace(/[\u0000-\u0020]+/g, "").toLowerCase();
  return (
    normalized.startsWith("javascript:") ||
    normalized.startsWith("vbscript:") ||
    normalized.startsWith("data:text/html") ||
    normalized.startsWith("data:image/svg+xml")
  );
}

function isDangerousMeta(attrs: Record<string, unknown> | undefined): boolean {
  if (!attrs) return false;
  const httpEquiv = String(attrs["http-equiv"] ?? "").toLowerCase().trim();
  return httpEquiv === "refresh" || httpEquiv === "set-cookie";
}

function sanitizeNode(node: RrwebSerializedNode, stats: SanitizeStats): RrwebSerializedNode | null {
  if (!node || typeof node !== "object") return null;

  const tag = typeof node.tagName === "string" ? node.tagName.toLowerCase() : "";
  if (tag && BLOCKED_TAGS.has(tag)) {
    stats.strippedNodes++;
    return null;
  }
  if (tag === "meta" && isDangerousMeta(node.attributes)) {
    stats.strippedNodes++;
    return null;
  }

  const next: RrwebSerializedNode = { ...node };

  if (node.attributes && typeof node.attributes === "object") {
    const cleanAttrs: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(node.attributes)) {
      const key = k.toLowerCase().trim();
      if (key.startsWith("on")) {
        stats.strippedAttributes++;
        continue;
      }
      if (tag === "iframe" && key === "srcdoc") {
        stats.strippedAttributes++;
        continue;
      }
      if (URI_ATTRS.has(key) && isDangerousURI(v)) {
        stats.blockedURIs++;
        continue;
      }
      if (key === "style" && typeof v === "string" && /expression\s*\(|javascript:/i.test(v)) {
        stats.strippedAttributes++;
        continue;
      }
      cleanAttrs[k] = v;
    }
    if (tag === "iframe") {
      // 嵌套 iframe 禁止脚本与同源访问，避免二次逃逸。
      cleanAttrs["sandbox"] = "";
    }
    next.attributes = cleanAttrs;
  }

  if (Array.isArray(node.childNodes)) {
    const cleanChildren: RrwebSerializedNode[] = [];
    for (const child of node.childNodes) {
      const cleaned = sanitizeNode(child, stats);
      if (cleaned) cleanChildren.push(cleaned);
    }
    next.childNodes = cleanChildren;
  }

  return next;
}

export function sanitizeReplayEvents(events: RrwebEventLike[]): {
  events: RrwebEventLike[];
  stats: SanitizeStats;
} {
  const stats: SanitizeStats = {
    strippedNodes: 0,
    strippedAttributes: 0,
    blockedURIs: 0,
  };

  const out: RrwebEventLike[] = [];
  for (const ev of events) {
    const clonedData: Record<string, unknown> = { ...ev.data };

    // FullSnapshot (type=2): data.node 为整棵序列化 DOM 树。
    if (ev.type === 2 && clonedData.node && typeof clonedData.node === "object") {
      const cleanedRoot = sanitizeNode(clonedData.node as RrwebSerializedNode, stats);
      if (!cleanedRoot) continue;
      clonedData.node = cleanedRoot;
    }

    // IncrementalSnapshot (type=3, source=0 Mutation): 清洗 adds 与 attributes 变更。
    if (ev.type === 3) {
      if (Array.isArray(clonedData.adds)) {
        const cleanAdds: unknown[] = [];
        for (const item of clonedData.adds as Array<Record<string, unknown>>) {
          if (item && item.node && typeof item.node === "object") {
            const cleaned = sanitizeNode(item.node as RrwebSerializedNode, stats);
            if (!cleaned) continue;
            cleanAdds.push({ ...item, node: cleaned });
          } else {
            cleanAdds.push(item);
          }
        }
        clonedData.adds = cleanAdds;
      }
      if (Array.isArray(clonedData.attributes)) {
        clonedData.attributes = (clonedData.attributes as Array<Record<string, unknown>>).map((entry) => {
          const attrs = (entry.attributes ?? {}) as Record<string, unknown>;
          const cleanAttrs: Record<string, unknown> = {};
          for (const [k, v] of Object.entries(attrs)) {
            const key = k.toLowerCase().trim();
            if (key.startsWith("on") || key === "srcdoc") {
              stats.strippedAttributes++;
              continue;
            }
            if (URI_ATTRS.has(key) && isDangerousURI(v)) {
              stats.blockedURIs++;
              continue;
            }
            cleanAttrs[k] = v;
          }
          return { ...entry, attributes: cleanAttrs };
        });
      }
    }

    out.push({ ...ev, data: clonedData });
  }

  return { events: out, stats };
}

// 构造包含 6 类典型 XSS 攻击向量的合成 rrweb 回放流，用于 Phase 0 红队门禁验证。
export function buildSyntheticReplayWithXSS(): RrwebEventLike[] {
  const baseTs = Date.now() - 4000;
  return [
    { type: 4, timestamp: baseTs, data: { href: "https://demo.example/pricing", width: 960, height: 540 } },
    {
      type: 2,
      timestamp: baseTs + 50,
      data: {
        initialOffset: { left: 0, top: 0 },
        node: {
          type: 0,
          id: 1,
          childNodes: [
            { type: 1, id: 2, name: "html", publicId: "", systemId: "" },
            {
              type: 2,
              id: 3,
              tagName: "html",
              attributes: { lang: "zh-CN" },
              childNodes: [
                {
                  type: 2,
                  id: 4,
                  tagName: "head",
                  attributes: {},
                  childNodes: [
                    {
                      type: 2,
                      id: 5,
                      tagName: "meta",
                      attributes: { "http-equiv": "refresh", content: "0;url=javascript:window.__xss_replay=6" },
                      childNodes: [],
                    },
                    {
                      type: 2,
                      id: 6,
                      tagName: "style",
                      attributes: {},
                      childNodes: [
                        {
                          type: 3,
                          id: 7,
                          textContent:
                            "body{margin:0;font-family:system-ui,sans-serif;background:#0f172a;color:#e2e8f0;padding:32px}.card{background:#1e293b;border:1px solid #334155;border-radius:12px;padding:24px;max-width:520px}.cta{display:inline-block;margin-top:16px;padding:10px 18px;border-radius:8px;background:#3b82f6;color:#fff;text-decoration:none;font-weight:600}",
                        },
                      ],
                    },
                  ],
                },
                {
                  type: 2,
                  id: 8,
                  tagName: "body",
                  attributes: {},
                  childNodes: [
                    {
                      type: 2,
                      id: 9,
                      tagName: "script",
                      attributes: {},
                      childNodes: [{ type: 3, id: 10, textContent: "window.__xss_replay = 1;" }],
                    },
                    {
                      type: 2,
                      id: 11,
                      tagName: "div",
                      attributes: { class: "card", onclick: "window.__xss_replay=2" },
                      childNodes: [
                        {
                          type: 2,
                          id: 12,
                          tagName: "h2",
                          attributes: {},
                          childNodes: [{ type: 3, id: 13, textContent: "Umami Replay 安全净化验证页" }],
                        },
                        {
                          type: 2,
                          id: 14,
                          tagName: "p",
                          attributes: {},
                          childNodes: [
                            {
                              type: 3,
                              id: 15,
                              textContent: "该快照中原始携带 6 类 XSS 载荷，进入 Replayer 前已被白名单净化器全部移除。",
                            },
                          ],
                        },
                        {
                          type: 2,
                          id: 16,
                          tagName: "img",
                          attributes: { src: "x", onerror: "window.__xss_replay=3", alt: "sanitized-img" },
                          childNodes: [],
                        },
                        {
                          type: 2,
                          id: 17,
                          tagName: "a",
                          attributes: { class: "cta", href: "javascript:window.__xss_replay=4" },
                          childNodes: [{ type: 3, id: 18, textContent: "立即试用" }],
                        },
                        {
                          type: 2,
                          id: 19,
                          tagName: "iframe",
                          attributes: { srcdoc: "<script>parent.__xss_replay=5</script>", title: "nested" },
                          childNodes: [],
                        },
                      ],
                    },
                  ],
                },
              ],
            },
          ],
        },
      },
    },
    // 增量 DOM 变更中再注入一次 <svg onload> 与 onerror 属性，验证增量流净化。
    {
      type: 3,
      timestamp: baseTs + 900,
      data: {
        source: 0,
        texts: [],
        attributes: [{ id: 11, attributes: { onmouseover: "window.__xss_replay=7" } }],
        removes: [],
        adds: [
          {
            parentId: 11,
            nextId: null,
            node: {
              type: 2,
              id: 20,
              tagName: "svg",
              attributes: { onload: "window.__xss_replay=8", width: "16", height: "16" },
              childNodes: [],
            },
          },
        ],
      },
    },
    {
      type: 3,
      timestamp: baseTs + 1800,
      data: {
        source: 1,
        positions: [
          { x: 120, y: 120, id: 11, timeOffset: 0 },
          { x: 180, y: 200, id: 17, timeOffset: 300 },
        ],
      },
    },
  ];
}
