package command

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	authndomain "umami-go/internal/iam/authn/domain"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/database"
)

const (
	accessTokenTTL     = 15 * time.Minute
	refreshSessionTTL  = 7 * 24 * time.Hour
	maxLoginPassLen    = 128
	defaultClientID    = "console"
	maxAuditUserAgentL = 256
)

var errCredentialMismatch = errors.New("authn: internal credential mismatch")

// LoginInput 定义口令登录写用例入参。
type LoginInput struct {
	Username  string
	Password  string
	ClientID  string
	MaskedIP  string
	UserAgent string
	Now       time.Time
}

// LoginOutput 为登录成功返回的访问令牌、续签令牌与会话号。
type LoginOutput struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	SessionNo    string    `json:"session_no"`
	PrincipalID  uuid.UUID `json:"principal_id"`
	Username     string    `json:"username"`
	Role         string    `json:"role"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// Login 实现统一事务登录用例：
// 1. 所有早退分支（不存在、停用、未设密、口令长度越界）均执行 BurnPasswordCycle 防耗时枚举；
// 2. 验证失败以内部信号跳出并回滚主事务，失败记账在主事务外另开短事务写入（通则 §3.5、§3.9）。
type Login struct {
	txMgr    database.TransactionManager
	users    authndomain.UserCredentialReader
	sessions authndomain.SessionRepository
	audits   authndomain.AuthAuditRepository
	hasher   authndomain.PasswordHasher
	signer   authndomain.TokenSigner
}

func NewLogin(
	txMgr database.TransactionManager,
	users authndomain.UserCredentialReader,
	sessions authndomain.SessionRepository,
	audits authndomain.AuthAuditRepository,
	hasher authndomain.PasswordHasher,
	signer authndomain.TokenSigner,
) *Login {
	return &Login{
		txMgr:    txMgr,
		users:    users,
		sessions: sessions,
		audits:   audits,
		hasher:   hasher,
		signer:   signer,
	}
}

func (uc *Login) Handle(ctx context.Context, in LoginInput) (LoginOutput, error) {
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	clientID := strings.TrimSpace(in.ClientID)
	if clientID == "" {
		clientID = defaultClientID
	}
	username := strings.TrimSpace(in.Username)
	idHash := hashIdentifier(username)

	var (
		out         LoginOutput
		auditUID    *uuid.UUID
		failReason  string
		shouldAudit bool
	)

	err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		if username == "" || in.Password == "" || len(in.Password) > maxLoginPassLen {
			uc.hasher.BurnPasswordCycle()
			failReason = "invalid_input"
			shouldAudit = true
			return errCredentialMismatch
		}

		cred, findErr := uc.users.FindCredentialByUsername(txCtx, username)
		if findErr != nil {
			if errors.Is(findErr, authndomain.ErrUserNotFound) {
				uc.hasher.BurnPasswordCycle()
				failReason = "user_not_found"
				shouldAudit = true
				return errCredentialMismatch
			}
			return fmt.Errorf("load user credential: %w", findErr)
		}
		uid := cred.UserID
		auditUID = &uid

		if cred.Disabled {
			uc.hasher.BurnPasswordCycle()
			failReason = "account_disabled"
			shouldAudit = true
			return errCredentialMismatch
		}
		if strings.TrimSpace(cred.PasswordHash) == "" {
			uc.hasher.BurnPasswordCycle()
			failReason = "password_unset"
			shouldAudit = true
			return errCredentialMismatch
		}

		ok, verifyErr := uc.hasher.Verify(in.Password, cred.PasswordHash)
		if verifyErr != nil {
			return fmt.Errorf("verify password hash: %w", verifyErr)
		}
		if !ok {
			failReason = "password_mismatch"
			shouldAudit = true
			return errCredentialMismatch
		}

		sessionNo, genErr := generateSessionNo()
		if genErr != nil {
			return genErr
		}
		refreshPlain, refreshHash, genErr := uc.signer.GenerateRefreshToken()
		if genErr != nil {
			return genErr
		}

		accessExp := now.Add(accessTokenTTL)
		accessToken, signErr := uc.signer.SignAccessToken(authndomain.TokenClaims{
			SessionNo:   sessionNo,
			PrincipalID: cred.UserID,
			ClientID:    clientID,
			Role:        cred.Role,
			IssuedAt:    now.Unix(),
			ExpiresAt:   accessExp.Unix(),
		})
		if signErr != nil {
			return fmt.Errorf("sign access token: %w", signErr)
		}

		if err := uc.sessions.CreateSession(txCtx, authndomain.SessionRecord{
			SessionNo:   sessionNo,
			PrincipalID: cred.UserID,
			ClientID:    clientID,
			RefreshHash: refreshHash,
			ExpiresAt:   now.Add(refreshSessionTTL),
			Now:         now,
		}); err != nil {
			return fmt.Errorf("create session: %w", err)
		}

		out = LoginOutput{
			AccessToken:  accessToken,
			RefreshToken: refreshPlain,
			SessionNo:    sessionNo,
			PrincipalID:  cred.UserID,
			Username:     cred.Username,
			Role:         cred.Role,
			ExpiresAt:    accessExp,
		}
		return nil
	})

	if errors.Is(err, errCredentialMismatch) {
		if shouldAudit {
			uc.recordAuditOutsideTx(ctx, authndomain.AuthAuditRecord{
				ID:             idgen.MustNewV7(),
				PrincipalID:    auditUID,
				IdentifierHash: idHash,
				Action:         "login",
				Outcome:        "failed",
				Reason:         failReason,
				MaskedIP:       in.MaskedIP,
				UserAgent:      truncateUA(in.UserAgent),
				CreatedAt:      now,
			})
		}
		return LoginOutput{}, authndomain.ErrInvalidCredentials
	}
	if err != nil {
		return LoginOutput{}, err
	}

	uc.recordAuditOutsideTx(ctx, authndomain.AuthAuditRecord{
		ID:             idgen.MustNewV7(),
		PrincipalID:    auditUID,
		IdentifierHash: idHash,
		Action:         "login",
		Outcome:        "success",
		Reason:         "",
		MaskedIP:       in.MaskedIP,
		UserAgent:      truncateUA(in.UserAgent),
		CreatedAt:      now,
	})
	return out, nil
}

func (uc *Login) recordAuditOutsideTx(ctx context.Context, rec authndomain.AuthAuditRecord) {
	if uc.audits == nil {
		return
	}
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		return uc.audits.RecordAttempt(txCtx, rec)
	}); err != nil {
		// 记账失败不得静默吞错（规范 §4.9、§9.7）。
		slog.Error("record auth audit failed", "action", rec.Action, "outcome", rec.Outcome, "error", err)
	}
}

func generateSessionNo() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate session_no: %w", err)
	}
	return "sid_" + hex.EncodeToString(buf), nil
}

func hashIdentifier(raw string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(raw))))
	return hex.EncodeToString(sum[:16])
}

func truncateUA(ua string) string {
	if len(ua) <= maxAuditUserAgentL {
		return ua
	}
	return ua[:maxAuditUserAgentL]
}
