package command

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	authndomain "umami-go/internal/iam/authn/domain"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/database"
)

var registerUsernamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._@-]{2,63}$`)

// RegisterInput 定义公开自助注册入参。
type RegisterInput struct {
	Username string
	Password string
	ClientID string
	Now      time.Time
}

// Register 实现受 platform.settings.allow_public_registration 控制的自助注册用例。
type Register struct {
	txMgr    database.TransactionManager
	policy   authndomain.RegistrationPolicyReader
	users    authndomain.UserRegistrar
	sessions authndomain.SessionRepository
	hasher   authndomain.PasswordHasher
	signer   authndomain.TokenSigner
}

func NewRegister(
	txMgr database.TransactionManager,
	policy authndomain.RegistrationPolicyReader,
	users authndomain.UserRegistrar,
	sessions authndomain.SessionRepository,
	hasher authndomain.PasswordHasher,
	signer authndomain.TokenSigner,
) *Register {
	return &Register{
		txMgr:    txMgr,
		policy:   policy,
		users:    users,
		sessions: sessions,
		hasher:   hasher,
		signer:   signer,
	}
}

func (uc *Register) Handle(ctx context.Context, in RegisterInput) (LoginOutput, error) {
	if uc.policy == nil || !uc.policy.AllowPublicRegistration() {
		return LoginOutput{}, authndomain.ErrRegistrationDisabled
	}

	username := strings.TrimSpace(in.Username)
	if !registerUsernamePattern.MatchString(username) {
		return LoginOutput{}, authndomain.ErrInvalidUsername
	}
	if len(in.Password) < 8 || len(in.Password) > maxLoginPassLen {
		return LoginOutput{}, authndomain.ErrInvalidPassword
	}

	// Argon2id 散列在事务外完成，避免长耗时计算占用数据库连接。
	hash, err := uc.hasher.Hash(in.Password)
	if err != nil {
		return LoginOutput{}, fmt.Errorf("hash password: %w", err)
	}

	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	clientID := strings.TrimSpace(in.ClientID)
	if clientID == "" {
		clientID = defaultClientID
	}

	userID, err := idgen.NewV7()
	if err != nil {
		return LoginOutput{}, fmt.Errorf("generate user uuid v7: %w", err)
	}
	var out LoginOutput
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		if err := uc.users.CreateStandardUser(txCtx, userID, username, hash, now); err != nil {
			return err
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
			PrincipalID: userID,
			ClientID:    clientID,
			Role:        "user",
			IssuedAt:    now.Unix(),
			ExpiresAt:   accessExp.Unix(),
		})
		if signErr != nil {
			return fmt.Errorf("sign access token: %w", signErr)
		}
		if err := uc.sessions.CreateSession(txCtx, authndomain.SessionRecord{
			SessionNo:   sessionNo,
			PrincipalID: userID,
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
			PrincipalID:  userID,
			Username:     username,
			Role:         "user",
			ExpiresAt:    accessExp,
		}
		return nil
	}); err != nil {
		return LoginOutput{}, err
	}
	return out, nil
}
