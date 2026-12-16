import { CodeBlock } from "@heroui-pro/react/code-block";
import { Timeline } from "@heroui-pro/react/timeline";
import { Alert, Button, Chip, Drawer, EmptyState, ScrollShadow, Skeleton, Surface } from "@heroui/react";
import { useEffect, useMemo, useState } from "react";

import { type EventDetailItem, fetchOverviewEvents } from "../../../shared/apiClient";
import { formatRegionShortName } from "../../../shared/chinaRegions";
import { lookupCountryByAlpha2 } from "../../../shared/countryGeo";
import { formatDateTime, formatDurationSeconds, formatExactNumber } from "../../../shared/dateRange";

export interface SessionJourneyDrawerProps {
  isOpen: boolean;
  onClose: () => void;
  token: string;
  websiteId: string;
  visitId: string;
  sessionSeq?: number;
  startAt: string;
  endAt: string;
  timezone: string;
  highlightEventId?: string;
}

export function formatGeoLocation(country?: string, region?: string, city?: string): string {
  const code = country?.trim().toUpperCase() ?? "";
  const geo = code ? lookupCountryByAlpha2(code) : null;
  const countryName = geo?.name ?? code;
  const reg = formatRegionShortName(region ?? "", code);
  const ct = city?.trim() ?? "";
  if (code === "CN") {
    if (reg && ct && reg !== ct) return `中国 · ${reg} · ${ct}`;
    if (ct) return `中国 · ${ct}`;
    if (reg) return `中国 · ${reg}`;
    return "中国";
  }
  const parts: string[] = [];
  if (countryName) parts.push(countryName);
  if (reg && reg !== countryName) parts.push(reg);
  if (ct && ct !== reg) parts.push(ct);
  return parts.join(" · ") || "—";
}

// 访客会话轨迹详情抽屉：基于 HeroUI v3 Drawer + HeroUI Pro Timeline / CodeBlock 展示单次访问的完整行为路径与属性载荷。
export function SessionJourneyDrawer({
  isOpen,
  onClose,
  token,
  websiteId,
  visitId,
  sessionSeq,
  startAt,
  endAt,
  timezone,
  highlightEventId,
}: SessionJourneyDrawerProps) {
  const [events, setEvents] = useState<EventDetailItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!isOpen || !visitId) return;
    let cancelled = false;
    setLoading(true);
    setError(null);
    void fetchOverviewEvents(token, websiteId, {
      startAt,
      endAt,
      visitId,
      limit: 200,
    })
      .then((res) => {
        if (!cancelled) {
          // 服务端按时间倒序返回，会话轨迹抽屉按时间正序还原访客真实操作路径。
          setEvents([...res.items].reverse());
        }
      })
      .catch((err) => {
        if (!cancelled) setError(err instanceof Error ? err.message : "加载会话轨迹失败");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [isOpen, token, websiteId, visitId, startAt, endAt]);

  const summary = useMemo(() => {
    if (events.length === 0) return null;
    const first = events[0];
    const last = events[events.length - 1];
    const pvCount = events.filter((e) => e.event_type === 1).length;
    const evCount = events.filter((e) => e.event_type === 2).length;
    const durSec = Math.max(
      0,
      Math.round((new Date(last.created_at).getTime() - new Date(first.created_at).getTime()) / 1000),
    );
    return {
      location: formatGeoLocation(first.country, first.region, first.city),
      env: [first.browser, first.os, first.device].filter(Boolean).join(" · ") || "—",
      referrer: first.referrer_domain || "(直接访问)",
      pvCount,
      evCount,
      durSec,
      startedAt: first.created_at,
    };
  }, [events]);

  return (
    <Drawer.Backdrop isOpen={isOpen} onOpenChange={(open) => !open && onClose()} variant="blur">
      <Drawer.Content placement="right">
        <Drawer.Dialog className="flex h-full w-[92vw] max-w-[600px] flex-col sm:w-[580px]">
          <Drawer.CloseTrigger />
          <Drawer.Header className="border-b border-border/70 pb-4">
            <div className="flex flex-wrap items-center gap-2 pr-8">
              <Drawer.Heading>会话访问轨迹</Drawer.Heading>
              <Chip size="sm" variant="soft" color="accent">
                <Chip.Label className="font-mono text-[11px]">
                  {sessionSeq ? `#${sessionSeq} · ` : ""}
                  {visitId.slice(0, 8)}
                </Chip.Label>
              </Chip>
            </div>
            <p className="mt-1 text-xs text-muted">按时间顺序完整还原本次访问的页面浏览、自定义事件与属性载荷</p>
          </Drawer.Header>

          <Drawer.Body className="flex min-h-0 flex-1 flex-col p-0">
            <ScrollShadow className="flex flex-1 flex-col gap-4 overflow-y-auto px-6 py-4">
            {error && (
              <Alert status="danger">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description>{error}</Alert.Description>
                </Alert.Content>
              </Alert>
            )}

            {loading ? (
              <div className="flex flex-col gap-4 py-2" role="status" aria-label="正在加载会话行为轨迹">
                <Surface variant="secondary" className="grid grid-cols-3 gap-3 rounded-xl p-4">
                  <Skeleton className="h-8 rounded-md" />
                  <Skeleton className="h-8 rounded-md" />
                  <Skeleton className="h-8 rounded-md" />
                </Surface>
                {Array.from({ length: 5 }).map((_, idx) => (
                  <div key={idx} className="flex items-start gap-3 px-2">
                    <Skeleton className="mt-1 h-3 w-3 shrink-0 rounded-full" />
                    <div className="flex flex-1 flex-col gap-1.5">
                      <Skeleton className="h-4 w-52 rounded" />
                      <Skeleton className="h-3 w-36 rounded" />
                    </div>
                  </div>
                ))}
              </div>
            ) : events.length === 0 ? (
              <EmptyState className="py-16 text-center text-xs text-muted">
                当前时间窗内未查询到该会话的行为记录
              </EmptyState>
            ) : (
              <>
                {summary && (
                  <Surface variant="secondary" className="grid grid-cols-2 gap-3 rounded-xl p-4 text-xs sm:grid-cols-3">
                    <div>
                      <div className="text-[11px] text-muted">地理归属</div>
                      <div className="mt-0.5 font-medium text-foreground">{summary.location}</div>
                    </div>
                    <div>
                      <div className="text-[11px] text-muted">客户端环境</div>
                      <div className="mt-0.5 font-medium text-foreground">{summary.env}</div>
                    </div>
                    <div>
                      <div className="text-[11px] text-muted">来源域名</div>
                      <div className="mt-0.5 truncate font-medium text-foreground">{summary.referrer}</div>
                    </div>
                    <div>
                      <div className="text-[11px] text-muted">浏览量 / 自定义事件</div>
                      <div className="mt-0.5 font-medium text-foreground tabular-nums">
                        {formatExactNumber(summary.pvCount)} 浏览 · {formatExactNumber(summary.evCount)} 事件
                      </div>
                    </div>
                    <div>
                      <div className="text-[11px] text-muted">停留时长</div>
                      <div className="mt-0.5 font-medium text-foreground tabular-nums">
                        {formatDurationSeconds(summary.durSec)}
                      </div>
                    </div>
                    <div>
                      <div className="text-[11px] text-muted">开始时间</div>
                      <div className="mt-0.5 font-mono text-[11px] text-foreground tabular-nums">
                        {formatDateTime(summary.startedAt, timezone)}
                      </div>
                    </div>
                  </Surface>
                )}

                <Surface variant="default" className="rounded-xl p-4 ring-1 ring-border/70">
                  <Timeline size="sm" density="comfortable" aria-label="会话事件时间线">
                    {events.map((ev, idx) => {
                      const isEvent = ev.event_type === 2;
                      const isHighlighted = highlightEventId === ev.event_id;
                      const propsJson =
                        ev.props && Object.keys(ev.props).length > 0 ? JSON.stringify(ev.props, null, 2) : "";
                      return (
                        <Timeline.Item
                          key={ev.event_id}
                          status={isHighlighted ? "current" : isEvent ? "warning" : idx === 0 ? "success" : "muted"}
                        >
                          <Timeline.Marker>
                            <span className="h-2 w-2 rounded-full bg-current" />
                          </Timeline.Marker>
                          <Timeline.Content>
                            <div
                              className={`flex flex-col gap-1.5 rounded-lg text-xs ${
                                isHighlighted ? "bg-accent/10 p-2 ring-1 ring-accent/40" : ""
                              }`}
                            >
                              <div className="flex flex-wrap items-center justify-between gap-2">
                                <div className="flex min-w-0 items-center gap-2">
                                  <Chip size="sm" variant="soft" color={isEvent ? "accent" : "default"}>
                                    <Chip.Label>{isEvent ? "事件" : "浏览"}</Chip.Label>
                                  </Chip>
                                  <span className="truncate font-mono font-medium text-foreground">
                                    {ev.event_name || ev.url_path}
                                  </span>
                                </div>
                                <span className="shrink-0 font-mono text-[11px] text-muted tabular-nums">
                                  {formatDateTime(ev.created_at, timezone)}
                                </span>
                              </div>
                              {ev.event_name && (
                                <div className="truncate font-mono text-[11px] text-muted">页面：{ev.url_path}</div>
                              )}
                              {ev.utm_source && (
                                <div className="text-[11px] text-muted">UTM 来源：{ev.utm_source}</div>
                              )}
                              {propsJson && (
                                <CodeBlock className="my-1">
                                  <CodeBlock.Header>
                                    <span className="text-[11px] text-muted">事件属性载荷（JSON）</span>
                                    <CodeBlock.CopyButton code={propsJson} aria-label="复制事件属性 JSON" />
                                  </CodeBlock.Header>
                                  <CodeBlock.Code code={propsJson} language="json" />
                                </CodeBlock>
                              )}
                            </div>
                          </Timeline.Content>
                        </Timeline.Item>
                      );
                    })}
                  </Timeline>
                </Surface>
              </>
            )}
            </ScrollShadow>
          </Drawer.Body>

          <Drawer.Footer className="border-t border-border/70 pt-3">
            <Button size="sm" variant="secondary" onPress={onClose}>
              关闭
            </Button>
          </Drawer.Footer>
        </Drawer.Dialog>
      </Drawer.Content>
    </Drawer.Backdrop>
  );
}
