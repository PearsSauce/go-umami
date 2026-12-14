import { Button, Card, Chip } from "@heroui/react";
import { useEffect, useMemo, useRef, useState } from "react";

import {
  evaluateScenarioAlignment,
  HEATMAP_SCENARIOS,
  type HeatmapScenario,
  resolveHeatmapPoint,
  sanitizeHeatmapHtml,
} from "./heatmapEngine";

// Phase 0 原型 3：零权限 <iframe sandbox="" srcDoc> + Canvas 2D 高斯热力叠加 + 双策略坐标误差实测（T4）。
export function HeatmapSandboxPoc() {
  const [scenarioId, setScenarioId] = useState<HeatmapScenario["id"]>("webfont");
  const [xssTriggered, setXssTriggered] = useState(false);
  const canvasRef = useRef<HTMLCanvasElement | null>(null);

  const scenario = useMemo(
    () => HEATMAP_SCENARIOS.find((s) => s.id === scenarioId) ?? HEATMAP_SCENARIOS[0],
    [scenarioId],
  );
  const sanitized = useMemo(() => sanitizeHeatmapHtml(scenario.rawHtml), [scenario]);
  const allReports = useMemo(() => HEATMAP_SCENARIOS.map((s) => evaluateScenarioAlignment(s)), []);
  const currentReport = allReports.find((r) => r.scenarioId === scenario.id) ?? allReports[0];

  const previewW = 720;
  const scale = previewW / scenario.pageW;
  const previewH = Math.min(460, Math.round(scenario.pageH * scale));

  useEffect(() => {
    const win = window as Window & { __xss_heatmap?: number };
    delete win.__xss_heatmap;
    const timer = window.setTimeout(() => {
      setXssTriggered(typeof win.__xss_heatmap !== "undefined");
    }, 200);

    const canvas = canvasRef.current;
    if (canvas) {
      const ctx = canvas.getContext("2d");
      if (ctx) {
        ctx.clearRect(0, 0, canvas.width, canvas.height);
        for (const click of scenario.clicks) {
          const pt = resolveHeatmapPoint(click, previewW, Math.round(scenario.pageH * scale));
          if (pt.y > previewH) continue;
          const grad = ctx.createRadialGradient(pt.x, pt.y, 4, pt.x, pt.y, 42);
          grad.addColorStop(0, "rgba(239, 68, 68, 0.85)");
          grad.addColorStop(0.5, "rgba(249, 115, 22, 0.45)");
          grad.addColorStop(1, "rgba(249, 115, 22, 0)");
          ctx.fillStyle = grad;
          ctx.beginPath();
          ctx.arc(pt.x, pt.y, 42, 0, Math.PI * 2);
          ctx.fill();

          // 绘制真值十字准星，直观展示双策略对齐精度。
          const tx = click.truthX * scale;
          const ty = click.truthY * scale;
          ctx.strokeStyle = "#22c55e";
          ctx.lineWidth = 1.5;
          ctx.beginPath();
          ctx.moveTo(tx - 8, ty);
          ctx.lineTo(tx + 8, ty);
          ctx.moveTo(tx, ty - 8);
          ctx.lineTo(tx, ty + 8);
          ctx.stroke();
        }
      }
    }

    return () => window.clearTimeout(timer);
  }, [scenario, previewH, previewW, scale]);

  const allGatesPass = allReports.every((r) => r.ctaGatePass && r.tailGatePass) && !xssTriggered;

  return (
    <Card className="w-full border border-border">
      <Card.Header className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <Card.Title>原型 3：Heatmap 零权限沙箱与 3 类页面坐标误差实测</Card.Title>
          <Card.Description>
            采用 sandbox=&quot;&quot; 不透明源 iframe + script-src &apos;none&apos; 根治 Stored XSS，并以「全页比例 + CSS Selector 相对偏移」双策略应对跨域字体回退与长页漂移。
          </Card.Description>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Chip color={allGatesPass ? "success" : "danger"} variant="soft" size="sm">
            <Chip.Label>{allGatesPass ? "M0 坐标与 XSS 门禁全过" : "门禁未达标"}</Chip.Label>
          </Chip>
          <Chip color="accent" variant="soft" size="sm">
            <Chip.Label>已剥离恶意快照载荷：{sanitized.strippedCount} 处</Chip.Label>
          </Chip>
        </div>
      </Card.Header>

      <Card.Content className="flex flex-col gap-4">
        <div className="flex flex-wrap gap-2">
          {HEATMAP_SCENARIOS.map((item) => (
            <Button
              key={item.id}
              size="sm"
              variant={item.id === scenario.id ? "primary" : "secondary"}
              onPress={() => setScenarioId(item.id)}
            >
              {item.title}
            </Button>
          ))}
        </div>

        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          {allReports.map((rep) => {
            const meta = HEATMAP_SCENARIOS.find((s) => s.id === rep.scenarioId);
            return (
              <div
                key={rep.scenarioId}
                className={`rounded-xl border p-3 text-xs ${
                  rep.scenarioId === currentReport.scenarioId
                    ? "border-accent bg-accent/5"
                    : "border-border bg-surface"
                }`}
              >
                <div className="font-semibold text-foreground">{meta?.title}</div>
                <div className="mt-2 space-y-1 font-mono text-muted">
                  <div>
                    首屏 CTA 误差：双策略 <span className="text-foreground font-semibold">{rep.ctaErrorDualPx} px</span>
                    {" "}（纯像素 {rep.ctaErrorNaivePx} px；门禁 ≤ 12 px）
                  </div>
                  <div>
                    长页尾部漂移：双策略{" "}
                    <span className="text-foreground font-semibold">{rep.tailDriftDualPct}%</span>
                    {" "}（纯像素 {rep.tailDriftNaivePct}%；门禁 ≤ 2.0%）
                  </div>
                </div>
              </div>
            );
          })}
        </div>

        <div className="relative mx-auto overflow-hidden rounded-xl border border-border bg-black" style={{ width: previewW, height: previewH }}>
          <iframe
            title="heatmap-sandbox-preview"
            sandbox=""
            srcDoc={sanitized.html}
            style={{
              width: scenario.pageW,
              height: scenario.pageH,
              transform: `scale(${scale})`,
              transformOrigin: "top left",
              border: 0,
              pointerEvents: "none",
            }}
          />
          <canvas
            ref={canvasRef}
            width={previewW}
            height={previewH}
            className="pointer-events-none absolute inset-0"
          />
        </div>
      </Card.Content>
    </Card>
  );
}
