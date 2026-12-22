package domain

import (
	"context"
	"time"
)

// Queue 表示当前实例的队列状态。主事件按字节限容，其他队列按记录数限容。
type Queue struct {
	Name          string    `json:"name"`
	Pending       int       `json:"pending"`
	Capacity      int       `json:"capacity,omitempty"`
	UsedBytes     int64     `json:"used_bytes,omitempty"`
	CapacityBytes int64     `json:"capacity_bytes,omitempty"`
	OldestAt      time.Time `json:"-"`
	Age           int64     `json:"oldest_seconds"`
	Persistent    bool      `json:"persistent"`
	Stopped       bool      `json:"stopped"`
	Successes     uint64    `json:"flush_successes"`
	Failures      uint64    `json:"flush_failures"`
	FailureRatio  float64   `json:"failure_ratio_5m"`
	Dropped       uint64    `json:"dropped"`
	Rejected      uint64    `json:"rejected"`
}

type Pool struct {
	Name     string `json:"name"`
	Acquired int32  `json:"acquired"`
	Capacity int32  `json:"capacity"`
}

type Backlog struct {
	Batches           int64 `json:"pending_batches"`
	RollupSeconds     int64 `json:"rollup_seconds"`
	Backfills         int64 `json:"pending_backfills"`
	BackfillSeconds   int64 `json:"backfill_seconds"`
	FailedCompression int64 `json:"failed_compression_jobs"`
}

type Alert struct {
	Code   string `json:"code"`
	Source string `json:"source"`
	Level  string `json:"level"`
}

type Snapshot struct {
	SampledAt         time.Time `json:"sampled_at"`
	Queues            []Queue   `json:"queues"`
	Pools             []Pool    `json:"pools"`
	Backlog           *Backlog  `json:"backlog"`
	DatabaseStatus    string    `json:"database_status"`
	TimescaleVersion  string    `json:"timescale_version,omitempty"`
	GCFailures        uint64    `json:"gc_consecutive_failures"`
	ReplicaConfigured bool      `json:"replica_configured"`
	ReplicaLag        *int64    `json:"replica_lag_seconds"`
	Alerts            []Alert   `json:"alerts"`
}

// RuntimeSource 仅向监控暴露实例聚合值，不包含站点、用户、连接地址等明细。
type RuntimeSource interface {
	Local() Snapshot
	DatabaseStatus(ctx context.Context) (status, timescaleVersion string)
}

type RuntimeRepository interface {
	Backlog(ctx context.Context) (Backlog, string, error)
	ReplicaLag(ctx context.Context, lsn string) (int64, error)
}
