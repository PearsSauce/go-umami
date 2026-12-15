package command

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	secdomain "umami-go/internal/iam/security/domain"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/database"
)

// Manage2FA 承载 TOTP 注册/启用/停用、独立恢复码核验及 Step-Up 一次性票据签发与原子消费（规范 §9.1）。
type Manage2FA struct {
	tx   database.TransactionManager
	repo secdomain.Repository
	totp secdomain.TOTPProvider
}

func NewManage2FA(
	tx database.TransactionManager,
	repo secdomain.Repository,
	totp secdomain.TOTPProvider,
) *Manage2FA {
	return &Manage2FA{tx: tx, repo: repo, totp: totp}
}

func (c *Manage2FA) HandleEnrollTOTP(ctx context.Context, userID uuid.UUID, accountName string) (secdomain.TOTPEnrollmentResult, error) {
	secret, err := c.totp.GenerateSecret()
	if err != nil {
		return secdomain.TOTPEnrollmentResult{}, err
	}
	ciphertext, err := c.totp.EncryptSecret(secret)
	if err != nil {
		return secdomain.TOTPEnrollmentResult{}, err
	}

	now := time.Now().UTC()
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		existing, fErr := c.repo.FindTOTPByUser(txCtx, userID)
		if fErr == nil && existing.Enabled {
			return secdomain.ErrTOTPAlreadyEnabled
		}
		if fErr != nil && !errors.Is(fErr, secdomain.ErrTOTPNotEnrolled) {
			return fErr
		}
		return c.repo.UpsertTOTPEnrollment(txCtx, userID, ciphertext, now)
	}); err != nil {
		return secdomain.TOTPEnrollmentResult{}, err
	}

	if accountName == "" {
		accountName = userID.String()
	}
	return secdomain.TOTPEnrollmentResult{
		Secret:     secret,
		OTPAuthURI: c.totp.BuildOTPAuthURI("Umami", accountName, secret),
		Issuer:     "Umami",
		Period:     30,
		Digits:     6,
	}, nil
}

func (c *Manage2FA) HandleEnableTOTP(ctx context.Context, userID uuid.UUID, rawCode string) (secdomain.TOTPEnableResult, error) {
	code, err := secdomain.ValidateTOTPCodeFormat(rawCode)
	if err != nil {
		return secdomain.TOTPEnableResult{}, err
	}
	plainCodes, hashes, err := secdomain.GenerateRecoveryCodes()
	if err != nil {
		return secdomain.TOTPEnableResult{}, err
	}

	now := time.Now().UTC()
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		rec, fErr := c.repo.FindTOTPByUser(txCtx, userID)
		if fErr != nil {
			return fErr
		}
		if rec.Enabled {
			return secdomain.ErrTOTPAlreadyEnabled
		}
		secret, dErr := c.totp.DecryptSecret(rec.SecretCiphertext)
		if dErr != nil {
			return dErr
		}
		step, ok := c.totp.VerifyCode(secret, code, now)
		if !ok {
			return secdomain.ErrSecondFactorFailed
		}
		if _, eErr := c.repo.EnableTOTP(txCtx, userID, now, step); eErr != nil {
			return eErr
		}
		return c.repo.ReplaceRecoveryCodes(txCtx, userID, hashes, now)
	}); err != nil {
		return secdomain.TOTPEnableResult{}, err
	}

	return secdomain.TOTPEnableResult{
		Enabled:       true,
		RecoveryCodes: plainCodes,
	}, nil
}

// HandleVerifyFactor 显式拆分 totp 与 recovery_code 两条独立核验路径，禁止混用校验（规范 §9.1）。
func (c *Manage2FA) HandleVerifyFactor(ctx context.Context, userID uuid.UUID, rawMethod, rawCode string) (string, error) {
	method, err := secdomain.ValidateStepUpMethod(rawMethod)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		return c.verifyFactorInTx(txCtx, userID, method, rawCode, now)
	}); err != nil {
		return "", err
	}
	return method, nil
}

// HandleIssueStepUp 核验实时第二因子后签发 5 分钟一次性场景票据；密码严禁作为再确认因子。
func (c *Manage2FA) HandleIssueStepUp(ctx context.Context, userID uuid.UUID, rawScene, rawMethod, rawCode string) (secdomain.StepUpTicket, error) {
	scene, err := secdomain.ValidateScene(rawScene)
	if err != nil {
		return secdomain.StepUpTicket{}, err
	}
	method, err := secdomain.ValidateStepUpMethod(rawMethod)
	if err != nil {
		return secdomain.StepUpTicket{}, err
	}
	rawTicket, tokenHash, err := secdomain.GenerateStepUpRawTicket()
	if err != nil {
		return secdomain.StepUpTicket{}, err
	}

	now := time.Now().UTC()
	expiresAt := now.Add(secdomain.StepUpTTL)
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		if vErr := c.verifyFactorInTx(txCtx, userID, method, rawCode, now); vErr != nil {
			return vErr
		}
		return c.repo.InsertStepUpTicket(txCtx, idgen.MustNewV7(), userID, scene, tokenHash, method, expiresAt, now)
	}); err != nil {
		return secdomain.StepUpTicket{}, err
	}

	return secdomain.StepUpTicket{
		Ticket:    rawTicket,
		Scene:     scene,
		Method:    method,
		ExpiresAt: expiresAt,
	}, nil
}

// HandleDisableTOTP 要求有效一次性 Step-Up 票据（场景 me.iam.security.write）并在同一事务内原子认领后关闭 2FA。
func (c *Manage2FA) HandleDisableTOTP(ctx context.Context, userID uuid.UUID, rawStepUpTicket string) error {
	if rawStepUpTicket == "" {
		return secdomain.ErrStepUpTicketInvalid
	}
	now := time.Now().UTC()
	tokenHash := secdomain.HashToken(rawStepUpTicket)
	return database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		rec, fErr := c.repo.FindTOTPByUser(txCtx, userID)
		if fErr != nil || !rec.Enabled {
			return secdomain.ErrTOTPNotEnabled
		}
		affected, cErr := c.repo.ConsumeStepUpTicket(txCtx, userID, "me.iam.security.write", tokenHash, now)
		if cErr != nil {
			return cErr
		}
		if affected == 0 {
			return secdomain.ErrStepUpTicketInvalid
		}
		if err := c.repo.DeleteRecoveryCodesByUser(txCtx, userID); err != nil {
			return err
		}
		return c.repo.DeleteTOTPByUser(txCtx, userID)
	})
}

func (c *Manage2FA) verifyFactorInTx(txCtx context.Context, userID uuid.UUID, method, rawCode string, now time.Time) error {
	rec, err := c.repo.FindTOTPByUser(txCtx, userID)
	if err != nil {
		if errors.Is(err, secdomain.ErrTOTPNotEnrolled) {
			return secdomain.ErrTOTPNotEnabled
		}
		return err
	}
	if !rec.Enabled {
		return secdomain.ErrTOTPNotEnabled
	}

	switch method {
	case secdomain.MethodTOTP:
		code, fErr := secdomain.ValidateTOTPCodeFormat(rawCode)
		if fErr != nil {
			return fErr
		}
		secret, dErr := c.totp.DecryptSecret(rec.SecretCiphertext)
		if dErr != nil {
			return dErr
		}
		step, ok := c.totp.VerifyCode(secret, code, now)
		if !ok {
			return secdomain.ErrSecondFactorFailed
		}
		// 严格要求时间步长单调推进，防止 30 秒窗口内重放同一 6 位验证码。
		affected, uErr := c.repo.UpdateTOTPLastStep(txCtx, userID, step)
		if uErr != nil {
			return uErr
		}
		if affected == 0 {
			return secdomain.ErrSecondFactorFailed
		}
		return nil

	case secdomain.MethodRecoveryCode:
		normalized, nErr := secdomain.NormalizeRecoveryCode(rawCode)
		if nErr != nil {
			return nErr
		}
		affected, cErr := c.repo.ConsumeRecoveryCode(txCtx, userID, secdomain.HashToken(normalized), now)
		if cErr != nil {
			return cErr
		}
		if affected == 0 {
			return secdomain.ErrSecondFactorFailed
		}
		return nil

	default:
		return secdomain.ErrUnsupportedStepUpMethod
	}
}
