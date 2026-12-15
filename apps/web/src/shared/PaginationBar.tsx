import { Pagination } from "@heroui/react";

import { formatExactNumber } from "./dateRange";

export interface PaginationBarProps {
  page: number;
  pageSize: number;
  total: number;
  onPageChange: (nextPage: number) => void;
  disabled?: boolean;
}

function buildPageSlots(page: number, totalPages: number): (number | "ellipsis-left" | "ellipsis-right")[] {
  if (totalPages <= 7) {
    return Array.from({ length: totalPages }, (_, i) => i + 1);
  }
  const slots: (number | "ellipsis-left" | "ellipsis-right")[] = [1];
  const left = Math.max(2, page - 1);
  const right = Math.min(totalPages - 1, page + 1);
  if (left > 2) slots.push("ellipsis-left");
  for (let p = left; p <= right; p++) {
    slots.push(p);
  }
  if (right < totalPages - 1) slots.push("ellipsis-right");
  slots.push(totalPages);
  return slots;
}

// 基于 HeroUI v3 Pagination 复合组件构建的统一服务端分页栏。
export function PaginationBar({ page, pageSize, total, onPageChange, disabled = false }: PaginationBarProps) {
  const totalPages = Math.max(1, Math.ceil(total / pageSize));
  if (total <= 0) return null;

  const startIdx = (page - 1) * pageSize + 1;
  const endIdx = Math.min(total, page * pageSize);
  const slots = buildPageSlots(page, totalPages);

  return (
    <Pagination aria-label="分页导航" size="sm" className="flex flex-wrap items-center justify-between gap-3 pt-1">
      <Pagination.Summary className="text-xs text-muted tabular-nums">
        显示第 {formatExactNumber(startIdx)} – {formatExactNumber(endIdx)} 条，共 {formatExactNumber(total)} 条
      </Pagination.Summary>
      {totalPages > 1 && (
        <Pagination.Content>
          <Pagination.Item>
            <Pagination.Previous
              isDisabled={disabled || page <= 1}
              onPress={() => onPageChange(Math.max(1, page - 1))}
            >
              <Pagination.PreviousIcon />
              <span>上一页</span>
            </Pagination.Previous>
          </Pagination.Item>

          {slots.map((slot) =>
            typeof slot === "number" ? (
              <Pagination.Item key={slot}>
                <Pagination.Link
                  isActive={slot === page}
                  isDisabled={disabled}
                  onPress={() => onPageChange(slot)}
                  className="tabular-nums"
                >
                  {slot}
                </Pagination.Link>
              </Pagination.Item>
            ) : (
              <Pagination.Item key={slot}>
                <Pagination.Ellipsis />
              </Pagination.Item>
            ),
          )}

          <Pagination.Item>
            <Pagination.Next
              isDisabled={disabled || page >= totalPages}
              onPress={() => onPageChange(Math.min(totalPages, page + 1))}
            >
              <span>下一页</span>
              <Pagination.NextIcon />
            </Pagination.Next>
          </Pagination.Item>
        </Pagination.Content>
      )}
    </Pagination>
  );
}
