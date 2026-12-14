package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	segmentdomain "umami-go/internal/workspace/segment/domain"
	"umami-go/internal/workspace/segment/infrastructure/repository/db"
	"umami-go/shared/infrastructure/database"
)

// SegmentRepo 实现 workspace.segment 仓储接口，首行强制走 inTx(ctx) 事务守卫（规范 §4.2）。
type SegmentRepo struct{}

func NewSegmentRepo() *SegmentRepo {
	return &SegmentRepo{}
}

func inTx(ctx context.Context) (*db.Queries, error) {
	tx, err := database.MustTx(ctx)
	if err != nil {
		return nil, err
	}
	return db.New(tx), nil
}

func (r *SegmentRepo) CreateSegment(ctx context.Context, seg segmentdomain.Segment) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.CreateSegment(ctx, db.CreateSegmentParams{
		ID:         seg.ID,
		WebsiteID:  seg.WebsiteID,
		CreatedBy:  seg.CreatedBy,
		Kind:       string(seg.Kind),
		Name:       seg.Name,
		Parameters: []byte(seg.Parameters),
		CreatedAt:  seg.CreatedAt,
		UpdatedAt:  seg.UpdatedAt,
	}); err != nil {
		return fmt.Errorf("insert workspace segment: %w", err)
	}
	return nil
}

func (r *SegmentRepo) ListSegments(ctx context.Context, websiteID uuid.UUID, kind segmentdomain.Kind) ([]segmentdomain.Segment, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListSegmentsByWebsite(ctx, db.ListSegmentsByWebsiteParams{
		WebsiteID: websiteID,
		Column2:   string(kind),
	})
	if err != nil {
		return nil, fmt.Errorf("list workspace segments: %w", err)
	}
	out := make([]segmentdomain.Segment, 0, len(rows))
	for _, row := range rows {
		out = append(out, segmentdomain.Segment{
			ID:         row.ID,
			WebsiteID:  row.WebsiteID,
			CreatedBy:  row.CreatedBy,
			Kind:       segmentdomain.Kind(row.Kind),
			Name:       row.Name,
			Parameters: json.RawMessage(row.Parameters),
			CreatedAt:  row.CreatedAt,
			UpdatedAt:  row.UpdatedAt,
		})
	}
	return out, nil
}

func (r *SegmentRepo) DeleteSegment(ctx context.Context, websiteID, segmentID uuid.UUID) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	affected, err := q.DeleteSegment(ctx, db.DeleteSegmentParams{
		ID:        segmentID,
		WebsiteID: websiteID,
	})
	if err != nil {
		return fmt.Errorf("delete workspace segment: %w", err)
	}
	if affected == 0 {
		return segmentdomain.ErrSegmentNotFound
	}
	return nil
}

func (r *SegmentRepo) CreateAnnotation(ctx context.Context, ann segmentdomain.Annotation, eventDate time.Time) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.CreateAnnotation(ctx, db.CreateAnnotationParams{
		ID:        ann.ID,
		WebsiteID: ann.WebsiteID,
		CreatedBy: ann.CreatedBy,
		EventDate: eventDate,
		Title:     ann.Title,
		Note:      ann.Note,
		CreatedAt: ann.CreatedAt,
		UpdatedAt: ann.UpdatedAt,
	}); err != nil {
		return fmt.Errorf("insert workspace annotation: %w", err)
	}
	return nil
}

func (r *SegmentRepo) ListAnnotations(ctx context.Context, websiteID uuid.UUID, startDate, endDate time.Time) ([]segmentdomain.Annotation, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListAnnotationsByWebsite(ctx, db.ListAnnotationsByWebsiteParams{
		WebsiteID: websiteID,
		Column2:   startDate,
		Column3:   endDate,
	})
	if err != nil {
		return nil, fmt.Errorf("list workspace annotations: %w", err)
	}
	out := make([]segmentdomain.Annotation, 0, len(rows))
	for _, row := range rows {
		out = append(out, segmentdomain.Annotation{
			ID:        row.ID,
			WebsiteID: row.WebsiteID,
			CreatedBy: row.CreatedBy,
			EventDate: row.EventDate.Format("2006-01-02"),
			Title:     row.Title,
			Note:      row.Note,
			CreatedAt: row.CreatedAt,
			UpdatedAt: row.UpdatedAt,
		})
	}
	return out, nil
}

func (r *SegmentRepo) DeleteAnnotation(ctx context.Context, websiteID, annotationID uuid.UUID) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	affected, err := q.DeleteAnnotation(ctx, db.DeleteAnnotationParams{
		ID:        annotationID,
		WebsiteID: websiteID,
	})
	if err != nil {
		return fmt.Errorf("delete workspace annotation: %w", err)
	}
	if affected == 0 {
		return segmentdomain.ErrAnnotationNotFound
	}
	return nil
}
