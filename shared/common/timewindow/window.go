// Package timewindow 统一概览与留存对精确时间桶的判据。
package timewindow

import "time"

// CanUseHours 要求两端均对齐，且区间中每个当地日界线都能用完整的 UTC 小时桶表达。
func CanUseHours(loc *time.Location, start, end time.Time) bool {
	return end.After(start) && WholeUTCHour(start) && WholeUTCHour(end) && wholeHourOffsets(loc, start, end)
}

// WholeUTCHour 判断时间点是否落在 UTC 小时桶边界。
func WholeUTCHour(t time.Time) bool {
	u := t.UTC()
	return u.Minute() == 0 && u.Second() == 0 && u.Nanosecond() == 0
}

// DayLabel 返回仅包含当地年月日的 UTC 日期，用于比较数据库 DATE 字段和枚举自然日。
func DayLabel(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// StartsLocalDay 按日期变化判断真实日界线。夏令时可能跳过午夜或让午夜出现两次。
func StartsLocalDay(t time.Time, loc *time.Location) bool {
	return DayLabel(t, loc).After(DayLabel(t.Add(-time.Nanosecond), loc))
}

// wholeHourOffsets 按时区切换点逐段校验，避免跨年查询漏掉半小时夏令时。
func wholeHourOffsets(loc *time.Location, start, end time.Time) bool {
	for ts := start.In(loc); ts.Before(end); {
		_, offset := ts.Zone()
		if offset%3600 != 0 {
			return false
		}
		_, next := ts.ZoneBounds()
		if next.IsZero() {
			return true
		}
		if !next.After(ts) {
			return false
		}
		ts = next
	}
	return true
}
