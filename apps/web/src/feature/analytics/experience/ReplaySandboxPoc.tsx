import { Button, Card, Chip } from "@heroui/react";
import { useEffect, useMemo, useRef, useState } from "react";
import rrwebPlayer from "rrweb-player";
import rrwebPlayerCss from "rrweb-player/dist/style.css?inline";

import { buildSyntheticReplayWithXSS, sanitizeReplayEvents } from "./replaySanitizer";

// Phase 0 原型 2：验证 rrweb-player@2.4.0 在 Shadow DOM 隔离样式、强制拆卸 iframe 防 OOM，
// 以及 6 类恶意 XSS 载荷经事件流白名单净化后的零脚本执行门禁（规范 §9.2、总报告 T5）。
export function ReplaySandboxPoc() {
  const hostRef = useRef<HTMLDivElement | null>(null);
  const [mountCount, setMountCount] = useState(1);
  const [active, setActive] = useState(true);
  const [xssTriggered, setXssTriggered] = useState(false);

  const sanitized = useMemo(() => {
    const maliciousStream = buildSyntheticReplayWithXSS();
    return sanitizeReplayEvents(maliciousStream);
  }, [mountCount]);

  useEffect(() => {
    const win = window as Window & { __xss_replay?: number };
    delete win.__xss_replay;

    const host = hostRef.current;
    if (!host || !active) return;

    const shadow = host.shadowRoot ?? host.attachShadow({ mode: "open" });
    shadow.innerHTML = "";

    const styleEl = document.createElement("style");
    styleEl.textContent = `${rrwebPlayerCss}\n.rr-player { margin: 0 auto; border-radius: 10px; overflow: hidden; }`;
    shadow.appendChild(styleEl);

    const target = document.createElement("div");
    shadow.appendChild(target);

    const player = new rrwebPlayer({
      target,
      props: {
        events: sanitized.events as never,
        width: 760,
        height: 360,
        autoPlay: false,
        showController: true,
        UNSAFE_replayCanvas: false,
      },
    });

    const timer = window.setTimeout(() => {
      setXssTriggered(typeof win.__xss_replay !== "undefined");
    }, 250);

    return () => {
      window.clearTimeout(timer);
      try {
        player.pause();
        const replayer = player.getReplayer();
        if (replayer && typeof replayer.destroy === "function") {
          replayer.destroy();
        }
      } catch {
        // 清理期异常不得阻断后续 iframe 强制卸载。
      }
      // 显式拆空 Shadow DOM 与内部 iframe，避免 Svelte teardown 缺陷造成内存滞留。
      shadow.querySelectorAll("iframe").forEach((frame) => {
        frame.src = "about:blank";
        frame.remove();
      });
      shadow.innerHTML = "";
    };
  }, [active, sanitized]);

  const totalBlocked =
    sanitized.stats.strippedNodes + sanitized.stats.strippedAttributes + sanitized.stats.blockedURIs;

  return (
    <Card className="w-full border border-border">
      <Card.Header className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <Card.Title>原型 2：Session Replay Shadow DOM 隔离与 XSS 红队验证</Card.Title>
          <Card.Description>
            使用 rrweb-player@2.4.0 经 ?inline 注入 Shadow DOM 防 Svelte CSS 污染主控制台，并向快照与增量流注入 6 类 XSS 载荷验证零执行与卸载防 OOM。
          </Card.Description>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Chip color={xssTriggered ? "danger" : "success"} variant="soft" size="sm">
            <Chip.Label>{xssTriggered ? "XSS 逃逸告警" : "XSS 执行：0 次（通过）"}</Chip.Label>
          </Chip>
          <Chip color="accent" variant="soft" size="sm">
            <Chip.Label>
              已拦截：{totalBlocked} 项（节点 {sanitized.stats.strippedNodes} / 属性{" "}
              {sanitized.stats.strippedAttributes} / URI {sanitized.stats.blockedURIs}）
            </Chip.Label>
          </Chip>
        </div>
      </Card.Header>

      <Card.Content className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="primary" onPress={() => setMountCount((n) => n + 1)}>
            重放 6 向量 XSS 攻击流（第 {mountCount} 次）
          </Button>
          <Button size="sm" variant="secondary" onPress={() => setActive((v) => !v)}>
            {active ? "卸载播放器（检验 iframe 归零）" : "重新挂载播放器"}
          </Button>
        </div>

        <div className="min-h-[420px] rounded-xl border border-border bg-default/20 p-4">
          {active ? (
            <div ref={hostRef} data-testid="replay-shadow-host" />
          ) : (
            <div className="flex h-[360px] items-center justify-center text-sm text-muted">
              播放器已卸载，Shadow DOM 与内部 iframe 已强制释放。
            </div>
          )}
        </div>
      </Card.Content>
    </Card>
  );
}
