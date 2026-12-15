package idgen

import "github.com/google/uuid"

// NewV7 生成符合 RFC 9562 的时间有序 UUID v7，用于全仓业务实体与时序记录主键，
// 以提升 PostgreSQL / TimescaleDB B-Tree 主键索引写入局部性并降低页分裂。
func NewV7() (uuid.UUID, error) {
	return uuid.NewV7()
}

// MustNewV7 返回时间有序 UUID v7；仅在操作系统密码学随机源不可用时中止，与 uuid.New 语义等价。
func MustNewV7() uuid.UUID {
	return uuid.Must(uuid.NewV7())
}
