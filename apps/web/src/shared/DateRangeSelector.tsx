import { DateField, DateRangePicker, ListBox, RangeCalendar, Select } from "@heroui/react";
import { type CalendarDate, parseDate } from "@internationalized/date";
import { useMemo } from "react";

import {
  type CustomDateRange,
  DATE_RANGE_OPTIONS,
  type DateRangePreset,
  defaultCustomDateRange,
} from "./dateRange";

export interface DateRangeSelectorProps {
  preset: DateRangePreset;
  onPresetChange: (preset: DateRangePreset) => void;
  customRange: CustomDateRange | null;
  onCustomRangeChange: (range: CustomDateRange) => void;
  timezone?: string;
}

function safeParseCalendarDate(ymd?: string): CalendarDate | null {
  if (!ymd) return null;
  try {
    return parseDate(ymd);
  } catch {
    return null;
  }
}

// 基于 HeroUI v3 Select + DateRangePicker + RangeCalendar 的统一时间范围选择器。
export function DateRangeSelector({
  preset,
  onPresetChange,
  customRange,
  onCustomRangeChange,
  timezone = "Asia/Shanghai",
}: DateRangeSelectorProps) {
  const effectiveCustom = useMemo(
    () => customRange ?? defaultCustomDateRange(timezone),
    [customRange, timezone],
  );

  const pickerValue = useMemo(() => {
    const start = safeParseCalendarDate(effectiveCustom.startDate);
    const end = safeParseCalendarDate(effectiveCustom.endDate);
    if (!start || !end) return null;
    return { start, end };
  }, [effectiveCustom]);

  return (
    <div className="flex flex-wrap items-center gap-2">
      <Select
        aria-label="选择统计时间范围"
        variant="secondary"
        value={preset}
        onChange={(k) => {
          if (k == null) return;
          const next = String(k) as DateRangePreset;
          if (next === "custom" && !customRange) {
            onCustomRangeChange(defaultCustomDateRange(timezone));
          }
          onPresetChange(next);
        }}
        className="w-36"
      >
        <Select.Trigger>
          <Select.Value />
          <Select.Indicator />
        </Select.Trigger>
        <Select.Popover>
          <ListBox>
            {DATE_RANGE_OPTIONS.map((opt) => (
              <ListBox.Item key={opt.id} id={opt.id} textValue={opt.label}>
                {opt.label}
                <ListBox.ItemIndicator />
              </ListBox.Item>
            ))}
          </ListBox>
        </Select.Popover>
      </Select>

      {preset === "custom" && (
        <DateRangePicker
          aria-label="选择自定义起止日期"
          value={pickerValue}
          onChange={(val) => {
            if (!val?.start || !val?.end) return;
            onCustomRangeChange({
              startDate: val.start.toString(),
              endDate: val.end.toString(),
            });
          }}
        >
          <DateField.Group variant="secondary" className="w-auto">
            <DateField.Input slot="start">
              {(segment) => <DateField.Segment segment={segment} />}
            </DateField.Input>
            <DateRangePicker.RangeSeparator />
            <DateField.Input slot="end">
              {(segment) => <DateField.Segment segment={segment} />}
            </DateField.Input>
            <DateField.Suffix>
              <DateRangePicker.Trigger>
                <DateRangePicker.TriggerIndicator />
              </DateRangePicker.Trigger>
            </DateField.Suffix>
          </DateField.Group>
          <DateRangePicker.Popover>
            <RangeCalendar aria-label="选择自定义日期范围">
              <RangeCalendar.Header>
                <RangeCalendar.NavButton slot="previous" />
                <RangeCalendar.Heading />
                <RangeCalendar.NavButton slot="next" />
              </RangeCalendar.Header>
              <RangeCalendar.Grid>
                <RangeCalendar.GridHeader>
                  {(day) => <RangeCalendar.HeaderCell>{day}</RangeCalendar.HeaderCell>}
                </RangeCalendar.GridHeader>
                <RangeCalendar.GridBody>
                  {(date) => <RangeCalendar.Cell date={date} />}
                </RangeCalendar.GridBody>
              </RangeCalendar.Grid>
            </RangeCalendar>
          </DateRangePicker.Popover>
        </DateRangePicker>
      )}
    </div>
  );
}
