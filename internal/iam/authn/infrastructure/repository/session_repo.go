package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	authndomain "umami-go/internal/iam/authn/domain"
	"umami-go/internal/iam/authn/infrastructure/repository/db"
	"umami-go/shared/infrastructure/database"
)

// SessionRepo 实现会话与认证审计仓储；每个方法首行通过 inTx(ctx) 取事务守卫（规范 §4.2）。
type SessionRepo struct{}

func NewSessionRepo() *SessionRepo {
	return &SessionRepo{}
}

func inTx(ctx context.Context) (*db.Queries, error) {
	tx, err := database.MustTx(ctx)
	if err != nil {
		return nil, err
	}
	return db.New(tx), nil
}

func (r *SessionRepo) CreateSession(ctx context.Context, rec authndomain.SessionRecord) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.CreateSession(ctx, db.CreateSessionParams{
		SessionNo:   rec.SessionNo,
		PrincipalID: rec.PrincipalID,
		ClientID:    rec.ClientID,
		RefreshHash: rec.RefreshHash,
		ExpiresAt:   rec.ExpiresAt,
		LastUsedAt:  rec.Now,
	}); err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	return nil
}

// IsActiveSessionFor 校验会话号、主体与客户端三元归属，严禁添加存活缓存（规范 §9.1）。
func (r *SessionRepo) IsActiveSessionFor(ctx context.Context, sessionNo string, principalID uuid.UUID, clientID string, now time.Time) (bool, error) {
	q, err := inTx(ctx)
	if err != nil {
		return false, err
	}
	active, err := q.IsActiveSessionFor(ctx, db.IsActiveSessionForParams{
		SessionNo:   sessionNo,
		PrincipalID: principalID,
		ClientID:    clientID,
		ExpiresAt:   now,
	})
	if err != nil {
		return false, fmt.Errorf("check active session: %w", err)
	}
	return active, nil
}

func (r *SessionRepo) GetSessionForRefresh(ctx context.Context, sessionNo string, principalID uuid.UUID, clientID string) (authndomain.RefreshSessionState, error) {
	q, err := inTx(ctx)
	if err != nil {
		return authndomain.RefreshSessionState{}, err
	}
	row, err := q.GetSessionForRefresh(ctx, db.GetSessionForRefreshParams{
		SessionNo:   sessionNo,
		PrincipalID: principalID,
		ClientID:    clientID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return authndomain.RefreshSessionState{}, authndomain.ErrSessionNotFound
		}
		return authndomain.RefreshSessionState{}, fmt.Errorf("select session for refresh: %w", err)
	}
	return authndomain.RefreshSessionState{
		SessionNo:   row.SessionNo,
		PrincipalID: row.PrincipalID,
		ClientID:    row.ClientID,
		RefreshHash: row.RefreshHash,
		ExpiresAt:   row.ExpiresAt,
		Revoked:     row.RevokedAt.Valid,
	}, nil
}

func (r *SessionRepo) RotateRefreshCAS(ctx context.Context, sessionNo string, principalID uuid.UUID, clientID, expectedHash, newHash string, now time.Time) (bool, error) {
	q, err := inTx(ctx)
	if err != nil {
		return false, err
	}
	_, err = q.RotateRefreshCAS(ctx, db.RotateRefreshCASParams{
		SessionNo:     sessionNo,
		PrincipalID:   principalID,
		ClientID:      clientID,
		RefreshHash:   newHash,
		LastUsedAt:    now,
		RefreshHash_2: expectedHash,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("rotate refresh cas: %w", err)
	}
	return true, nil
}

func (r *SessionRepo) RevokeSession(ctx context.Context, sessionNo string, principalID uuid.UUID, clientID string, now time.Time) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.RevokeSession(ctx, db.RevokeSessionParams{
		SessionNo:   sessionNo,
		PrincipalID: principalID,
		ClientID:    clientID,
		RevokedAt:   pgtype.Timestamptz{Time: now, Valid: true},
	}); err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	return nil
}

func (r *SessionRepo) RevokeAllByPrincipal(ctx context.Context, principalID uuid.UUID, now time.Time) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.RevokeAllSessionsByPrincipal(ctx, db.RevokeAllSessionsByPrincipalParams{
		PrincipalID: principalID,
		RevokedAt:   pgtype.Timestamptz{Time: now, Valid: true},
	}); err != nil {
		return fmt.Errorf("revoke all sessions: %w", err)
	}
	return nil
}

func (r *SessionRepo) RevokeOtherByPrincipal(ctx context.Context, principalID uuid.UUID, keepSessionNo string, now time.Time) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.RevokeOtherSessionsByPrincipal(ctx, db.RevokeOtherSessionsByPrincipalParams{
		PrincipalID: principalID,
		SessionNo:   keepSessionNo,
		RevokedAt:   pgtype.Timestamptz{Time: now, Valid: true},
	}); err != nil {
		return fmt.Errorf("revoke other sessions: %w", err)
	}
	return nil
}

func (r *SessionRepo) RecordAttempt(ctx context.Context, rec authndomain.AuthAuditRecord) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	var pid pgtype.UUID
	if rec.PrincipalID != nil {
		pid = pgtype.UUID{Bytes: *rec.PrincipalID, Valid: true}
	}
	if err := q.InsertAuthAudit(ctx, db.InsertAuthAuditParams{
		ID:             rec.ID,
		PrincipalID:    pid,
		IdentifierHash: rec.IdentifierHash,
		Action:         rec.Action,
		Outcome:        rec.Outcome,
		Reason:         rec.Reason,
		MaskedIp:       rec.MaskedIP,
		UserAgent:      rec.UserAgent,
		CreatedAt:      rec.CreatedAt,
	}); err != nil {
		return fmt.Errorf("insert auth audit: %w", err)
	}
	return nil
}
