package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	secdomain "umami-go/internal/iam/security/domain"
	"umami-go/internal/iam/security/infrastructure/repository/db"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/database"
)

// SecurityRepo 实现 iam.security 持久化契约；所有方法首行调用 inTx(ctx)。
type SecurityRepo struct{}

func NewSecurityRepo() *SecurityRepo {
	return &SecurityRepo{}
}

func inTx(ctx context.Context) (database.Transaction, error) {
	return database.MustTx(ctx)
}

func (r *SecurityRepo) UpsertTOTPEnrollment(ctx context.Context, userID uuid.UUID, secretCiphertext []byte, enrolledAt time.Time) error {
	tx, err := inTx(ctx)
	if err != nil {
		return err
	}
	return db.New(tx).UpsertTOTPEnrollment(ctx, db.UpsertTOTPEnrollmentParams{
		UserID:           userID,
		SecretCiphertext: secretCiphertext,
		EnrolledAt:       enrolledAt.UTC(),
	})
}

func (r *SecurityRepo) FindTOTPByUser(ctx context.Context, userID uuid.UUID) (secdomain.TOTPRecord, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return secdomain.TOTPRecord{}, err
	}
	row, err := db.New(tx).FindTOTPByUser(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return secdomain.TOTPRecord{}, secdomain.ErrTOTPNotEnrolled
		}
		return secdomain.TOTPRecord{}, err
	}
	var verifiedAt *time.Time
	if row.VerifiedAt.Valid {
		t := row.VerifiedAt.Time.UTC()
		verifiedAt = &t
	}
	return secdomain.TOTPRecord{
		UserID:           row.UserID,
		SecretCiphertext: row.SecretCiphertext,
		Enabled:          row.Enabled,
		EnrolledAt:       row.EnrolledAt,
		VerifiedAt:       verifiedAt,
		LastUsedStep:     row.LastUsedStep,
	}, nil
}

func (r *SecurityRepo) EnableTOTP(ctx context.Context, userID uuid.UUID, verifiedAt time.Time, lastStep int64) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	return db.New(tx).EnableTOTP(ctx, db.EnableTOTPParams{
		UserID:       userID,
		VerifiedAt:   pgtype.Timestamptz{Time: verifiedAt.UTC(), Valid: true},
		LastUsedStep: lastStep,
	})
}

func (r *SecurityRepo) UpdateTOTPLastStep(ctx context.Context, userID uuid.UUID, step int64) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	return db.New(tx).UpdateTOTPLastStep(ctx, db.UpdateTOTPLastStepParams{
		UserID:       userID,
		LastUsedStep: step,
	})
}

func (r *SecurityRepo) DeleteTOTPByUser(ctx context.Context, userID uuid.UUID) error {
	tx, err := inTx(ctx)
	if err != nil {
		return err
	}
	return db.New(tx).DeleteTOTPByUser(ctx, userID)
}

func (r *SecurityRepo) ReplaceRecoveryCodes(ctx context.Context, userID uuid.UUID, hashes []string, createdAt time.Time) error {
	tx, err := inTx(ctx)
	if err != nil {
		return err
	}
	q := db.New(tx)
	if err := q.DeleteRecoveryCodesByUser(ctx, userID); err != nil {
		return err
	}
	ts := createdAt.UTC()
	for _, h := range hashes {
		if err := q.InsertRecoveryCode(ctx, db.InsertRecoveryCodeParams{
			ID:        idgen.MustNewV7(),
			UserID:    userID,
			CodeHash:  h,
			CreatedAt: ts,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (r *SecurityRepo) DeleteRecoveryCodesByUser(ctx context.Context, userID uuid.UUID) error {
	tx, err := inTx(ctx)
	if err != nil {
		return err
	}
	return db.New(tx).DeleteRecoveryCodesByUser(ctx, userID)
}

func (r *SecurityRepo) CountUnusedRecoveryCodes(ctx context.Context, userID uuid.UUID) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	return db.New(tx).CountUnusedRecoveryCodes(ctx, userID)
}

func (r *SecurityRepo) ConsumeRecoveryCode(ctx context.Context, userID uuid.UUID, codeHash string, usedAt time.Time) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	return db.New(tx).ConsumeRecoveryCode(ctx, db.ConsumeRecoveryCodeParams{
		UserID:   userID,
		CodeHash: codeHash,
		UsedAt:   pgtype.Timestamptz{Time: usedAt.UTC(), Valid: true},
	})
}

func (r *SecurityRepo) InsertStepUpTicket(
	ctx context.Context,
	id, userID uuid.UUID,
	scene, tokenHash, method string,
	expiresAt, createdAt time.Time,
) error {
	tx, err := inTx(ctx)
	if err != nil {
		return err
	}
	return db.New(tx).InsertStepUpTicket(ctx, db.InsertStepUpTicketParams{
		ID:        id,
		UserID:    userID,
		Scene:     scene,
		TokenHash: tokenHash,
		Method:    method,
		ExpiresAt: expiresAt.UTC(),
		CreatedAt: createdAt.UTC(),
	})
}

func (r *SecurityRepo) ConsumeStepUpTicket(ctx context.Context, userID uuid.UUID, scene, tokenHash string, now time.Time) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	return db.New(tx).ConsumeStepUpTicket(ctx, db.ConsumeStepUpTicketParams{
		UserID:     userID,
		Scene:      scene,
		TokenHash:  tokenHash,
		ConsumedAt: pgtype.Timestamptz{Time: now.UTC(), Valid: true},
	})
}

// PurgeExpiredStepUpTicketsBatch 按批次清理已过期或已消费超期的 Step-Up 二次确认票据。
func (r *SecurityRepo) PurgeExpiredStepUpTicketsBatch(ctx context.Context, cutoff time.Time, batchLimit int32) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	if batchLimit <= 0 {
		batchLimit = 5000
	}
	return db.New(tx).DeleteExpiredStepUpTicketsBatch(ctx, db.DeleteExpiredStepUpTicketsBatchParams{
		ExpiresAt: cutoff.UTC(),
		Limit:     batchLimit,
	})
}

// CountExpiredStepUpTickets 在只读事务内预估满足留存清理条件的 Step-Up 票据行数。
func (r *SecurityRepo) CountExpiredStepUpTickets(ctx context.Context, cutoff time.Time) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	return db.New(tx).CountExpiredStepUpTickets(ctx, cutoff.UTC())
}
