package command

import (
	"context"

	"github.com/google/uuid"

	expdomain "umami-go/internal/analytics/experience/domain"
	"umami-go/shared/infrastructure/database"
)

// UpdateErrorIssue 经多租户写权限核验后，通过窄口在单事务内更新错误问题状态（open / resolved / ignored）。
type UpdateErrorIssue struct {
	tx     database.TransactionManager
	access expdomain.WebsiteAccessReader
	writer expdomain.ErrorIssueStatusWriter
}

func NewUpdateErrorIssue(
	tx database.TransactionManager,
	access expdomain.WebsiteAccessReader,
	writer expdomain.ErrorIssueStatusWriter,
) *UpdateErrorIssue {
	return &UpdateErrorIssue{
		tx:     tx,
		access: access,
		writer: writer,
	}
}

func (c *UpdateErrorIssue) HandleUpdateIssueStatus(
	ctx context.Context,
	principalID, websiteID, issueID uuid.UUID,
	rawStatus string,
) (expdomain.ErrorIssueItem, error) {
	status, err := expdomain.ValidateIssueStatus(rawStatus)
	if err != nil {
		return expdomain.ErrorIssueItem{}, err
	}

	var updated expdomain.ErrorIssueItem
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		scope, authErr := c.access.AuthorizeWebsiteWrite(txCtx, principalID, websiteID)
		if authErr != nil {
			return authErr
		}
		item, setErr := c.writer.SetIssueStatus(txCtx, scope.WebsiteID, issueID, status)
		if setErr != nil {
			return setErr
		}
		updated = item
		return nil
	}); err != nil {
		return expdomain.ErrorIssueItem{}, err
	}
	return updated, nil
}
