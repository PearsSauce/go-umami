-- +goose Up
-- next_at 是历史事件游标，不能用它推算任务等待时长。存量任务从升级时刻开始计时。
ALTER TABLE analytics_daily_backfill ADD COLUMN queued_at TIMESTAMPTZ NOT NULL DEFAULT now();

-- +goose Down
ALTER TABLE analytics_daily_backfill DROP COLUMN queued_at;
