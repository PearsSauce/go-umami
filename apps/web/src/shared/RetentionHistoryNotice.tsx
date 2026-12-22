import { Alert } from "@heroui/react";

import type { RetentionResponse } from "./apiClient";

export function RetentionHistoryNotice({ result }: { result: RetentionResponse }) {
  const since = result.detail_available_since;
  return (
    <Alert status="warning">
      <Alert.Indicator />
      <Alert.Content>
        <Alert.Title>历史数据不完整，无法准确计算留存</Alert.Title>
        <Alert.Description>
          {since && (
            <>完整明细从 {new Date(since).toLocaleString("zh-CN", { timeZone: result.timezone, hour12: false })}（{result.timezone}）开始。</>
          )}
          请缩短查询范围，或按站点时区选择完整自然日。
        </Alert.Description>
      </Alert.Content>
    </Alert>
  );
}
