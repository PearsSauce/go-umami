package query

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"

	expdomain "umami-go/internal/analytics/experience/domain"
	"umami-go/shared/infrastructure/blobstore"
	"umami-go/shared/infrastructure/database"
)

// GetExperience 承载 Session Replay 清单、鉴权零解压 Range 透传、Heatmap、Error Tracking 与 Core Web Vitals 查询用例。
// 所有 BlobStore 读取均严格安排在数据库只读事务结束之后执行（规范 §4.4）。
type GetExperience struct {
	primaryTx database.TransactionManager
	replicaTx database.ReplicaTransactionManager
	access    expdomain.WebsiteAccessReader
	repo      expdomain.Repository
	blobs     blobstore.Store
}

func NewGetExperience(
	primaryTx database.TransactionManager,
	replicaTx database.ReplicaTransactionManager,
	access expdomain.WebsiteAccessReader,
	repo expdomain.Repository,
	blobs blobstore.Store,
) *GetExperience {
	return &GetExperience{
		primaryTx: primaryTx,
		replicaTx: replicaTx,
		access:    access,
		repo:      repo,
		blobs:     blobs,
	}
}

func (q *GetExperience) HandleListReplays(ctx context.Context, principalID, websiteID uuid.UUID, limit int32) ([]expdomain.ReplaySessionItem, error) {
	scope, err := q.authorize(ctx, principalID, websiteID)
	if err != nil {
		return nil, err
	}
	var items []expdomain.ReplaySessionItem
	if err := database.RunReplicaReadTx(ctx, q.replicaTx, func(txCtx context.Context) error {
		rows, listErr := q.repo.ListReplaySessions(txCtx, scope.WebsiteID, limit)
		if listErr != nil {
			return listErr
		}
		items = rows
		return nil
	}); err != nil {
		return nil, err
	}
	return items, nil
}

func (q *GetExperience) HandleListReplayChunks(ctx context.Context, principalID, websiteID, sessionID uuid.UUID) ([]expdomain.ReplayChunkManifest, error) {
	scope, err := q.authorize(ctx, principalID, websiteID)
	if err != nil {
		return nil, err
	}
	var chunks []expdomain.ReplayChunkManifest
	if err := database.RunReplicaReadTx(ctx, q.replicaTx, func(txCtx context.Context) error {
		rows, listErr := q.repo.ListReplayChunks(txCtx, scope.WebsiteID, sessionID)
		if listErr != nil {
			return listErr
		}
		chunks = rows
		return nil
	}); err != nil {
		return nil, err
	}
	return chunks, nil
}

// HandleOpenReplayChunkStream 经多租户鉴权与按站前缀核验后，于事务外直接打开 BlobStore 字节区间流。
func (q *GetExperience) HandleOpenReplayChunkStream(
	ctx context.Context,
	principalID, websiteID, sessionID, chunkID uuid.UUID,
) (io.ReadCloser, expdomain.ReplayChunkManifest, error) {
	scope, err := q.authorize(ctx, principalID, websiteID)
	if err != nil {
		return nil, expdomain.ReplayChunkManifest{}, err
	}
	var chunk expdomain.ReplayChunkManifest
	if err := database.RunReplicaReadTx(ctx, q.replicaTx, func(txCtx context.Context) error {
		row, findErr := q.repo.FindReplayChunk(txCtx, scope.WebsiteID, sessionID, chunkID)
		if findErr != nil {
			return findErr
		}
		chunk = row
		return nil
	}); err != nil {
		return nil, expdomain.ReplayChunkManifest{}, err
	}
	if err := expdomain.VerifyObjectPrefix("replay", scope.WebsiteID, chunk.ObjectKey); err != nil {
		return nil, expdomain.ReplayChunkManifest{}, err
	}
	// 严格在数据库事务外读取对象存储，避免 I/O 拖占数据库连接（规范 §4.4）。
	rc, err := q.blobs.GetRange(ctx, chunk.ObjectKey, chunk.ByteOffset, chunk.ByteLength)
	if err != nil {
		return nil, expdomain.ReplayChunkManifest{}, err
	}
	return rc, chunk, nil
}

func (q *GetExperience) HandleGetHeatmap(
	ctx context.Context,
	principalID, websiteID uuid.UUID,
	urlPath string,
	start, end time.Time,
) (expdomain.HeatmapQueryResult, error) {
	scope, err := q.authorize(ctx, principalID, websiteID)
	if err != nil {
		return expdomain.HeatmapQueryResult{}, err
	}

	var urls []string
	var points []expdomain.HeatmapPoint
	var snap *expdomain.HeatmapSnapshotInfo
	targetURL := strings.TrimSpace(urlPath)

	if err := database.RunReplicaReadTx(ctx, q.replicaTx, func(txCtx context.Context) error {
		avail, uErr := q.repo.ListHeatmapURLs(txCtx, scope.WebsiteID)
		if uErr != nil {
			return uErr
		}
		urls = avail
		if targetURL == "" && len(avail) > 0 {
			targetURL = avail[0]
		}
		if targetURL == "" {
			targetURL = "/"
		}
		pts, pErr := q.repo.ListHeatmapPoints(txCtx, scope.WebsiteID, targetURL, start, end, 500)
		if pErr != nil {
			return pErr
		}
		points = pts

		foundSnap, sErr := q.repo.FindLatestHeatmapSnapshot(txCtx, scope.WebsiteID, targetURL)
		if sErr == nil {
			snap = &foundSnap
		} else if !errors.Is(sErr, expdomain.ErrSnapshotNotFound) {
			return sErr
		}
		return nil
	}); err != nil {
		return expdomain.HeatmapQueryResult{}, err
	}

	var totalClicks int64
	for _, pt := range points {
		totalClicks += pt.Clicks
	}
	return expdomain.HeatmapQueryResult{
		WebsiteID:     scope.WebsiteID,
		URLPath:       targetURL,
		AvailableURLs: urls,
		TotalClicks:   totalClicks,
		Points:        points,
		Snapshot:      snap,
	}, nil
}

func (q *GetExperience) HandleOpenHeatmapSnapshot(
	ctx context.Context,
	principalID, websiteID uuid.UUID,
	urlPath string,
) (io.ReadCloser, expdomain.HeatmapSnapshotInfo, error) {
	scope, err := q.authorize(ctx, principalID, websiteID)
	if err != nil {
		return nil, expdomain.HeatmapSnapshotInfo{}, err
	}
	targetURL := strings.TrimSpace(urlPath)
	if targetURL == "" {
		targetURL = "/"
	}
	var snap expdomain.HeatmapSnapshotInfo
	if err := database.RunReplicaReadTx(ctx, q.replicaTx, func(txCtx context.Context) error {
		row, findErr := q.repo.FindLatestHeatmapSnapshot(txCtx, scope.WebsiteID, targetURL)
		if findErr != nil {
			return findErr
		}
		snap = row
		return nil
	}); err != nil {
		return nil, expdomain.HeatmapSnapshotInfo{}, err
	}
	if err := expdomain.VerifyObjectPrefix("snapshot", scope.WebsiteID, snap.ObjectKey); err != nil {
		return nil, expdomain.HeatmapSnapshotInfo{}, err
	}
	rc, err := q.blobs.GetRange(ctx, snap.ObjectKey, 0, snap.ByteLength)
	if err != nil {
		return nil, expdomain.HeatmapSnapshotInfo{}, err
	}
	return rc, snap, nil
}

func (q *GetExperience) HandleListErrorIssues(
	ctx context.Context,
	principalID, websiteID uuid.UUID,
	status string,
	start, end time.Time,
	limit int32,
) ([]expdomain.ErrorIssueItem, error) {
	scope, err := q.authorize(ctx, principalID, websiteID)
	if err != nil {
		return nil, err
	}
	filterStatus := strings.ToLower(strings.TrimSpace(status))
	if filterStatus != "" && filterStatus != "all" {
		validated, vErr := expdomain.ValidateIssueStatus(filterStatus)
		if vErr != nil {
			return nil, vErr
		}
		filterStatus = validated
	} else {
		filterStatus = ""
	}

	var items []expdomain.ErrorIssueItem
	if err := database.RunReplicaReadTx(ctx, q.replicaTx, func(txCtx context.Context) error {
		rows, listErr := q.repo.ListErrorIssues(txCtx, scope.WebsiteID, filterStatus, start, end, limit)
		if listErr != nil {
			return listErr
		}
		items = rows
		return nil
	}); err != nil {
		return nil, err
	}
	return items, nil
}

func (q *GetExperience) HandleListErrorEvents(
	ctx context.Context,
	principalID, websiteID, issueID uuid.UUID,
	limit int32,
) ([]expdomain.ErrorEventItem, error) {
	scope, err := q.authorize(ctx, principalID, websiteID)
	if err != nil {
		return nil, err
	}
	var items []expdomain.ErrorEventItem
	if err := database.RunReplicaReadTx(ctx, q.replicaTx, func(txCtx context.Context) error {
		rows, listErr := q.repo.ListErrorEvents(txCtx, scope.WebsiteID, issueID, limit)
		if listErr != nil {
			return listErr
		}
		items = rows
		return nil
	}); err != nil {
		return nil, err
	}
	return items, nil
}

func (q *GetExperience) HandleGetVitals(
	ctx context.Context,
	principalID, websiteID uuid.UUID,
	urlPath string,
	start, end time.Time,
) (expdomain.VitalsReport, error) {
	scope, err := q.authorize(ctx, principalID, websiteID)
	if err != nil {
		return expdomain.VitalsReport{}, err
	}
	cleanURL := strings.TrimSpace(urlPath)

	var metrics []expdomain.VitalMetricSummary
	var paths []expdomain.VitalPathBreakdown
	if err := database.RunReplicaReadTx(ctx, q.replicaTx, func(txCtx context.Context) error {
		m, mErr := q.repo.GetVitalsSummary(txCtx, scope.WebsiteID, cleanURL, start, end)
		if mErr != nil {
			return mErr
		}
		metrics = m
		p, pErr := q.repo.ListVitalsByPath(txCtx, scope.WebsiteID, start, end, 20)
		if pErr != nil {
			return pErr
		}
		paths = p
		return nil
	}); err != nil {
		return expdomain.VitalsReport{}, err
	}

	var totalSamples int64
	for _, m := range metrics {
		totalSamples += m.Samples
	}
	return expdomain.VitalsReport{
		WebsiteID:    scope.WebsiteID,
		URLPath:      cleanURL,
		TotalSamples: totalSamples,
		Metrics:      metrics,
		Paths:        paths,
	}, nil
}

func (q *GetExperience) authorize(ctx context.Context, principalID, websiteID uuid.UUID) (expdomain.WebsiteScope, error) {
	var scope expdomain.WebsiteScope
	err := database.RunReadTx(ctx, q.primaryTx, func(txCtx context.Context) error {
		s, authErr := q.access.AuthorizeWebsite(txCtx, principalID, websiteID)
		if authErr != nil {
			return authErr
		}
		scope = s
		return nil
	})
	return scope, err
}
