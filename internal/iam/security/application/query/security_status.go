package query

import (
	"context"
	"errors"

	"github.com/google/uuid"

	secdomain "umami-go/internal/iam/security/domain"
	"umami-go/shared/infrastructure/database"
)

// SecurityStatusQuery 查询主体实时 2FA 状态与动态计算的可用 Step-Up 方式（规范 §9.1）。
type SecurityStatusQuery struct {
	tx   database.TransactionManager
	repo secdomain.Repository
}

func NewSecurityStatusQuery(tx database.TransactionManager, repo secdomain.Repository) *SecurityStatusQuery {
	return &SecurityStatusQuery{tx: tx, repo: repo}
}

func (q *SecurityStatusQuery) HandleGetStatus(ctx context.Context, userID uuid.UUID) (secdomain.SecurityStatus, error) {
	var status secdomain.SecurityStatus
	if err := database.RunReadTx(ctx, q.tx, func(txCtx context.Context) error {
		rec, err := q.repo.FindTOTPByUser(txCtx, userID)
		if err != nil {
			if errors.Is(err, secdomain.ErrTOTPNotEnrolled) {
				status = secdomain.SecurityStatus{
					Enabled:                false,
					Enrolled:               false,
					RemainingRecoveryCodes: 0,
					AvailableStepUpMethods: []string{},
				}
				return nil
			}
			return err
		}
		unused, cErr := q.repo.CountUnusedRecoveryCodes(txCtx, userID)
		if cErr != nil {
			return cErr
		}
		status = secdomain.SecurityStatus{
			Enabled:                rec.Enabled,
			Enrolled:               true,
			RemainingRecoveryCodes: unused,
			AvailableStepUpMethods: secdomain.ComputeAvailableStepUpMethods(rec.Enabled, unused),
		}
		return nil
	}); err != nil {
		return secdomain.SecurityStatus{}, err
	}
	return status, nil
}
