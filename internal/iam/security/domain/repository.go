package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// TOTPProvider 抽象 RFC 6238 TOTP 生成/核验与 AES-256-GCM 密钥字段加密，使领域与用例层不直接耦合加密细节。
type TOTPProvider interface {
	GenerateSecret() (string, error)
	BuildOTPAuthURI(issuer, account, secret string) string
	EncryptSecret(plain string) ([]byte, error)
	DecryptSecret(ciphertext []byte) (string, error)
	VerifyCode(secret, code string, now time.Time) (int64, bool)
}

// Repository 定义 iam.security 持久化契约；所有实现方法首行必须调用 inTx(ctx)。
type Repository interface {
	UpsertTOTPEnrollment(ctx context.Context, userID uuid.UUID, secretCiphertext []byte, enrolledAt time.Time) error
	FindTOTPByUser(ctx context.Context, userID uuid.UUID) (TOTPRecord, error)
	EnableTOTP(ctx context.Context, userID uuid.UUID, verifiedAt time.Time, lastStep int64) (int64, error)
	UpdateTOTPLastStep(ctx context.Context, userID uuid.UUID, step int64) (int64, error)
	DeleteTOTPByUser(ctx context.Context, userID uuid.UUID) error
	ReplaceRecoveryCodes(ctx context.Context, userID uuid.UUID, hashes []string, createdAt time.Time) error
	DeleteRecoveryCodesByUser(ctx context.Context, userID uuid.UUID) error
	CountUnusedRecoveryCodes(ctx context.Context, userID uuid.UUID) (int64, error)
	ConsumeRecoveryCode(ctx context.Context, userID uuid.UUID, codeHash string, usedAt time.Time) (int64, error)
	InsertStepUpTicket(ctx context.Context, id, userID uuid.UUID, scene, tokenHash, method string, expiresAt, createdAt time.Time) error
	ConsumeStepUpTicket(ctx context.Context, userID uuid.UUID, scene, tokenHash string, now time.Time) (int64, error)
}

// SecurityPurger 定义保留期 GC 按批次清理过期或已消费 Step-Up 二次确认票据的事务内仓储契约。
type SecurityPurger interface {
	PurgeExpiredStepUpTicketsBatch(ctx context.Context, cutoff time.Time, batchLimit int32) (int64, error)
	CountExpiredStepUpTickets(ctx context.Context, cutoff time.Time) (int64, error)
}
