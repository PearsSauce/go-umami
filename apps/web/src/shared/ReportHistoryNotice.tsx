import { Alert } from "@heroui/react";

import type { AttributionResponse, ReportCoverage } from "./apiClient";
import { hasHistoryGap } from "./reportCoverage";

interface ReportHistoryNoticeProps {
  result: ReportCoverage & Partial<Pick<AttributionResponse, "lookback_coverage" | "unknown_conversions">>;
  timezone: string;
  label: string;
}

export function ReportHistoryNotice({ result, timezone, label }: ReportHistoryNoticeProps) {
  const missing = hasHistoryGap(result);
  if (!missing && result.lookback_coverage !== "history_gap") return null;

  const since = result.detail_available_since;
  const unknown = result.unknown_conversions ?? 0;
  const recommendation = label === "留存"
    ? "请缩短查询范围，或按站点时区选择完整自然日。"
    : "请选择明细完整的时间范围。";
  const attributionSummary = unknown > 0
    ? `转化总数完整，${unknown} 位转化访客的渠道无法确认，已单列为「来源未知」。`
    : "已保留所有可确认的转化及来源。缩短回溯期可查看覆盖完整的结果。";
  return (
    <Alert status="warning">
      <Alert.Indicator />
      <Alert.Content>
        <Alert.Title>{missing ? `历史数据不完整，无法准确计算${label}` : "归因回溯期的历史数据不完整"}</Alert.Title>
        <Alert.Description>
          {since && (
            <>完整明细从 {new Date(since).toLocaleString("zh-CN", { timeZone: timezone, hour12: false })}（{timezone}）开始。</>
          )}
          {missing ? recommendation : attributionSummary}
        </Alert.Description>
      </Alert.Content>
    </Alert>
  );
}
