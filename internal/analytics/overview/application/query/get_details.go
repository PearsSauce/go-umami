package query

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	overviewdomain "umami-go/internal/analytics/overview/domain"
	"umami-go/internal/analytics/overview/infrastructure/repository/builder"
	"umami-go/shared/infrastructure/database"
)

// GetMetricsInput 定义维度排行查询入参。
type GetMetricsInput struct {
	PrincipalID uuid.UUID
	WebsiteID   uuid.UUID
	Dimension   string
	Start       time.Time
	End         time.Time
	Filters     []overviewdomain.FilterClause
	Limit       int32
}

// GetMetrics 在校验多租户归属后，经只读副本事务执行白名单维度精确 UV 排行。
type GetMetrics struct {
	txMgr      database.TransactionManager
	replicaMgr database.ReplicaTransactionManager
	access     overviewdomain.WebsiteAccessReader
	repo       overviewdomain.Repository
}

func NewGetMetrics(
	txMgr database.TransactionManager,
	replicaMgr database.ReplicaTransactionManager,
	access overviewdomain.WebsiteAccessReader,
	repo overviewdomain.Repository,
) *GetMetrics {
	return &GetMetrics{txMgr: txMgr, replicaMgr: replicaMgr, access: access, repo: repo}
}

func (uc *GetMetrics) Handle(ctx context.Context, in GetMetricsInput) ([]overviewdomain.MetricItem, error) {
	if !in.End.After(in.Start) {
		return nil, overviewdomain.ErrInvalidTimeRange
	}
	dim := strings.TrimSpace(in.Dimension)
	if dim == "" {
		dim = "url_path"
	}
	if _, ok := builder.LookupColumn(dim); !ok {
		return nil, overviewdomain.ErrUnsupportedFilter
	}
	if _, _, _, err := builder.ClassifyFilters(in.Filters); err != nil {
		return nil, err
	}
	limit := clampLimit(in.Limit, 20, 500)

	var scope overviewdomain.WebsiteScope
	if err := database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		var err error
		scope, err = uc.access.AuthorizeWebsite(txCtx, in.PrincipalID, in.WebsiteID)
		return err
	}); err != nil {
		return nil, err
	}

	var items []overviewdomain.MetricItem
	if err := database.RunReplicaReadTx(ctx, uc.replicaMgr, func(txCtx context.Context) error {
		var err error
		items, err = uc.repo.QueryMetrics(txCtx, scope.WebsiteID, dim, in.Start, in.End, in.Filters, limit)
		return err
	}); err != nil {
		return nil, fmt.Errorf("query metrics: %w", err)
	}
	return items, nil
}

// ListDetailsInput 定义会话与事件明细分页入参。
type ListDetailsInput struct {
	PrincipalID uuid.UUID
	WebsiteID   uuid.UUID
	Start       time.Time
	End         time.Time
	Filters     []overviewdomain.FilterClause
	Search      string
	EventType   int16
	VisitID     *uuid.UUID
	Limit       int32
	Offset      int32
}

// ListSessions 分页查询访问会话摘要明细（含总数、地理与环境信息及受控筛选）。
type ListSessions struct {
	txMgr  database.TransactionManager
	access overviewdomain.WebsiteAccessReader
	repo   overviewdomain.Repository
}

func NewListSessions(txMgr database.TransactionManager, access overviewdomain.WebsiteAccessReader, repo overviewdomain.Repository) *ListSessions {
	return &ListSessions{txMgr: txMgr, access: access, repo: repo}
}

func (uc *ListSessions) Handle(ctx context.Context, in ListDetailsInput) (overviewdomain.SessionPage, error) {
	if !in.End.After(in.Start) {
		return overviewdomain.SessionPage{}, overviewdomain.ErrInvalidTimeRange
	}
	if _, _, _, err := builder.ClassifyFilters(in.Filters); err != nil {
		return overviewdomain.SessionPage{}, err
	}
	limit := clampLimit(in.Limit, 25, 200)
	offset := in.Offset
	if offset < 0 {
		offset = 0
	}

	var page overviewdomain.SessionPage
	if err := database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		scope, err := uc.access.AuthorizeWebsite(txCtx, in.PrincipalID, in.WebsiteID)
		if err != nil {
			return err
		}
		page, err = uc.repo.QuerySessions(txCtx, scope.WebsiteID, in.Start, in.End, overviewdomain.DetailsFilter{
			Filters: in.Filters,
			Search:  in.Search,
		}, limit, offset)
		return err
	}); err != nil {
		return overviewdomain.SessionPage{}, fmt.Errorf("list sessions: %w", err)
	}
	return page, nil
}

// ListEvents 分页查询事件明细（支持受控白名单筛选、事件类型过滤与单会话轨迹追溯）。
type ListEvents struct {
	txMgr      database.TransactionManager
	replicaMgr database.ReplicaTransactionManager
	access     overviewdomain.WebsiteAccessReader
	repo       overviewdomain.Repository
}

func NewListEvents(
	txMgr database.TransactionManager,
	replicaMgr database.ReplicaTransactionManager,
	access overviewdomain.WebsiteAccessReader,
	repo overviewdomain.Repository,
) *ListEvents {
	return &ListEvents{txMgr: txMgr, replicaMgr: replicaMgr, access: access, repo: repo}
}

func (uc *ListEvents) Handle(ctx context.Context, in ListDetailsInput) (overviewdomain.EventPage, error) {
	if !in.End.After(in.Start) {
		return overviewdomain.EventPage{}, overviewdomain.ErrInvalidTimeRange
	}
	if _, _, _, err := builder.ClassifyFilters(in.Filters); err != nil {
		return overviewdomain.EventPage{}, err
	}
	limit := clampLimit(in.Limit, 25, 200)
	offset := in.Offset
	if offset < 0 {
		offset = 0
	}

	var scope overviewdomain.WebsiteScope
	if err := database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		var err error
		scope, err = uc.access.AuthorizeWebsite(txCtx, in.PrincipalID, in.WebsiteID)
		return err
	}); err != nil {
		return overviewdomain.EventPage{}, err
	}

	var page overviewdomain.EventPage
	if err := database.RunReplicaReadTx(ctx, uc.replicaMgr, func(txCtx context.Context) error {
		var err error
		page, err = uc.repo.QueryEvents(txCtx, scope.WebsiteID, in.Start, in.End, overviewdomain.DetailsFilter{
			Filters:   in.Filters,
			Search:    in.Search,
			EventType: in.EventType,
			VisitID:   in.VisitID,
		}, limit, offset)
		return err
	}); err != nil {
		return overviewdomain.EventPage{}, fmt.Errorf("list events: %w", err)
	}
	return page, nil
}

// GetEventDataInput 定义自定义事件 JSONB 属性聚合查询入参。
type GetEventDataInput struct {
	PrincipalID uuid.UUID
	WebsiteID   uuid.UUID
	Start       time.Time
	End         time.Time
	Filters     []overviewdomain.FilterClause
	EventName   string
	PropertyKey string
	Limit       int32
}

// GetEventData 在多租户授权核验后，经只读副本事务执行事件 JSONB 属性键值聚合。
type GetEventData struct {
	txMgr      database.TransactionManager
	replicaMgr database.ReplicaTransactionManager
	access     overviewdomain.WebsiteAccessReader
	repo       overviewdomain.Repository
}

func NewGetEventData(
	txMgr database.TransactionManager,
	replicaMgr database.ReplicaTransactionManager,
	access overviewdomain.WebsiteAccessReader,
	repo overviewdomain.Repository,
) *GetEventData {
	return &GetEventData{txMgr: txMgr, replicaMgr: replicaMgr, access: access, repo: repo}
}

func (uc *GetEventData) Handle(ctx context.Context, in GetEventDataInput) (overviewdomain.EventDataResult, error) {
	if !in.End.After(in.Start) {
		return overviewdomain.EventDataResult{}, overviewdomain.ErrInvalidTimeRange
	}
	if _, _, _, err := builder.ClassifyFilters(in.Filters); err != nil {
		return overviewdomain.EventDataResult{}, err
	}
	limit := clampLimit(in.Limit, 100, 500)

	var scope overviewdomain.WebsiteScope
	if err := database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		var err error
		scope, err = uc.access.AuthorizeWebsite(txCtx, in.PrincipalID, in.WebsiteID)
		return err
	}); err != nil {
		return overviewdomain.EventDataResult{}, err
	}

	var result overviewdomain.EventDataResult
	if err := database.RunReplicaReadTx(ctx, uc.replicaMgr, func(txCtx context.Context) error {
		var err error
		result, err = uc.repo.QueryEventData(txCtx, scope.WebsiteID, in.Start, in.End, overviewdomain.EventDataFilter{
			Filters:     in.Filters,
			EventName:   strings.TrimSpace(in.EventName),
			PropertyKey: strings.TrimSpace(in.PropertyKey),
			Limit:       limit,
		})
		return err
	}); err != nil {
		return overviewdomain.EventDataResult{}, fmt.Errorf("query event data: %w", err)
	}
	return result, nil
}

func clampLimit(v, def, maxVal int32) int32 {
	if v <= 0 {
		return def
	}
	if v > maxVal {
		return maxVal
	}
	return v
}
