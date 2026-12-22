package golden_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	fxapp "umami-go/cmd/fx"
	reportquery "umami-go/internal/analytics/report/application/query"
	reportdomain "umami-go/internal/analytics/report/domain"
	reportrepo "umami-go/internal/analytics/report/infrastructure/repository"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	settingsdomain "umami-go/internal/platform/settings/domain"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
)

// 并行测试的事务可能暂时压低 pg_snapshot_xmin。校验已处理事件总数，避免在只完成部分批次时开始对账。
func rollRetentionEvents(t *testing.T, f *historyFixture, want int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for n := 0; ; {
		batch, err := f.advance.Handle(ctx, 50)
		if err != nil {
			t.Fatalf("rollup after %d/%d events: %v", n, want, err)
		}
		n += batch.EventsAggregated
		if n == want {
			return
		}
		if n > want {
			t.Fatalf("rolled up %d events, want %d", n, want)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("rollup timed out after %d/%d events", n, want)
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func queryRetention(t *testing.T, f *historyFixture, zone string, start, end time.Time) reportdomain.RetentionResult {
	t.Helper()
	return queryRetentionWithRepo(t, f, reportrepo.NewReportRepo(), zone, start, end)
}

func queryRetentionWithRepo(t *testing.T, f *historyFixture, repo reportdomain.Repository, zone string, start, end time.Time) reportdomain.RetentionResult {
	t.Helper()
	access := fxapp.NewReportWebsiteAccessAdapter(websiterepo.NewWebsiteRepo(), teamrepo.NewTeamRepo())
	got, err := reportquery.NewRunRetention(f.tx, f.tx, access, repo).Handle(t.Context(), reportquery.RunRetentionInput{
		PrincipalID: f.uid, WebsiteID: f.site, ViewerTimezone: zone, Start: start.UTC(), End: end.UTC(), MaxDays: 7,
	})
	if err != nil {
		t.Fatalf("retention %s [%s, %s): %v", zone, start, end, err)
	}
	return got
}

func TestPhase9RetentionPartialHoursPG18(t *testing.T) {
	f := newHistoryFixture(t, "UTC")
	base := time.Date(2026, 3, 8, 9, 30, 0, 0, time.UTC)
	// 两端放置独立访客，避免漏掉首个小时和多算末个小时恰好抵消。
	offsets := []time.Duration{
		-time.Millisecond, 0, time.Second, time.Second + 123*time.Millisecond,
		15 * time.Minute, 20 * time.Minute, time.Hour - time.Millisecond, time.Hour, 75 * time.Minute,
	}
	var returning uuid.UUID
	for _, delta := range offsets {
		visitor := uuid.New()
		if delta == 0 {
			returning = visitor
		}
		f.add(t, base.Add(delta), visitor)
	}
	rollRetentionEvents(t, f, len(offsets))
	for _, tc := range []struct {
		name     string
		from, to time.Duration
		want     uint64
	}{
		{"09:30-09:50", 0, 20 * time.Minute, 4},
		{"09:30-10:30", 0, time.Hour, 6},
		{"09:00-09:50", -30 * time.Minute, 20 * time.Minute, 5},
		{"09:30-10:00", 0, 30 * time.Minute, 5},
		{"seconds", time.Second, 2 * time.Second, 2},
		{"milliseconds", time.Second + 123*time.Millisecond, time.Second + 124*time.Millisecond, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, end := base.Add(tc.from), base.Add(tc.to)
			got := queryRetention(t, f, "UTC", start, end)
			if got.Coverage != "full" || len(got.Rows) != 1 || got.Rows[0].CohortSize != tc.want || got.RouteUsed != reportdomain.RetentionRouteHypercoreExact {
				t.Fatalf("want %d visitors from exact detail, got %+v", tc.want, got)
			}
			assertRetentionMatchesRawSQL(t, t.Context(), f.pool, f.site, "UTC", start.Format(time.RFC3339Nano), end.Format(time.RFC3339Nano), got)
		})
	}

	cutoff := base.Add(20 * time.Minute)
	purged, err := f.purge.RunRetentionPurge(t.Context(), historyPolicy(cutoff))
	if err != nil || purged.EventsDeleted != 5 {
		t.Fatalf("detail purge %+v err=%v", purged, err)
	}
	// 即使后一段仍有访问，缺失的首段也可能改变首次活跃日，不能输出误导性的零值矩阵。
	for _, end := range []time.Time{cutoff, base.Add(time.Hour)} {
		got := queryRetention(t, f, "UTC", base, end)
		if got.Coverage != "history_gap" || got.Rows == nil || len(got.Rows) != 0 ||
			got.DetailAvailableSince == nil || !got.DetailAvailableSince.Equal(cutoff) {
			t.Fatalf("expected explicit gap and empty rows for [%s, %s), got %+v", base, end, got)
		}
	}
	// 清理边界本身的访问仍在，整点范围还能使用完整小时桶，两者均可精确计算。
	tail := queryRetention(t, f, "UTC", cutoff, base.Add(time.Hour))
	if tail.Coverage != "full" || len(tail.Rows) != 1 || tail.Rows[0].CohortSize != 2 {
		t.Fatalf("expected two remaining visitors at or after cutoff, got %+v", tail)
	}
	empty := queryRetention(t, f, "UTC", cutoff.Add(time.Millisecond), cutoff.Add(time.Minute))
	if empty.Coverage != "full" || len(empty.Rows) != 1 || empty.Rows[0].CohortSize != 0 {
		t.Fatalf("expected zero traffic in a fully covered window, got %+v", empty)
	}
	checkHour := func(want uint64) {
		t.Helper()
		hour := queryRetention(t, f, "UTC", base.Add(-30*time.Minute), base.Add(30*time.Minute))
		if hour.Coverage != "full" || hour.RouteUsed != reportdomain.RetentionRouteUTCHourlySplice ||
			len(hour.Rows) != 1 || hour.Rows[0].CohortSize != want {
			t.Fatalf("expected %d visitors in retained hour, got %+v", want, hour)
		}
	}
	checkHour(6)
	// 首次访问已被清理的回访者不能重复计入，未汇总的窗口外访问也不能合入小时位图。
	f.add(t, cutoff.Add(time.Minute), returning)
	f.add(t, cutoff.Add(2*time.Minute), uuid.New())
	f.add(t, cutoff.Add(10*time.Minute), uuid.New())
	checkHour(7)
	rollRetentionEvents(t, f, 3)
	checkHour(7)
}

func TestPhase9RetentionLocalDaysAfterPurgePG18(t *testing.T) {
	for _, tc := range []struct {
		zone       string
		month      time.Month
		day, hours int
	}{
		{"Asia/Kathmandu", time.March, 8, 24},
		{"Asia/Kolkata", time.March, 8, 24},
		{"America/New_York", time.March, 8, 23},
		{"America/New_York", time.November, 1, 25},
		{"America/Santiago", time.September, 5, 24},
	} {
		t.Run(tc.zone+"/"+tc.month.String(), func(t *testing.T) {
			f := newHistoryFixture(t, tc.zone)
			loc, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Date(2026, tc.month, tc.day, 0, 0, 0, 0, loc)
			// 圣地亚哥切换夏令时时从 23:59:59 跳到 01:00，次日零点不存在。
			boundary, end := start.Add(time.Duration(tc.hours)*time.Hour), start.AddDate(0, 0, 2)
			if boundary.Add(-time.Millisecond).Day() != tc.day || boundary.Day() != tc.day+1 {
				t.Fatalf("unexpected local day boundary %v", boundary)
			}
			// 日界线前后的一对访问必须分属两日，固定加 24 小时会错误地合并或拆分夏令时边界。
			returning := uuid.New()
			f.add(t, start, uuid.New())
			f.add(t, boundary.Add(-time.Millisecond), returning)
			f.add(t, boundary, returning)
			f.add(t, end.Add(-time.Millisecond), uuid.New())
			rollRetentionEvents(t, f, 4)
			before := queryRetention(t, f, tc.zone, start, end)
			if before.Coverage != "full" || len(before.Rows) != 2 || len(before.Rows[0].Retention) != 2 || before.Rows[0].CohortSize != 2 ||
				before.Rows[0].Retention[1].Visitors != 1 || before.Rows[0].Retention[1].Rate != 50 || before.Rows[1].CohortSize != 1 {
				t.Fatalf("unexpected local cohorts: %+v", before)
			}
			assertRetentionMatchesRawSQL(t, t.Context(), f.pool, f.site, tc.zone, start.UTC().Format(time.RFC3339), end.UTC().Format(time.RFC3339), before)
			purged, err := f.purge.RunRetentionPurge(t.Context(), historyPolicy(end))
			if err != nil || purged.EventsDeleted != 4 {
				t.Fatalf("detail purge %+v err=%v", purged, err)
			}
			after := queryRetention(t, f, tc.zone, start, end)
			if after.Coverage != "full" || after.RouteUsed != reportdomain.RetentionRouteSiteTZBitmap || !reflect.DeepEqual(before.Rows, after.Rows) {
				t.Fatalf("daily retention changed after purge: before=%+v after=%+v", before, after)
			}
			// 日位图和小时桶均已回收时，永久累计值无法重建逐日队列。
			archivePolicy := settingsdomain.BuildRetentionPolicy(settingsdomain.RuntimeSettings{
				DefaultDataRetentionDays: 7, SummaryDataRetentionDays: 7, HourlySummaryRetentionDays: 7,
			}, end.AddDate(0, 0, 14))
			archived, err := f.purge.RunRetentionPurge(t.Context(), archivePolicy)
			if err != nil || archived.DailyRowsFolded != 2 || archived.HourlyRowsDeleted == 0 {
				t.Fatalf("fold retention history %+v err=%v", archived, err)
			}
			gap := queryRetention(t, f, tc.zone, start, end)
			if gap.Coverage != "history_gap" || gap.Rows == nil || len(gap.Rows) != 0 {
				t.Fatalf("expected gap after folding daily rows, got %+v", gap)
			}
		})
	}
}

func TestPhase9RetentionIncompleteRollupsPG18(t *testing.T) {
	f := newHistoryFixture(t, "UTC")
	start := time.Date(2026, time.March, 8, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	f.add(t, start, uuid.New())
	rollRetentionEvents(t, f, 1)
	// 已存在的日行和小时桶在同一时段追加未汇总批次后都不能单独代表完整访客集合。
	f.add(t, start.Add(time.Minute), uuid.New())
	check := func(zone string) {
		t.Helper()
		got := queryRetention(t, f, zone, start, end)
		if got.Coverage != "full" || len(got.Rows) == 0 || got.Rows[0].CohortSize != 2 || got.RouteUsed != reportdomain.RetentionRouteHypercoreExact {
			t.Fatalf("expected both visitors from detail for %s, got %+v", zone, got)
		}
		assertRetentionMatchesRawSQL(t, t.Context(), f.pool, f.site, zone, start.Format(time.RFC3339), end.Format(time.RFC3339), got)
	}
	check("UTC")
	check("Asia/Shanghai")
	rollRetentionEvents(t, f, 1)
	// 小时水位前移且旧日汇总还在补录，原始访问仍足以恢复精确结果。
	policy := settingsdomain.BuildRetentionPolicy(settingsdomain.RuntimeSettings{
		DefaultDataRetentionDays: 30, HourlySummaryRetentionDays: 7,
	}, end.AddDate(0, 0, 7))
	purged, err := f.purge.RunRetentionPurge(t.Context(), policy)
	if err != nil || purged.HourlyRowsDeleted != 1 || purged.EventsDeleted != 0 {
		t.Fatalf("hourly purge %+v err=%v", purged, err)
	}
	check("Asia/Shanghai")
	if _, err := f.pool.Exec(t.Context(), "DELETE FROM analytics_site_tz_uv_daily WHERE website_id=$1", f.site); err != nil {
		t.Fatal(err)
	}
	f.scheduleDailyBackfill(t)
	check("UTC")
}

type retentionPurgeAfterBounds struct {
	reportdomain.Repository
	purge func()
}

func (r retentionPurgeAfterBounds) GetRetentionBounds(ctx context.Context, websiteID uuid.UUID, siteTZ string, start, end time.Time) (reportdomain.RetentionBounds, error) {
	bounds, err := r.Repository.GetRetentionBounds(ctx, websiteID, siteTZ, start, end)
	if err == nil {
		r.purge()
	}
	return bounds, err
}

func TestPhase9RetentionSnapshotDuringPurgePG18(t *testing.T) {
	f := newHistoryFixture(t, "UTC")
	start := time.Date(2026, time.March, 8, 9, 30, 0, 0, time.UTC)
	end := start.Add(20 * time.Minute)
	f.add(t, start, uuid.New())
	rollRetentionEvents(t, f, 1)

	// 在读取水位后、读取访问明细前，用独立连接提交清理，固定两个事务的交错顺序。
	repo := retentionPurgeAfterBounds{
		Repository: reportrepo.NewReportRepo(),
		purge: func() {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			purged, err := f.purge.RunRetentionPurge(ctx, historyPolicy(end))
			if err != nil || purged.EventsDeleted != 1 {
				t.Fatalf("concurrent purge %+v err=%v", purged, err)
			}
		},
	}
	during := queryRetentionWithRepo(t, f, repo, "UTC", start, end)
	if during.Coverage != "full" || len(during.Rows) != 1 || during.Rows[0].CohortSize != 1 {
		t.Fatalf("expected original visitor in the same snapshot, got %+v", during)
	}
	after := queryRetention(t, f, "UTC", start, end)
	if after.Coverage != "history_gap" || after.Rows == nil || len(after.Rows) != 0 {
		t.Fatalf("expected the next query to see the committed purge, got %+v", after)
	}
}
