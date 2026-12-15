package domain

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNormalizeEventGuardrailsAndDeterministicSession(t *testing.T) {
	now := time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC)
	siteID := uuid.New()
	ua := "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36"

	// 1. Bot 必须拦截。
	if _, err := NormalizeEvent(RawCollectInput{
		WebsiteID: siteID,
		URL:       "/pricing",
		UserAgent: "Googlebot/2.1 (+http://www.google.com/bot.html)",
		Now:       now,
	}); !errors.Is(err, ErrBotFiltered) {
		t.Fatalf("expected ErrBotFiltered, got %v", err)
	}

	// 2. 超出 [now-30d, now+5m] 时间窗的历史或未来事件必须拦截。
	if _, err := NormalizeEvent(RawCollectInput{
		WebsiteID: siteID,
		URL:       "/pricing",
		UserAgent: ua,
		Timestamp: now.Add(-31 * 24 * time.Hour),
		Now:       now,
	}); !errors.Is(err, ErrTimestampOutOfWindow) {
		t.Fatalf("expected ErrTimestampOutOfWindow for past skew, got %v", err)
	}
	if _, err := NormalizeEvent(RawCollectInput{
		WebsiteID: siteID,
		URL:       "/pricing",
		UserAgent: ua,
		Timestamp: now.Add(6 * time.Minute),
		Now:       now,
	}); !errors.Is(err, ErrTimestampOutOfWindow) {
		t.Fatalf("expected ErrTimestampOutOfWindow for future skew, got %v", err)
	}

	// 3. 合法自定义事件：提取 UTM、去除同域 referrer、校验 json.RawMessage props、生成确定性无 Cookie session_id。
	ev1, err := NormalizeEvent(RawCollectInput{
		WebsiteID: siteID,
		URL:       "/pricing?utm_source=github&utm_medium=readme&utm_campaign=launch",
		Referrer:  "https://news.ycombinator.com/item?id=1",
		Hostname:  "umami.example.com",
		EventName: "signup_click",
		Props:     json.RawMessage(`{"plan":"self-hosted","seats":5}`),
		ClientIP:  "198.51.100.42",
		UserAgent: ua,
		Country:   "cn",
		Now:       now,
		Salt:      "monthly-secret",
	})
	if err != nil {
		t.Fatalf("normalize valid event failed: %v", err)
	}
	ev2, err := NormalizeEvent(RawCollectInput{
		WebsiteID: siteID,
		URL:       "/docs",
		Hostname:  "umami.example.com",
		ClientIP:  "198.51.100.42",
		UserAgent: ua,
		Now:       now.Add(5 * time.Minute),
		Salt:      "monthly-secret",
	})
	if err != nil {
		t.Fatalf("normalize second event failed: %v", err)
	}

	if ev1.EventType != EventTypeCustom || ev1.UTMSource != "github" || ev1.ReferrerDomain != "news.ycombinator.com" || ev1.Country != "CN" {
		t.Fatalf("unexpected normalized fields: %+v", ev1)
	}
	if ev1.Browser != "chrome" || ev1.OS != "Mac OS" || ev1.Device != "desktop" {
		t.Fatalf("unexpected UA parse: browser=%s os=%s device=%s", ev1.Browser, ev1.OS, ev1.Device)
	}
	if ev1.EventID.Version() != 7 || ev2.EventID.Version() != 7 {
		t.Fatalf("expected UUID v7 event IDs, got v%d and v%d", ev1.EventID.Version(), ev2.EventID.Version())
	}
	if ev1.SessionID != ev2.SessionID || ev1.VisitID != ev2.VisitID {
		t.Fatalf("expected deterministic session/visit IDs within same hour")
	}
}
