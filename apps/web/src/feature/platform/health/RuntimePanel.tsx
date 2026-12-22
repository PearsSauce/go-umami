import { Alert, Button, Card, Chip, Spinner } from "@heroui/react";
import { useEffect, useState } from "react";

import { getRuntimeHealth, type RuntimeHealth } from "../../../shared/apiClient";

const sources: Record<string, string> = {
  events: "主事件", vitals: "Web Vitals", telemetry: "前端错误", link_hits: "短链命中",
  primary: "主库", replica: "只读副本",
};
const messages: Record<string, string> = {
  capacity: "队列容量告急", stopped: "已停止写入，请检查磁盘和服务日志", oldest: "最早的记录已等待超过 60 秒",
  growing: "待写入数量持续增长", loss: "出现新的拒绝或丢弃记录", flush_errors: "近 5 分钟批刷失败率超过 1%",
  pool_busy: "连接池使用率持续超过 85%", probe_failed: "暂时无法读取运行指标", rollup: "汇总已延迟超过 5 分钟",
  backfill: "等待回填已超过 24 小时", compression: "最近一次压缩任务失败", lag: "复制延迟超过 30 秒",
  gc: "数据清理已连续失败至少两次", preflight: "数据库预检需要处理，请执行 db check 核对",
};
const seconds = (n?: number | null) => {
  if (n == null) return "未知";
  if (n < 60) return `${n} 秒`;
  if (n < 3600) return `${Math.floor(n / 60)} 分 ${n % 60} 秒`;
  return `${Math.floor(n / 3600)} 小时 ${Math.floor(n / 60) % 60} 分`;
};

export function RuntimePanel({ token }: { token: string }) {
  const [snapshot, setSnapshot] = useState<RuntimeHealth>();
  const [failed, setFailed] = useState(false);
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const data = await getRuntimeHealth(token, controller.signal);
        if (controller.signal.aborted) return;
        setSnapshot(data);
        setFailed(false);
      } catch {
        if (!controller.signal.aborted) setFailed(true);
      } finally {
        if (!controller.signal.aborted) timer = setTimeout(poll, 15000);
      }
    };
    void poll();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [token, refresh]);

  const s = snapshot;
  const b = s?.backlog;
  const critical = s?.alerts.some((alert) => alert.level === "critical");
  const stale = failed || (s && Date.now() - Date.parse(s.sampled_at) > 60000);
  return (
    <div className="flex flex-col gap-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-semibold text-foreground">实例运行状态</h2>
          <p className="text-xs text-muted">
            每 15 秒刷新{s && <> · 最近采样 {new Date(s.sampled_at).toLocaleString("zh-CN", { hour12: false })}</>}
          </p>
        </div>
        <Button size="sm" variant="secondary" onPress={() => setRefresh((n) => n + 1)}>刷新状态</Button>
      </div>
      {!s && !failed && <Spinner aria-label="正在读取运行状态" />}
      {stale && <Alert status="warning"><Alert.Indicator /><Alert.Content>
        <Alert.Title>暂时无法获取最新状态</Alert.Title>
        <Alert.Description>{s ? "以下为上次采样结果。" : "请稍后重试。"}</Alert.Description>
      </Alert.Content></Alert>}
      {s && <>
        <div aria-live="polite">
          {s.alerts.length > 0 ? (
            <Alert status={critical ? "danger" : "warning"}>
              <Alert.Indicator />
              <Alert.Content>
                <Alert.Title>{s.alerts.length} 项运行告警</Alert.Title>
                <Alert.Description>
                  {s.alerts.map((a) => (
                    <span className="block" key={a.source + a.code}>
                      {a.level === "critical" ? "严重" : "预警"} · {sources[a.source] ?? a.source} · {messages[a.code] ?? a.code}
                    </span>
                  ))}
                </Alert.Description>
              </Alert.Content>
            </Alert>
          ) : !stale && <Chip color="success" size="sm" variant="soft">当前无运行告警</Chip>}
        </div>
        <Card>
          <Card.Header>
            <div>
              <Card.Title>采集队列</Card.Title>
              <Card.Description>队列数量为实时快照，累计计数从本次服务启动开始。</Card.Description>
            </div>
          </Card.Header>
          <Card.Content className="overflow-x-auto">
            <table className="w-full whitespace-nowrap text-right text-xs tabular-nums">
              <thead className="text-muted"><tr>
                {["通道", "待写入", "容量使用", "最长等待", "批刷失败 / 总批次", "5 分钟失败率", "拒绝 / 丢弃"].map((title) => (
                  <th className="px-2 pb-2 font-medium first:pl-0 first:text-left" key={title}>{title}</th>
                ))}
              </tr></thead>
              <tbody>{s.queues.map((q) => {
                const ratio = q.capacity_bytes ? (q.used_bytes ?? 0) / q.capacity_bytes : q.pending / (q.capacity || 1);
                return (
                  <tr key={q.name} className="border-t border-divider">
                    <th className="py-3 text-left font-medium">{sources[q.name] ?? q.name}
                      <span className="block text-[11px] text-muted">{q.stopped ? "已停收" : q.persistent ? "磁盘" : "内存"}</span>
                    </th>
                    <td className="px-2">{q.pending.toLocaleString()}</td>
                    <td className="px-2">
                      <span className={ratio >= 0.9 ? "text-danger" : ""}>{(100 * ratio).toFixed(1)}%</span>
                      <span className="block text-[11px] text-muted">{q.capacity_bytes ? `${q.capacity_bytes / 1048576} MiB` : `${q.capacity} 条`}</span>
                    </td>
                    <td className="px-2">{q.pending ? seconds(q.oldest_seconds) : "—"}</td>
                    <td className="px-2">{q.flush_failures} / {q.flush_failures + q.flush_successes}</td>
                    <td className="px-2">{(q.failure_ratio_5m * 100).toFixed(2)}%</td>
                    <td className="px-2">{q.rejected} / {q.dropped}</td>
                  </tr>
                );
              })}</tbody>
            </table>
          </Card.Content>
        </Card>
        <Card>
          <Card.Header>
            <div>
              <Card.Title>数据库与后台任务</Card.Title>
              <Card.Description>
                {s.timescale_version ? `TimescaleDB ${s.timescale_version}` : "PostgreSQL"} · {{
                  ready: "预检正常", blocked: "预检阻断", unknown: "预检状态未知",
                  degraded: s.timescale_version ? "需要核对超表或压缩策略" : "普通模式，未启用超表压缩",
                }[s.database_status]}
              </Card.Description>
            </div>
          </Card.Header>
          <Card.Content>
            <dl className="grid grid-cols-2 gap-5 text-sm tabular-nums sm:grid-cols-3">
              {[
                ["待汇总", b ? `${b.pending_batches} 批 · ${seconds(b.rollup_seconds)}` : "未知"],
                ["待回填", b ? `${b.pending_backfills} 站 · ${seconds(b.backfill_seconds)}` : "未知"],
                ["清理连续失败", `${s.gc_consecutive_failures} 次`],
                ...s.pools.map((p) => [`${sources[p.name]}连接占用`, `${p.acquired} / ${p.capacity}`]),
                ["副本延迟", s.replica_configured ? seconds(s.replica_lag_seconds) : "未配置"],
                ["压缩失败任务", !b || s.database_status === "unknown" ? "未知" : s.timescale_version ? `${b.failed_compression_jobs} 个` : "未启用"],
              ].map(([label, value]) => <div key={label}><dt className="text-xs text-muted">{label}</dt><dd className="mt-1 font-medium">{value}</dd></div>)}
            </dl>
          </Card.Content>
        </Card>
      </>}
    </div>
  );
}
