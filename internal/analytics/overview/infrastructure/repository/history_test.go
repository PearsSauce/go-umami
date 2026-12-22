package repository

import (
	"testing"
	"time"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"umami-go/internal/analytics/overview/infrastructure/repository/db"
)

type historyRows struct {
	pgx.Rows
	items []db.ListSiteHistoryRow
}

func (r *historyRows) Next() bool { return len(r.items) > 0 }
func (r *historyRows) Err() error { return nil }

func (r *historyRows) Scan(dest ...any) error {
	item := r.items[0]
	r.items = r.items[1:]
	*dest[0].(*pgtype.Date) = item.LocalDay
	*dest[1].(*string) = item.ArchivedBefore
	*dest[2].(*[]byte) = item.UvBm
	*dest[3].(*int64) = item.Pageviews
	*dest[4].(*int64) = item.Events
	*dest[5].(*int64) = item.Visits
	*dest[6].(*int64) = item.Bounces
	*dest[7].(*int64) = item.TotalDurationSec
	return nil
}

func TestSiteHistoryStreamingMonthlyUnion(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	day := func(offset int, visitor uint32) db.ListSiteHistoryRow {
		t.Helper()
		raw, err := roaring.BitmapOf(1, visitor).ToBytes()
		if err != nil {
			t.Fatal(err)
		}
		return db.ListSiteHistoryRow{
			LocalDay: pgtype.Date{Time: start.AddDate(0, 0, offset), Valid: true},
			UvBm:     raw, Pageviews: 2, Events: 1, Visits: 2, Bounces: 1, TotalDurationSec: 10,
		}
	}
	archive := day(-365, 2)
	archive.ArchivedBefore = "2026-01-01"
	items := []db.ListSiteHistoryRow{archive}
	for i := range 181 {
		items = append(items, day(i, 3+uint32(i%2)))
	}
	for _, tc := range []struct {
		days           int
		include, all   bool
		granularity    string
		expectedPoints int
	}{
		{180, true, true, "day", 180},
		{181, true, true, "month", 6},
		{181, true, false, "day", 181},
		{181, false, true, "day", 0},
	} {
		rows := &historyRows{items: items[:tc.days+1]}
		out, totals, err := collectSiteHistory(rows, uuid.New(), "UTC", tc.include, tc.all)
		if err != nil {
			t.Fatal(err)
		}
		n := int64(tc.days + 1)
		if totals.FirstDay != "2025-01-01" || totals.ArchivedBefore != "2026-01-01" ||
			totals.Visitors != 4 || totals.Pageviews != 2*n || totals.Events != n ||
			totals.Visits != 2*n || totals.Bounces != n || totals.TotalDurationSec != 10*n {
			t.Fatalf("incorrect archive + daily union: %+v", totals)
		}
		if out.Granularity != tc.granularity || len(out.Series) != tc.expectedPoints {
			t.Fatalf("case %+v: %s, %d points", tc, out.Granularity, len(out.Series))
		}
		if tc.granularity == "month" {
			if jan := out.Series[0]; jan.Date != "2026-01" || jan.Pageviews != 62 || jan.Visitors != 3 {
				t.Fatalf("monthly series must exclude the archive and de-duplicate repeat visits: %+v", jan)
			}
			if feb := out.Series[1]; feb.Date != "2026-02" || feb.Pageviews != 56 || feb.Visitors != 3 {
				t.Fatalf("February must have an independent monthly union: %+v", feb)
			}
		}
	}
}
