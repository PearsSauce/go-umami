package worker

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	settingsdomain "umami-go/internal/platform/settings/domain"
)

type stubPurger struct {
	lastPolicy settingsdomain.RetentionPolicy
	calls      int
}

func (p *stubPurger) RunRetentionPurge(_ context.Context, policy settingsdomain.RetentionPolicy) (settingsdomain.RetentionGCReport, error) {
	p.calls++
	p.lastPolicy = policy
	return settingsdomain.RetentionGCReport{
		Cutoff:                policy.DetailCutoff,
		EffectiveDetailCutoff: policy.DetailCutoff,
		EventsDeleted:         12,
	}, nil
}

func (p *stubPurger) PreviewRetentionPurge(_ context.Context, policy settingsdomain.RetentionPolicy) (settingsdomain.RetentionGCPreview, error) {
	return settingsdomain.RetentionGCPreview{
		DetailRetentionDays:   policy.DetailRetentionDays,
		DimRetentionDays:      policy.DimRetentionDays,
		SummaryRetentionDays:  policy.SummaryRetentionDays,
		DetailCutoff:          policy.DetailCutoff,
		EffectiveDetailCutoff: policy.DetailCutoff,
	}, nil
}

func TestRetentionGCWorker_ReadsDynamicRetentionDays(t *testing.T) {
	var days atomic.Int64
	var summaryDays atomic.Int64
	days.Store(365)
	summaryDays.Store(0)

	src := func() settingsdomain.RuntimeSettings {
		cfg := settingsdomain.DefaultRuntimeSettings()
		cfg.DefaultDataRetentionDays = int(days.Load())
		cfg.SummaryDataRetentionDays = int(summaryDays.Load())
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
	if !rep1.Cutoff.Equal(want1) || !purger.lastPolicy.DetailCutoff.Equal(want1) {
		t.Fatalf("expected detail cutoff %v, got %v", want1, purger.lastPolicy.DetailCutoff)
	}
	if purger.lastPolicy.DimRetentionDays != 90 {
		t.Fatalf("expected dim retention capped at 90 days, got %d", purger.lastPolicy.DimRetentionDays)
	}
	if purger.lastPolicy.SummaryLocalDayCutoff != nil {
		t.Fatalf("expected permanent daily summary when summary_data_retention_days=0, got %v", purger.lastPolicy.SummaryLocalDayCutoff)
	}

	// 运行期动态调整明细保留期至 30 天、日汇总保留至 180 天后，下一次执行无需重启即切换分层水位。
	days.Store(30)
	summaryDays.Store(180)
	rep2, err := w.RunOnce(context.Background(), now)
	if err != nil {
		t.Fatalf("second RunOnce failed: %v", err)
	}
	want2 := now.AddDate(0, 0, -30)
	if !rep2.Cutoff.Equal(want2) || !purger.lastPolicy.DetailCutoff.Equal(want2) {
		t.Fatalf("expected dynamic cutoff %v, got %v", want2, purger.lastPolicy.DetailCutoff)
	}
	if purger.lastPolicy.DimRetentionDays != 30 {
		t.Fatalf("expected dim retention narrowed to 30 days, got %d", purger.lastPolicy.DimRetentionDays)
	}
	if purger.lastPolicy.SummaryLocalDayCutoff == nil {
		t.Fatalf("expected non-nil summary local day cutoff when summary_data_retention_days=180")
	}
	if purger.calls != 2 {
		t.Fatalf("expected 2 purger calls, got %d", purger.calls)
	}
}

type catchUpStubPurger struct {
	calls   atomic.Int64
	reports []settingsdomain.RetentionGCReport
}

func (p *catchUpStubPurger) RunRetentionPurge(_ context.Context, policy settingsdomain.RetentionPolicy) (settingsdomain.RetentionGCReport, error) {
	idx := int(p.calls.Add(1)) - 1
	if idx < len(p.reports) {
		rep := p.reports[idx]
		rep.Cutoff = policy.DetailCutoff
		return rep, nil
	}
	return settingsdomain.RetentionGCReport{Cutoff: policy.DetailCutoff}, nil
}

func (p *catchUpStubPurger) PreviewRetentionPurge(_ context.Context, policy settingsdomain.RetentionPolicy) (settingsdomain.RetentionGCPreview, error) {
	return settingsdomain.RetentionGCPreview{DetailCutoff: policy.DetailCutoff}, nil
}

func TestRetentionGCWorker_AdaptiveCatchUpWhenHasMore(t *testing.T) {
	purger := &catchUpStubPurger{
		reports: []settingsdomain.RetentionGCReport{
			{EventsDeleted: 100000, HasMore: true},
			{EventsDeleted: 100000, HasMore: true},
			{EventsDeleted: 4200, HasMore: false},
		},
	}
	w := NewRetentionGCWorker(nil, purger, 10*time.Millisecond, 10*time.Second).
		WithCatchUpInterval(15 * time.Millisecond)

	w.Start()
	deadline := time.Now().Add(2 * time.Second)
	for purger.calls.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := w.Stop(stopCtx); err != nil {
		t.Fatalf("worker stop failed: %v", err)
	}
	if got := purger.calls.Load(); got != 3 {
		t.Fatalf("expected 3 rapid catch-up calls before falling back to 10s interval, got %d", got)
	}
}
