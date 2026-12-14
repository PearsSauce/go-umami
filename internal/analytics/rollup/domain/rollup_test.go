package domain

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAggregateEventsRespectsSiteTimezoneAndNonWholeHourSkip(t *testing.T) {
	siteID := uuid.New()
	v1 := uuid.New()
	// 2026-03-08 16:30 UTC == 2026-03-09 00:30 Asia/Shanghai（跨 UTC 日期边界）。
	ts := time.Date(2026, 3, 8, 16, 30, 0, 0, time.UTC)
	events := []SourceEvent{
		{
			EventID:    uuid.New(),
			WebsiteID:  siteID,
			SessionSeq: 101,
			VisitID:    v1,
			EventType:  1,
			URLPath:    "/pricing",
			Browser:    "chrome",
			UTMSource:  "github",
			CreatedAt:  ts,
		},
	}

	aggSH, err := AggregateEvents("Asia/Shanghai", events)
	if err != nil {
		t.Fatalf("aggregate Shanghai failed: %v", err)
	}
	if len(aggSH.SiteTZDaily) != 1 || aggSH.SiteTZDaily[0].LocalDay.Format("2006-01-02") != "2026-03-09" {
		t.Fatalf("expected Asia/Shanghai local_day 2026-03-09, got %+v", aggSH.SiteTZDaily)
	}
	if len(aggSH.UTCHourly) != 1 || aggSH.UTCHourly[0].UTCHour.Format(time.RFC3339) != "2026-03-08T16:00:00Z" {
		t.Fatalf("unexpected UTC hourly bucket: %+v", aggSH.UTCHourly)
	}

	// Asia/Kolkata (+05:30) 非整点主时区不建主时区日位图，仍保留 UTC 小时与访问摘要。
	aggIN, err := AggregateEvents("Asia/Kolkata", events)
	if err != nil {
		t.Fatalf("aggregate Kolkata failed: %v", err)
	}
	if len(aggIN.SiteTZDaily) != 0 {
		t.Fatalf("expected 0 SiteTZDaily buckets for +05:30 timezone, got %d", len(aggIN.SiteTZDaily))
	}
	if len(aggIN.UTCHourly) != 1 || len(aggIN.Visits) != 1 {
		t.Fatalf("expected hourly and visit deltas preserved for Kolkata")
	}
}
