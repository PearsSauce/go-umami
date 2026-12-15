import { Button, Chip, Link, Modal, Surface, ToggleButton, ToggleButtonGroup, toast } from "@heroui/react";
import { useMemo, useState } from "react";
import { encode, renderSVG } from "uqr";

import type { WorkspaceLinkItem } from "../../../shared/apiClient";
import { copyToClipboard } from "../../../shared/clipboard";
import { CopyIcon, DownloadIcon } from "../../../shared/icons";

export interface ShortLinkQrModalProps {
  item: WorkspaceLinkItem | null;
  fullUrl: string;
  onClose: () => void;
}

export type QrEccLevel = "M" | "H";

export interface QrVectorModel {
  size: number;
  data: boolean[][];
  path: string;
}

// 基于 ISO/IEC 18004 矩阵构建纯矢量路径，避免 dangerouslySetInnerHTML 拼接 SVG。
function buildQrPath(matrix: boolean[][]): string {
  const parts: string[] = [];
  for (let y = 0; y < matrix.length; y++) {
    const row = matrix[y];
    for (let x = 0; x < row.length; x++) {
      if (row[x]) {
        parts.push(`M${x},${y}h1v1h-1z`);
      }
    }
  }
  return parts.join("");
}

export function buildQrVectorModel(url: string, ecc: QrEccLevel = "M"): QrVectorModel | null {
  const clean = url.trim();
  if (!clean) return null;
  const encoded = encode(clean, { ecc, border: 2 });
  return {
    size: encoded.size,
    data: encoded.data,
    path: buildQrPath(encoded.data),
  };
}

export function ShortLinkQrModal({ item, fullUrl, onClose }: ShortLinkQrModalProps) {
  const [ecc, setEcc] = useState<QrEccLevel>("M");

  const qr = useMemo(() => buildQrVectorModel(fullUrl, ecc), [fullUrl, ecc]);

  const handleDownloadSvg = () => {
    if (!item || !fullUrl) return;
    const svgText = renderSVG(fullUrl, {
      ecc,
      border: 2,
      pixelSize: 12,
      whiteColor: "#ffffff",
      blackColor: "#0f172a",
    });
    const blob = new Blob([svgText], { type: "image/svg+xml;charset=utf-8" });
    const objectUrl = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = objectUrl;
    a.download = `qr-${item.slug}.svg`;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    URL.revokeObjectURL(objectUrl);
    toast.success(`已下载矢量二维码 qr-${item.slug}.svg`);
  };

  const handleDownloadPng = () => {
    if (!item || !qr) return;
    const targetPx = 512;
    const modulePx = Math.max(4, Math.floor(targetPx / qr.size));
    const canvasSize = modulePx * qr.size;
    const canvas = document.createElement("canvas");
    canvas.width = canvasSize;
    canvas.height = canvasSize;
    const ctx = canvas.getContext("2d");
    if (!ctx) return;

    ctx.fillStyle = "#ffffff";
    ctx.fillRect(0, 0, canvasSize, canvasSize);
    ctx.fillStyle = "#0f172a";
    for (let y = 0; y < qr.data.length; y++) {
      const row = qr.data[y];
      for (let x = 0; x < row.length; x++) {
        if (row[x]) {
          ctx.fillRect(x * modulePx, y * modulePx, modulePx, modulePx);
        }
      }
    }

    const dataUrl = canvas.toDataURL("image/png");
    const a = document.createElement("a");
    a.href = dataUrl;
    a.download = `qr-${item.slug}.png`;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    toast.success(`已下载高清二维码 qr-${item.slug}.png`);
  };

  return (
    <Modal.Backdrop
      isOpen={Boolean(item)}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <Modal.Container size="sm">
        <Modal.Dialog>
          <Modal.CloseTrigger />
          {item && qr && (
            <>
              <Modal.Header>
                <div className="flex items-center gap-2">
                  <Modal.Heading>短链二维码</Modal.Heading>
                  <Chip size="sm" variant="soft" color={item.enabled ? "success" : "default"}>
                    <Chip.Label>{item.enabled ? "启用" : "停用"}</Chip.Label>
                  </Chip>
                </div>
                <p className="mt-1 truncate text-xs text-muted">{item.name}</p>
              </Modal.Header>

              <Modal.Body className="flex flex-col items-center gap-4">
                <div className="rounded-2xl bg-white p-4 shadow-sm ring-1 ring-border/70">
                  <svg
                    role="img"
                    aria-label={`${item.name} 短链二维码`}
                    viewBox={`0 0 ${qr.size} ${qr.size}`}
                    className="h-52 w-52"
                    shapeRendering="crispEdges"
                  >
                    <rect width={qr.size} height={qr.size} fill="#ffffff" />
                    <path d={qr.path} fill="#0f172a" />
                  </svg>
                </div>

                <div className="flex w-full items-center justify-between gap-2">
                  <span className="text-xs text-muted">容错等级</span>
                  <ToggleButtonGroup
                    aria-label="选择二维码容错等级"
                    size="sm"
                    selectionMode="single"
                    disallowEmptySelection
                    selectedKeys={new Set([ecc])}
                    onSelectionChange={(keys) => {
                      const first = [...keys][0];
                      if (first === "M" || first === "H") setEcc(first);
                    }}
                  >
                    <ToggleButton id="M">标准 (M · 15%)</ToggleButton>
                    <ToggleButton id="H">高容错 (H · 30%)</ToggleButton>
                  </ToggleButtonGroup>
                </div>

                <Surface variant="secondary" className="w-full rounded-xl px-3.5 py-2.5 text-xs">
                  <div className="flex items-center justify-between gap-2">
                    <Link
                      href={fullUrl}
                      target="_blank"
                      rel="noreferrer"
                      className="truncate font-mono text-xs text-foreground"
                    >
                      {fullUrl}
                      <Link.Icon />
                    </Link>
                    <Button
                      size="sm"
                      variant="ghost"
                      onPress={() => void copyToClipboard(fullUrl, "短链地址已复制")}
                      className="shrink-0"
                    >
                      <CopyIcon className="h-3.5 w-3.5" />
                      <span>复制</span>
                    </Button>
                  </div>
                  {item.target_url && (
                    <div className="mt-1 truncate text-[11px] text-muted">目标：{item.target_url}</div>
                  )}
                </Surface>
              </Modal.Body>

              <Modal.Footer className="flex flex-wrap justify-between gap-2">
                <div className="flex items-center gap-2">
                  <Button size="sm" variant="secondary" onPress={handleDownloadSvg}>
                    <DownloadIcon className="h-3.5 w-3.5" />
                    <span>SVG</span>
                  </Button>
                  <Button size="sm" variant="primary" onPress={handleDownloadPng}>
                    <DownloadIcon className="h-3.5 w-3.5" />
                    <span>下载 PNG</span>
                  </Button>
                </div>
                <Button size="sm" variant="tertiary" onPress={onClose}>
                  关闭
                </Button>
              </Modal.Footer>
            </>
          )}
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
