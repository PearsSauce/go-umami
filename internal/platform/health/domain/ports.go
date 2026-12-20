package domain

import "context"

// DatabasePinger 是 platform.health 向组合根数据库连接池声明的只读存活探测窄口（通则 §1.8）。
type DatabasePinger interface {
	PingPrimary(ctx context.Context) error
	PingReplica(ctx context.Context) (configured bool, err error)
}

// DrainStateController 暴露服务摘流状态切换口，供 HTTP 优雅停机阶段在停止接客前先切换探针返回 503。
type DrainStateController interface {
	MarkDraining()
	IsDraining() bool
}
