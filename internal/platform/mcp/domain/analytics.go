package domain

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"
)

// ResolvedWindow 描述经过时区对齐与边界校验的当期与环比上一周期时间窗。
type ResolvedWindow struct {
	RangeLabel  string    `json:"range"`
	Timezone    string    `json:"timezone"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	AllTime     bool      `json:"all_time"`
	HasPrevious bool      `json:"has_previous"`
	PrevStart   time.Time `json:"prev_start,omitempty"`
	PrevEnd     time.Time `json:"prev_end,omitempty"`
}

// ComputedKPIs 由服务端预计算核心计数与派生比率，避免大模型自行心算误差。
type ComputedKPIs struct {
	Pageviews           int64   `json:"pageviews"`
	Visitors            uint64  `json:"visitors"`
	Visits              int64   `json:"visits"`
	Events              int64   `json:"events"`
	Bounces             int64   `json:"bounces"`
	BounceRatePct       float64 `json:"bounce_rate_pct"`
	AvgVisitDurationSec float64 `json:"avg_visit_duration_sec"`
	PagesPerVisit       float64 `json:"pages_per_visit"`
	PagesPerVisitor     float64 `json:"pages_per_visitor"`
}

// MetricDelta 表示单项指标相较上一周期的绝对差值与百分比增减。
type MetricDelta struct {
	Current  float64  `json:"current"`
	Previous float64  `json:"previous"`
	Delta    float64  `json:"delta"`
	DeltaPct *float64 `json:"delta_pct,omitempty"`
}

// KPIComparison 聚合当期核心 KPI 与上一周期逐项环比变化。
type KPIComparison struct {
	Pageviews           MetricDelta `json:"pageviews"`
	Visitors            MetricDelta `json:"visitors"`
	Visits              MetricDelta `json:"visits"`
	Events              MetricDelta `json:"events"`
	BounceRatePct       MetricDelta `json:"bounce_rate_pct"`
	AvgVisitDurationSec MetricDelta `json:"avg_visit_duration_sec"`
}

// AnomalyDay 标记时序中相对周期中位数存在显著偏离的日期，辅助 Agent 快速定位波动事件。
type AnomalyDay struct {
	Date            string  `json:"date"`
	Pageviews       int64   `json:"pageviews"`
	Visitors        uint64  `json:"visitors"`
	MedianPageviews float64 `json:"median_pageviews"`
	DeviationPct    float64 `json:"deviation_pct"`
	Direction       string  `json:"direction"`
}

// FlatFilters 定义面向 Agent 的扁平维度筛选入参。
type FlatFilters struct {
	URLPath        string `json:"url_path,omitempty" jsonschema:"Exact URL path filter, e.g. /pricing"`
	ReferrerDomain string `json:"referrer_domain,omitempty" jsonschema:"Exact referrer domain filter, e.g. google.com"`
	Country        string `json:"country,omitempty" jsonschema:"Exact ISO country code filter, e.g. CN or US"`
	Region         string `json:"region,omitempty" jsonschema:"Exact region or province code filter"`
	City           string `json:"city,omitempty" jsonschema:"Exact city name filter"`
	Device         string `json:"device,omitempty" jsonschema:"Exact device type filter, e.g. desktop, mobile, tablet"`
	Browser        string `json:"browser,omitempty" jsonschema:"Exact browser filter, e.g. chrome, safari"`
	OS             string `json:"os,omitempty" jsonschema:"Exact operating system filter, e.g. iOS, macOS, Windows"`
	UTMSource      string `json:"utm_source,omitempty" jsonschema:"Exact utm_source filter"`
	EventName      string `json:"event_name,omitempty" jsonschema:"Exact custom event name filter"`
}

var dimensionAliases = map[string]string{
	"url":             "url_path",
	"path":            "url_path",
	"page":            "url_path",
	"url_path":        "url_path",
	"referrer":        "referrer_domain",
	"source":          "referrer_domain",
	"referrer_domain": "referrer_domain",
	"country":         "country",
	"region":          "region",
	"province":        "region",
	"city":            "city",
	"device":          "device",
	"browser":         "browser",
	"os":              "os",
	"utm_source":      "utm_source",
	"utm":             "utm_source",
	"event":           "event_name",
	"event_name":      "event_name",
}

// NormalizeDimension 将 Agent 常见自然语言维度别名映射至后端受控列白名单。
func NormalizeDimension(raw string) (string, error) {
	key := strings.ToLower(strings.TrimSpace(raw))
	if key == "" {
		return "url_path", nil
	}
	col, ok := dimensionAliases[key]
	if !ok {
		return "", fmt.Errorf("%w: unsupported dimension %q (allowed: url_path, referrer_domain, country, region, city, device, browser, os, utm_source, event_name)", ErrInvalidArgument, raw)
	}
	return col, nil
}

// BuildFilters 将扁平筛选对象转换为白名单 FilterClause 切片。
func BuildFilters(f FlatFilters) []FilterClause {
	pairs := []struct {
		col string
		val string
	}{
		{"url_path", f.URLPath},
		{"referrer_domain", f.ReferrerDomain},
		{"country", f.Country},
		{"region", f.Region},
		{"city", f.City},
		{"device", f.Device},
		{"browser", f.Browser},
		{"os", f.OS},
		{"utm_source", f.UTMSource},
		{"event_name", f.EventName},
	}
	out := make([]FilterClause, 0, len(pairs))
	for _, p := range pairs {
		v := strings.TrimSpace(p.val)
		if v == "" {
			continue
		}
		out = append(out, FilterClause{Column: p.col, Value: v})
	}
	return out
}

// ResolveTimeRange 将相对窗口（24h/7d/30d/90d/all）或起止自然日解析为 UTC 时间区间与等长环比区间。
// 当提供 start_date/end_date（YYYY-MM-DD）时按目标时区自然日闭区间解析，即 [start 00:00, end+1d 00:00)。
func ResolveTimeRange(rangeStr, startDate, endDate, tz string, now time.Time) (ResolvedWindow, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	effectiveTZ := strings.TrimSpace(tz)
	if effectiveTZ == "" {
		effectiveTZ = "UTC"
	}
	loc, err := time.LoadLocation(effectiveTZ)
	if err != nil {
		return ResolvedWindow{}, fmt.Errorf("%w: invalid timezone %q", ErrInvalidArgument, effectiveTZ)
	}

	sd := strings.TrimSpace(startDate)
	ed := strings.TrimSpace(endDate)
	if sd != "" || ed != "" {
		if sd == "" || ed == "" {
			return ResolvedWindow{}, fmt.Errorf("%w: start_date and end_date must both be provided (YYYY-MM-DD)", ErrInvalidArgument)
		}
		startLocal, err := time.ParseInLocation("2006-01-02", sd, loc)
		if err != nil {
			return ResolvedWindow{}, fmt.Errorf("%w: invalid start_date %q (expected YYYY-MM-DD)", ErrInvalidArgument, sd)
		}
		endLocal, err := time.ParseInLocation("2006-01-02", ed, loc)
		if err != nil {
			return ResolvedWindow{}, fmt.Errorf("%w: invalid end_date %q (expected YYYY-MM-DD)", ErrInvalidArgument, ed)
		}
		if endLocal.Before(startLocal) {
			return ResolvedWindow{}, fmt.Errorf("%w: end_date must be on or after start_date", ErrInvalidArgument)
		}
		if endLocal.Sub(startLocal) > 366*24*time.Hour {
			return ResolvedWindow{}, fmt.Errorf("%w: custom date range cannot exceed 366 days (use range=\"all\" for full history)", ErrInvalidArgument)
		}
		endExclusive := endLocal.AddDate(0, 0, 1)
		startUTC := startLocal.UTC()
		endUTC := endExclusive.UTC()
		dur := endUTC.Sub(startUTC)
		return ResolvedWindow{
			RangeLabel:  sd + ".." + ed,
			Timezone:    effectiveTZ,
			Start:       startUTC,
			End:         endUTC,
			AllTime:     false,
			HasPrevious: true,
			PrevStart:   startUTC.Add(-dur),
			PrevEnd:     startUTC,
		}, nil
	}

	normRange := strings.ToLower(strings.TrimSpace(rangeStr))
	if normRange == "" {
		normRange = "7d"
	}

	nowLocal := now.In(loc)
	todayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	tomorrowStart := todayStart.AddDate(0, 0, 1)

	switch normRange {
	case "24h", "1d":
		endUTC := now.UTC()
		startUTC := endUTC.Add(-24 * time.Hour)
		return ResolvedWindow{
			RangeLabel:  "24h",
			Timezone:    effectiveTZ,
			Start:       startUTC,
			End:         endUTC,
			HasPrevious: true,
			PrevStart:   startUTC.Add(-24 * time.Hour),
			PrevEnd:     startUTC,
		}, nil
	case "today":
		startUTC := todayStart.UTC()
		endUTC := tomorrowStart.UTC()
		return ResolvedWindow{
			RangeLabel:  "today",
			Timezone:    effectiveTZ,
			Start:       startUTC,
			End:         endUTC,
			HasPrevious: true,
			PrevStart:   todayStart.AddDate(0, 0, -1).UTC(),
			PrevEnd:     startUTC,
		}, nil
	case "yesterday":
		startLocal := todayStart.AddDate(0, 0, -1)
		startUTC := startLocal.UTC()
		endUTC := todayStart.UTC()
		return ResolvedWindow{
			RangeLabel:  "yesterday",
			Timezone:    effectiveTZ,
			Start:       startUTC,
			End:         endUTC,
			HasPrevious: true,
			PrevStart:   startLocal.AddDate(0, 0, -1).UTC(),
			PrevEnd:     startUTC,
		}, nil
	case "7d", "30d", "90d":
		days := 7
		switch normRange {
		case "30d":
			days = 30
		case "90d":
			days = 90
		}
		startLocal := tomorrowStart.AddDate(0, 0, -days)
		prevStartLocal := startLocal.AddDate(0, 0, -days)
		return ResolvedWindow{
			RangeLabel:  normRange,
			Timezone:    effectiveTZ,
			Start:       startLocal.UTC(),
			End:         tomorrowStart.UTC(),
			HasPrevious: true,
			PrevStart:   prevStartLocal.UTC(),
			PrevEnd:     startLocal.UTC(),
		}, nil
	case "all":
		return ResolvedWindow{
			RangeLabel:  "all",
			Timezone:    effectiveTZ,
			Start:       time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
			End:         now.UTC(),
			AllTime:     true,
			HasPrevious: false,
		}, nil
	default:
		return ResolvedWindow{}, fmt.Errorf("%w: unsupported range %q (allowed: 24h, today, yesterday, 7d, 30d, 90d, all)", ErrInvalidArgument, rangeStr)
	}
}

// ComputeKPIs 依据原始计数精确计算派生运营指标，统一保留两位小数。
func ComputeKPIs(pageviews int64, visitors uint64, visits, events, bounces, totalDurationSec int64) ComputedKPIs {
	out := ComputedKPIs{
		Pageviews: pageviews,
		Visitors:  visitors,
		Visits:    visits,
		Events:    events,
		Bounces:   bounces,
	}
	if visits > 0 {
		out.BounceRatePct = Round2(float64(bounces) * 100 / float64(visits))
		out.AvgVisitDurationSec = Round2(float64(totalDurationSec) / float64(visits))
		out.PagesPerVisit = Round2(float64(pageviews) / float64(visits))
	}
	if visitors > 0 {
		out.PagesPerVisitor = Round2(float64(pageviews) / float64(visitors))
	}
	return out
}

// CompareKPIs 计算当期与上一周期的核心运营指标环比变化。
func CompareKPIs(curr, prev ComputedKPIs) KPIComparison {
	return KPIComparison{
		Pageviews:           buildDelta(float64(curr.Pageviews), float64(prev.Pageviews)),
		Visitors:            buildDelta(float64(curr.Visitors), float64(prev.Visitors)),
		Visits:              buildDelta(float64(curr.Visits), float64(prev.Visits)),
		Events:              buildDelta(float64(curr.Events), float64(prev.Events)),
		BounceRatePct:       buildDelta(curr.BounceRatePct, prev.BounceRatePct),
		AvgVisitDurationSec: buildDelta(curr.AvgVisitDurationSec, prev.AvgVisitDurationSec),
	}
}

func buildDelta(curr, prev float64) MetricDelta {
	d := Round2(curr - prev)
	res := MetricDelta{
		Current:  Round2(curr),
		Previous: Round2(prev),
		Delta:    d,
	}
	if prev > 0 {
		pct := Round2((curr - prev) * 100 / prev)
		res.DeltaPct = &pct
	} else if curr == 0 {
		zero := 0.0
		res.DeltaPct = &zero
	}
	return res
}

// DetectAnomalyDays 基于周期 PV 中位数识别显著波动日（至少 4 个采样点、偏离 >= 35% 且绝对变动 >= 10 PV），
// 最多返回偏离幅度最大的 5 天，协助 Agent 直接定位突增或骤降日期。
func DetectAnomalyDays(series []TimeSeriesPoint) []AnomalyDay {
	if len(series) < 4 {
		return nil
	}
	pvs := make([]float64, 0, len(series))
	for _, pt := range series {
		pvs = append(pvs, float64(pt.Pageviews))
	}
	sort.Float64s(pvs)
	var median float64
	mid := len(pvs) / 2
	if len(pvs)%2 == 0 {
		median = (pvs[mid-1] + pvs[mid]) / 2
	} else {
		median = pvs[mid]
	}
	if median <= 0 {
		return nil
	}

	anomalies := make([]AnomalyDay, 0)
	for _, pt := range series {
		diff := float64(pt.Pageviews) - median
		if math.Abs(diff) < 10 {
			continue
		}
		devPct := (diff / median) * 100
		if math.Abs(devPct) < 35 {
			continue
		}
		dir := "spike"
		if devPct < 0 {
			dir = "drop"
		}
		anomalies = append(anomalies, AnomalyDay{
			Date:            pt.Date,
			Pageviews:       pt.Pageviews,
			Visitors:        pt.Visitors,
			MedianPageviews: Round2(median),
			DeviationPct:    Round2(devPct),
			Direction:       dir,
		})
	}
	sort.Slice(anomalies, func(i, j int) bool {
		return math.Abs(anomalies[i].DeviationPct) > math.Abs(anomalies[j].DeviationPct)
	})
	if len(anomalies) > 5 {
		anomalies = anomalies[:5]
	}
	return anomalies
}

// SanitizeExternalText 清洗并截断外部访客可控文本，去除控制字符与多余空白以降低间接提示词注入风险。
func SanitizeExternalText(raw string, maxRunes int) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	lastSpace := false
	for _, r := range raw {
		if r == '\r' || r == '\n' || r == '\t' {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		if unicode.IsSpace(r) {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}
	cleaned := strings.TrimSpace(b.String())
	if maxRunes <= 0 {
		return cleaned
	}
	runes := []rune(cleaned)
	if len(runes) <= maxRunes {
		return cleaned
	}
	if maxRunes <= 1 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-1]) + "…"
}

// Round2 将浮点数四舍五入至两位小数并消除 -0.00。
func Round2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	r := math.Round(v*100) / 100
	if r == 0 {
		return 0
	}
	return r
}
