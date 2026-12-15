package worker

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	settingsdomain "umami-go/internal/platform/settings/domain"
)

type stubPurger struct {
	lastCutoff time.Time
	calls      int
}

func (p *stubPurger) RunRetentionPurge(_ context.Context, cutoff time.Time) (settingsdomain.RetentionGCReport, error) {
	p.calls++
	p.lastCutoff = cutoff
	return settingsdomain.RetentionGCReport{
		Cutoff:        cutoff,
		EventsDeleted: 12,
		BlobsDeleted:  2,
	}, nil
}

func TestRetentionGCWorker_ReadsDynamicRetentionDays(t *testing.T) {
	var days atomic.Int64
	days.Store(365)

	src := func() settingsdomain.RuntimeSettings {
		cfg := settingsdomain.DefaultRuntimeSettings()
		cfg.DefaultDataRetentionDays = int(days.Load())
		return cfg
	}
	purger := &stubPurger{}
	w := NewRetentionGCWorker(src, purger, time.Second, time.Hour)
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)

	rep1, err := w.RunOnce(context.Background(), now)
	if err != nil {
		t.Fatalf("first RunOnce failed: %v", err)
	}
	want1 := now.AddDate(0, 0, -365)
	if !rep1.Cutoff.Equal(want1) || !purger.lastCutoff.Equal(want1) {
		t.Fatalf("expected cutoff %v, got %v", want1, purger.lastCutoff)
	}

	// 运行期动态调整保留期至 30 天后，下一次执行无需重启即切换清理截止时间。
	days.Store(30)
	rep2, err := w.RunOnce(context.Background(), now)
	if err != nil {
		t.Fatalf("second RunOnce failed: %v", err)
	}
	want2 := now.AddDate(0, 0, -30)
	if !rep2.Cutoff.Equal(want2) || !purger.lastCutoff.Equal(want2) {
		t.Fatalf("expected dynamic cutoff %v, got %v", want2, purger.lastCutoff)
	}
	if purger.calls != 2 {
		t.Fatalf("expected 2 purger calls, got %d", purger.calls)
	}
}
