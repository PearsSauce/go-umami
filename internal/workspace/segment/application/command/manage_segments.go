package command

import (
	"context"
	"time"

	"github.com/google/uuid"

	segmentdomain "umami-go/internal/workspace/segment/domain"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/database"
)

type CreateSegmentInput struct {
	PrincipalID uuid.UUID
	WebsiteID   uuid.UUID
	Kind        segmentdomain.Kind
	Name        string
	Parameters  segmentdomain.SegmentParameters
}

type CreateAnnotationInput struct {
	PrincipalID uuid.UUID
	WebsiteID   uuid.UUID
	EventDate   string
	Title       string
	Note        string
}

// ManageSegments 承载分段、Cohort 与时间线标注的写事务用例，并严格校验站点写权限。
type ManageSegments struct {
	txMgr  database.TransactionManager
	access segmentdomain.WebsitePermissionReader
	repo   segmentdomain.Repository
}

func NewManageSegments(
	txMgr database.TransactionManager,
	access segmentdomain.WebsitePermissionReader,
	repo segmentdomain.Repository,
) *ManageSegments {
	return &ManageSegments{txMgr: txMgr, access: access, repo: repo}
}

func (uc *ManageSegments) HandleCreateSegment(ctx context.Context, in CreateSegmentInput) (segmentdomain.Segment, error) {
	now := time.Now().UTC()
	seg, err := segmentdomain.NewSegment(idgen.MustNewV7(), in.WebsiteID, in.PrincipalID, in.Kind, in.Name, in.Parameters, now)
	if err != nil {
		return segmentdomain.Segment{}, err
	}
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		level, authErr := uc.access.CheckWebsiteAccess(txCtx, in.PrincipalID, in.WebsiteID)
		if authErr != nil {
			return authErr
		}
		if level < segmentdomain.AccessWrite {
			return segmentdomain.ErrWebsiteForbidden
		}
		return uc.repo.CreateSegment(txCtx, seg)
	}); err != nil {
		return segmentdomain.Segment{}, err
	}
	return seg, nil
}

func (uc *ManageSegments) HandleDeleteSegment(ctx context.Context, principalID, websiteID, segmentID uuid.UUID) error {
	return database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		level, authErr := uc.access.CheckWebsiteAccess(txCtx, principalID, websiteID)
		if authErr != nil {
			return authErr
		}
		if level < segmentdomain.AccessWrite {
			return segmentdomain.ErrWebsiteForbidden
		}
		return uc.repo.DeleteSegment(txCtx, websiteID, segmentID)
	})
}

func (uc *ManageSegments) HandleCreateAnnotation(ctx context.Context, in CreateAnnotationInput) (segmentdomain.Annotation, error) {
	now := time.Now().UTC()
	ann, parsedDate, err := segmentdomain.NewAnnotation(idgen.MustNewV7(), in.WebsiteID, in.PrincipalID, in.EventDate, in.Title, in.Note, now)
	if err != nil {
		return segmentdomain.Annotation{}, err
	}
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		level, authErr := uc.access.CheckWebsiteAccess(txCtx, in.PrincipalID, in.WebsiteID)
		if authErr != nil {
			return authErr
		}
		if level < segmentdomain.AccessWrite {
			return segmentdomain.ErrWebsiteForbidden
		}
		return uc.repo.CreateAnnotation(txCtx, ann, parsedDate)
	}); err != nil {
		return segmentdomain.Annotation{}, err
	}
	return ann, nil
}

func (uc *ManageSegments) HandleDeleteAnnotation(ctx context.Context, principalID, websiteID, annotationID uuid.UUID) error {
	return database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		level, authErr := uc.access.CheckWebsiteAccess(txCtx, principalID, websiteID)
		if authErr != nil {
			return authErr
		}
		if level < segmentdomain.AccessWrite {
			return segmentdomain.ErrWebsiteForbidden
		}
		return uc.repo.DeleteAnnotation(txCtx, websiteID, annotationID)
	})
}
