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

func (r *SessionRepo) CreateOIDCSession(ctx context.Context, rec authndomain.OIDCSessionRecord) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.CreateOIDCSession(ctx, db.CreateOIDCSessionParams{
		SessionNo:          rec.SessionNo,
		PrincipalID:        rec.PrincipalID,
		ClientID:           rec.ClientID,
		RefreshHash:        rec.RefreshHash,
		ExpiresAt:          rec.ExpiresAt,
		LastUsedAt:         rec.Now,
		ExternalProvider:   rec.ExternalProvider,
		ExternalIssuer:     rec.ExternalIssuer,
		ExternalSubject:    rec.ExternalSubject,
		ExternalSid:        rec.ExternalSID,
		ExternalRefreshEnc: rec.ExternalRefreshEnc,
	}); err != nil {
		return fmt.Errorf("insert oidc session: %w", err)
	}
	return nil
}

func (r *SessionRepo) RevokeSessionReturningExternal(ctx context.Context, sessionNo string, principalID uuid.UUID, clientID string, now time.Time) (authndomain.ExternalSessionMeta, error) {
	q, err := inTx(ctx)
	if err != nil {
		return authndomain.ExternalSessionMeta{}, err
	}
	row, err := q.RevokeSessionReturningExternal(ctx, db.RevokeSessionReturningExternalParams{
		SessionNo:   sessionNo,
		PrincipalID: principalID,
		ClientID:    clientID,
		RevokedAt:   pgtype.Timestamptz{Time: now, Valid: true},
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return authndomain.ExternalSessionMeta{}, nil
		}
		return authndomain.ExternalSessionMeta{}, fmt.Errorf("revoke session returning external: %w", err)
	}
	return authndomain.ExternalSessionMeta{
		ExternalProvider:   row.ExternalProvider,
		ExternalIssuer:     row.ExternalIssuer,
		ExternalRefreshEnc: row.ExternalRefreshEnc,
	}, nil
}

func (r *SessionRepo) RevokeSessionsByExternalSID(ctx context.Context, issuer, subject, sid string, now time.Time) (int64, error) {
	q, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	n, err := q.RevokeSessionsByExternalSID(ctx, db.RevokeSessionsByExternalSIDParams{
		ExternalIssuer:  issuer,
		ExternalSubject: subject,
		ExternalSid:     sid,
		RevokedAt:       pgtype.Timestamptz{Time: now, Valid: true},
	})
	if err != nil {
		return 0, fmt.Errorf("revoke sessions by external sid: %w", err)
	}
	return n, nil
}

func (r *SessionRepo) RevokeSessionsByExternalSIDOnly(ctx context.Context, issuer, sid string, now time.Time) (int64, error) {
	q, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	n, err := q.RevokeSessionsByExternalSIDOnly(ctx, db.RevokeSessionsByExternalSIDOnlyParams{
		ExternalIssuer: issuer,
		ExternalSid:    sid,
		RevokedAt:      pgtype.Timestamptz{Time: now, Valid: true},
	})
	if err != nil {
		return 0, fmt.Errorf("revoke sessions by external sid only: %w", err)
	}
	return n, nil
}

func (r *SessionRepo) RevokeSessionsByExternalSubject(ctx context.Context, issuer, subject string, now time.Time) (int64, error) {
	q, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	n, err := q.RevokeSessionsByExternalSubject(ctx, db.RevokeSessionsByExternalSubjectParams{
		ExternalIssuer:  issuer,
		ExternalSubject: subject,
		RevokedAt:       pgtype.Timestamptz{Time: now, Valid: true},
	})
	if err != nil {
		return 0, fmt.Errorf("revoke sessions by external subject: %w", err)
	}
	return n, nil
}

func (r *SessionRepo) InsertOIDCTransaction(ctx context.Context, rec authndomain.OIDCTransactionRecord) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	var linkUID pgtype.UUID
	if rec.LinkUserID != nil {
		linkUID = pgtype.UUID{Bytes: *rec.LinkUserID, Valid: true}
	}
	if err := q.InsertOIDCTransaction(ctx, db.InsertOIDCTransactionParams{
		StateHash:       rec.StateHash,
		BindingHash:     rec.BindingHash,
		Intent:          rec.Intent,
		LinkUserID:      linkUID,
		Nonce:           rec.Nonce,
		CodeVerifierEnc: rec.CodeVerifierEnc,
		ReturnTo:        rec.ReturnTo,
		ExpiresAt:       rec.ExpiresAt,
		CreatedAt:       rec.CreatedAt,
	}); err != nil {
		return fmt.Errorf("insert oidc transaction: %w", err)
	}
	return nil
}

func (r *SessionRepo) ConsumeOIDCTransaction(ctx context.Context, stateHash, bindingHash string, now time.Time) (authndomain.OIDCTransactionRecord, error) {
	q, err := inTx(ctx)
	if err != nil {
		return authndomain.OIDCTransactionRecord{}, err
	}
	row, err := q.ConsumeOIDCTransaction(ctx, db.ConsumeOIDCTransactionParams{
		StateHash:   stateHash,
		BindingHash: bindingHash,
		ConsumedAt:  pgtype.Timestamptz{Time: now, Valid: true},
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return authndomain.OIDCTransactionRecord{}, authndomain.ErrOIDCTransactionInvalid
		}
		return authndomain.OIDCTransactionRecord{}, fmt.Errorf("consume oidc transaction: %w", err)
	}
	var linkUID *uuid.UUID
	if row.LinkUserID.Valid {
		id := uuid.UUID(row.LinkUserID.Bytes)
		linkUID = &id
	}
	return authndomain.OIDCTransactionRecord{
		StateHash:       row.StateHash,
		BindingHash:     row.BindingHash,
		Intent:          row.Intent,
		LinkUserID:      linkUID,
		Nonce:           row.Nonce,
		CodeVerifierEnc: row.CodeVerifierEnc,
		ReturnTo:        row.ReturnTo,
		ExpiresAt:       row.ExpiresAt,
		CreatedAt:       row.CreatedAt,
	}, nil
}

func (r *SessionRepo) DeleteExpiredOIDCTransactions(ctx context.Context, now time.Time) (int64, error) {
	q, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	n, err := q.DeleteExpiredOIDCTransactions(ctx, now)
	if err != nil {
		return 0, fmt.Errorf("delete expired oidc transactions: %w", err)
	}
	return n, nil
}

func (r *SessionRepo) ConsumeLogoutJTI(ctx context.Context, jti, issuer string, expiresAt, now time.Time) (bool, error) {
	q, err := inTx(ctx)
	if err != nil {
		return false, err
	}
	affected, err := q.ConsumeLogoutJTI(ctx, db.ConsumeLogoutJTIParams{
		Jti:        jti,
		Issuer:     issuer,
		ExpiresAt:  expiresAt,
		ConsumedAt: now,
	})
	if err != nil {
		return false, fmt.Errorf("consume logout jti: %w", err)
	}
	return affected > 0, nil
}

func (r *SessionRepo) DeleteExpiredLogoutJTIs(ctx context.Context, now time.Time) (int64, error) {
	q, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	n, err := q.DeleteExpiredLogoutJTIs(ctx, now)
	if err != nil {
		return 0, fmt.Errorf("delete expired logout jtis: %w", err)
	}
	return n, nil
}
