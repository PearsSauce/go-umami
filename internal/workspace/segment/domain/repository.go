package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Repository 定义 workspace.segment 仓储契约；全部实现首行必须走 inTx(ctx)。
type Repository interface {
	CreateSegment(ctx context.Context, seg Segment) error
	ListSegments(ctx context.Context, websiteID uuid.UUID, kind Kind) ([]Segment, error)
	DeleteSegment(ctx context.Context, websiteID, segmentID uuid.UUID) error

	CreateAnnotation(ctx context.Context, ann Annotation, eventDate time.Time) error
	ListAnnotations(ctx context.Context, websiteID uuid.UUID, startDate, endDate time.Time) ([]Annotation, error)
	DeleteAnnotation(ctx context.Context, websiteID, annotationID uuid.UUID) error
}
