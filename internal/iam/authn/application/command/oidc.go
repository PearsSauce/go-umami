package command

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	authndomain "umami-go/internal/iam/authn/domain"
	"umami-go/internal/iam/authn/infrastructure/oidc"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/database"
)

const (
	oidcTransactionTTL = 10 * time.Minute
	minLogoutJTITTL    = 5 * time.Minute
)

// OIDCAuthConfig 描述 OIDC 登录与自动建号的应用层业务策略。
type OIDCAuthConfig struct {
	DemoMode          bool
	LocalLoginEnabled bool
	AutoProvision     bool
	AdminEmails       []string
	AdminSubjects     []string
}

// OIDCProviderInfo 为登录页与设置页读取的公开提供方配置摘要（不含密钥）。
type OIDCProviderInfo struct {
	Enabled       bool   `json:"enabled"`
	Provider      string `json:"provider"`
	DisplayName   string `json:"display_name"`
	Issuer        string `json:"issuer,omitempty"`
	StartURL      string `json:"start_url,omitempty"`
	AutoProvision bool   `json:"auto_provision"`
}

// AuthProvidersView 返回当前实例开放的认证方式与运行模式标识。
type AuthProvidersView struct {
	DemoMode                  bool             `json:"demo_mode"`
	LocalLoginEnabled         bool             `json:"local_login_enabled"`
	PublicRegistrationEnabled bool             `json:"public_registration_enabled"`
	OIDC                      OIDCProviderInfo `json:"oidc"`
}

// OIDCStartOutput 为启动授权流返回的跳转地址与浏览器绑定令牌。
type OIDCStartOutput struct {
	AuthorizeURL string
	BindingToken string
}

// OIDCCallbackInput 为 OIDC 回调入参。
type OIDCCallbackInput struct {
	Code         string
	State        string
	UpstreamErr  string
	BindingToken string
	RedirectURI  string
	ClientID     string
	MaskedIP     string
	UserAgent    string
	Now          time.Time
}

// OIDCCallbackOutput 表示回调处理后的意图（登录签发或账号绑定）与安全回跳路径。
type OIDCCallbackOutput struct {
	Intent   string
	ReturnTo string
	Session  LoginOutput
}

// OIDCAuth 承载 TqqSSO OIDC 授权发起、回调换票/建号/绑定与 Back-Channel Logout 1.0 用例。
// 事务边界硬约束：所有出站 HTTP（Discovery、JWKS、/token）与审计落库均在主库事务之外执行（规范 §4.4）。
type OIDCAuth struct {
	txMgr         database.TransactionManager
	oidcRepo      authndomain.OIDCRepository
	audits        authndomain.AuthAuditRepository
	provisioner   authndomain.OIDCUserProvisioner
	signer        authndomain.TokenSigner
	regPolicy     authndomain.RegistrationPolicyReader
	oidcPolicy    authndomain.OIDCPolicyReader
	client        *oidc.Client
	cipher        *oidc.FieldCipher
	demoMode      bool
	localLoginOn  bool
	autoProvision bool
	adminEmails   map[string]struct{}
	adminSubjects map[string]struct{}
}

func NewOIDCAuth(
	txMgr database.TransactionManager,
	oidcRepo authndomain.OIDCRepository,
	audits authndomain.AuthAuditRepository,
	provisioner authndomain.OIDCUserProvisioner,
	signer authndomain.TokenSigner,
	regPolicy authndomain.RegistrationPolicyReader,
	client *oidc.Client,
	cipher *oidc.FieldCipher,
	cfg OIDCAuthConfig,
) *OIDCAuth {
	emailSet := make(map[string]struct{}, len(cfg.AdminEmails))
	for _, e := range cfg.AdminEmails {
		if norm := strings.ToLower(strings.TrimSpace(e)); norm != "" {
			emailSet[norm] = struct{}{}
		}
	}
	subSet := make(map[string]struct{}, len(cfg.AdminSubjects))
	for _, s := range cfg.AdminSubjects {
		if norm := strings.TrimSpace(s); norm != "" {
			subSet[norm] = struct{}{}
		}
	}
	localLogin := cfg.LocalLoginEnabled
	if client == nil || !client.Enabled() {
		localLogin = true
	}
	return &OIDCAuth{
		txMgr:         txMgr,
		oidcRepo:      oidcRepo,
		audits:        audits,
		provisioner:   provisioner,
		signer:        signer,
		regPolicy:     regPolicy,
		client:        client,
		cipher:        cipher,
		demoMode:      cfg.DemoMode,
		localLoginOn:  localLogin,
		autoProvision: cfg.AutoProvision,
		adminEmails:   emailSet,
		adminSubjects: subSet,
	}
}

// WithOIDCPolicy 挂载运行期动态 OIDC 自动建号与默认角色策略源。
func (uc *OIDCAuth) WithOIDCPolicy(policy authndomain.OIDCPolicyReader) *OIDCAuth {
	uc.oidcPolicy = policy
	return uc
}

func (uc *OIDCAuth) effectiveAutoProvision() bool {
	if !uc.autoProvision {
		return false
	}
	if uc.oidcPolicy != nil {
		return uc.oidcPolicy.OIDCAutoProvision()
	}
	return true
}

func (uc *OIDCAuth) effectiveDefaultRole() string {
	if uc.oidcPolicy != nil {
		if r := strings.TrimSpace(uc.oidcPolicy.OIDCDefaultRole()); r == "user" || r == "view-only" {
			return r
		}
	}
	return "user"
}

func (uc *OIDCAuth) LocalLoginEnabled() bool {
	if uc == nil {
		return true
	}
	return uc.localLoginOn
}

func (uc *OIDCAuth) Enabled() bool {
	return uc != nil && uc.client != nil && uc.client.Enabled()
}

func (uc *OIDCAuth) ConfiguredRedirectURI() string {
	if uc == nil || uc.client == nil {
		return ""
	}
	return uc.client.ConfiguredRedirectURI()
}

func (uc *OIDCAuth) Providers() AuthProvidersView {
	regEnabled := uc.localLoginOn && uc.regPolicy != nil && uc.regPolicy.AllowPublicRegistration()
	info := OIDCProviderInfo{
		Enabled:       false,
		Provider:      authndomain.OIDCProviderTqqSSO,
		DisplayName:   "青桔通行证",
		AutoProvision: uc.effectiveAutoProvision(),
	}
	if uc.Enabled() {
		info.Enabled = true
		info.DisplayName = uc.client.DisplayName()
		info.Issuer = uc.client.Issuer()
		info.StartURL = "/v1/iam/authn/me/oidc/start"
	}
	return AuthProvidersView{
		DemoMode:                  uc.demoMode,
		LocalLoginEnabled:         uc.localLoginOn,
		PublicRegistrationEnabled: regEnabled,
		OIDC:                      info,
	}
}

func (uc *OIDCAuth) StartLogin(ctx context.Context, redirectURI, returnTo, existingBinding string, now time.Time) (OIDCStartOutput, error) {
	return uc.startFlow(ctx, authndomain.OIDCIntentLogin, nil, redirectURI, returnTo, existingBinding, now)
}

func (uc *OIDCAuth) StartLink(ctx context.Context, userID uuid.UUID, redirectURI, returnTo, existingBinding string, now time.Time) (OIDCStartOutput, error) {
	uid := userID
	return uc.startFlow(ctx, authndomain.OIDCIntentLink, &uid, redirectURI, returnTo, existingBinding, now)
}

func (uc *OIDCAuth) startFlow(
	ctx context.Context,
	intent string,
	linkUserID *uuid.UUID,
	redirectURI, returnTo, existingBinding string,
	now time.Time,
) (OIDCStartOutput, error) {
	if !uc.Enabled() {
		return OIDCStartOutput{}, authndomain.ErrOIDCDisabled
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	state, err := oidc.GenerateRandomURLSafe(32)
	if err != nil {
		return OIDCStartOutput{}, err
	}
	nonce, err := oidc.GenerateRandomURLSafe(32)
	if err != nil {
		return OIDCStartOutput{}, err
	}
	verifier, err := oidc.GenerateRandomURLSafe(48)
	if err != nil {
		return OIDCStartOutput{}, err
	}
	binding := strings.TrimSpace(existingBinding)
	if binding == "" {
		binding, err = oidc.GenerateRandomURLSafe(32)
		if err != nil {
			return OIDCStartOutput{}, err
		}
	}
	verifierEnc, err := uc.cipher.Encrypt(verifier)
	if err != nil {
		return OIDCStartOutput{}, fmt.Errorf("encrypt pkce verifier: %w", err)
	}

	// 先在事务外完成上游 Discovery 并构造授权地址，确保不因外部网络延迟占住数据库连接。
	challenge := oidc.ComputePKCES256Challenge(verifier)
	authorizeURL, err := uc.client.BuildAuthorizeURL(ctx, redirectURI, state, nonce, challenge)
	if err != nil {
		return OIDCStartOutput{}, fmt.Errorf("%w: %w", authndomain.ErrOIDCProviderError, err)
	}

	rec := authndomain.OIDCTransactionRecord{
		StateHash:       hashSHA256Hex(state),
		BindingHash:     hashSHA256Hex(binding),
		Intent:          intent,
		LinkUserID:      linkUserID,
		Nonce:           nonce,
		CodeVerifierEnc: verifierEnc,
		ReturnTo:        SanitizeReturnTo(returnTo),
		ExpiresAt:       now.Add(oidcTransactionTTL),
		CreatedAt:       now,
	}
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		_, _ = uc.oidcRepo.DeleteExpiredOIDCTransactions(txCtx, now)
		return uc.oidcRepo.InsertOIDCTransaction(txCtx, rec)
	}); err != nil {
		return OIDCStartOutput{}, fmt.Errorf("persist oidc transaction: %w", err)
	}

	return OIDCStartOutput{
		AuthorizeURL: authorizeURL,
		BindingToken: binding,
	}, nil
}

// HandleCallback 处理 OIDC 回调：原子消费 state 事务 → 事务外换票与验签 → 事务内建号/绑定与建会话 → 事务外审计。
func (uc *OIDCAuth) HandleCallback(ctx context.Context, in OIDCCallbackInput) (OIDCCallbackOutput, error) {
	if !uc.Enabled() {
		return OIDCCallbackOutput{}, authndomain.ErrOIDCDisabled
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	clientID := strings.TrimSpace(in.ClientID)
	if clientID == "" {
		clientID = defaultClientID
	}

	state := strings.TrimSpace(in.State)
	binding := strings.TrimSpace(in.BindingToken)
	if state == "" || binding == "" {
		return OIDCCallbackOutput{Intent: authndomain.OIDCIntentLogin, ReturnTo: "/"}, authndomain.ErrOIDCTransactionInvalid
	}

	var txRec authndomain.OIDCTransactionRecord
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		var err error
		txRec, err = uc.oidcRepo.ConsumeOIDCTransaction(txCtx, hashSHA256Hex(state), hashSHA256Hex(binding), now)
		return err
	}); err != nil {
		uc.recordAuditOutsideTx(ctx, authndomain.AuthAuditRecord{
			ID:             idgen.MustNewV7(),
			IdentifierHash: hashIdentifier(state),
			Action:         "oidc_login",
			Outcome:        "failed",
			Reason:         "invalid_transaction",
			MaskedIP:       in.MaskedIP,
			UserAgent:      truncateUA(in.UserAgent),
			CreatedAt:      now,
		})
		return OIDCCallbackOutput{Intent: authndomain.OIDCIntentLogin, ReturnTo: "/"}, err
	}

	baseOut := OIDCCallbackOutput{
		Intent:   txRec.Intent,
		ReturnTo: SanitizeReturnTo(txRec.ReturnTo),
	}
	auditAction := "oidc_login"
	if txRec.Intent == authndomain.OIDCIntentLink {
		auditAction = "oidc_link"
	}

	if strings.TrimSpace(in.UpstreamErr) != "" || strings.TrimSpace(in.Code) == "" {
		uc.recordAuditOutsideTx(ctx, authndomain.AuthAuditRecord{
			ID:             idgen.MustNewV7(),
			PrincipalID:    txRec.LinkUserID,
			IdentifierHash: hashIdentifier(state),
			Action:         auditAction,
			Outcome:        "failed",
			Reason:         "upstream_rejected",
			MaskedIP:       in.MaskedIP,
			UserAgent:      truncateUA(in.UserAgent),
			CreatedAt:      now,
		})
		return baseOut, authndomain.ErrOIDCProviderError
	}

	codeVerifier, err := uc.cipher.Decrypt(txRec.CodeVerifierEnc)
	if err != nil {
		return baseOut, fmt.Errorf("decrypt pkce verifier: %w", err)
	}

	// 换票与 ID Token 验签严格在数据库事务外执行（规范 §4.4）。
	tokResp, err := uc.client.ExchangeCode(ctx, strings.TrimSpace(in.Code), codeVerifier, in.RedirectURI)
	if err != nil {
		uc.recordAuditOutsideTx(ctx, authndomain.AuthAuditRecord{
			ID:             idgen.MustNewV7(),
			PrincipalID:    txRec.LinkUserID,
			IdentifierHash: hashIdentifier(state),
			Action:         auditAction,
			Outcome:        "failed",
			Reason:         "token_exchange_failed",
			MaskedIP:       in.MaskedIP,
			UserAgent:      truncateUA(in.UserAgent),
			CreatedAt:      now,
		})
		return baseOut, fmt.Errorf("%w: %w", authndomain.ErrOIDCProviderError, err)
	}

	claims, err := uc.client.VerifyIDToken(ctx, tokResp.IDToken, txRec.Nonce)
	if err != nil {
		uc.recordAuditOutsideTx(ctx, authndomain.AuthAuditRecord{
			ID:             idgen.MustNewV7(),
			PrincipalID:    txRec.LinkUserID,
			IdentifierHash: hashIdentifier(state),
			Action:         auditAction,
			Outcome:        "failed",
			Reason:         "id_token_invalid",
			MaskedIP:       in.MaskedIP,
			UserAgent:      truncateUA(in.UserAgent),
			CreatedAt:      now,
		})
		return baseOut, fmt.Errorf("%w: %w", authndomain.ErrOIDCProviderError, err)
	}

	// 当 id_token 省略昵称、头像或邮箱且存在 access_token 时，在事务外兜底拉取 userinfo 并核对 sub 一致性。
	if strings.TrimSpace(tokResp.AccessToken) != "" &&
		(claims.Name == "" || claims.Picture == "" || claims.Email == "") {
		uiCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		if info, uiErr := uc.client.FetchUserInfo(uiCtx, tokResp.AccessToken); uiErr == nil &&
			(info.Subject == "" || info.Subject == claims.Subject) {
			if claims.Name == "" && info.Name != "" {
				claims.Name = info.Name
			}
			if claims.PreferredUsername == "" && info.PreferredUsername != "" {
				claims.PreferredUsername = info.PreferredUsername
			}
			if claims.Picture == "" && info.Picture != "" {
				claims.Picture = info.Picture
			}
			if claims.Email == "" && info.Email != "" {
				claims.Email = info.Email
				claims.EmailVerified = info.EmailVerified
			}
		}
		cancel()
	}

	displayName := claims.Name
	if displayName == "" {
		displayName = claims.PreferredUsername
	}
	profile := authndomain.OIDCExternalProfile{
		Provider:          authndomain.OIDCProviderTqqSSO,
		Issuer:            claims.Issuer,
		Subject:           claims.Subject,
		Email:             claims.Email,
		EmailVerified:     claims.EmailVerified,
		DisplayName:       displayName,
		PreferredUsername: claims.PreferredUsername,
		AvatarURL:         claims.Picture,
	}

	if txRec.Intent == authndomain.OIDCIntentLink {
		if txRec.LinkUserID == nil {
			return baseOut, authndomain.ErrOIDCTransactionInvalid
		}
		if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
			return uc.provisioner.LinkOIDCIdentity(txCtx, *txRec.LinkUserID, profile, now)
		}); err != nil {
			reason := "link_failed"
			if errors.Is(err, authndomain.ErrOIDCIdentityConflict) {
				reason = "identity_conflict"
			}
			uc.recordAuditOutsideTx(ctx, authndomain.AuthAuditRecord{
				ID:             idgen.MustNewV7(),
				PrincipalID:    txRec.LinkUserID,
				IdentifierHash: hashIdentifier(claims.Issuer + "|" + claims.Subject),
				Action:         "oidc_link",
				Outcome:        "failed",
				Reason:         reason,
				MaskedIP:       in.MaskedIP,
				UserAgent:      truncateUA(in.UserAgent),
				CreatedAt:      now,
			})
			return baseOut, err
		}
		uc.recordAuditOutsideTx(ctx, authndomain.AuthAuditRecord{
			ID:             idgen.MustNewV7(),
			PrincipalID:    txRec.LinkUserID,
			IdentifierHash: hashIdentifier(claims.Issuer + "|" + claims.Subject),
			Action:         "oidc_link",
			Outcome:        "success",
			MaskedIP:       in.MaskedIP,
			UserAgent:      truncateUA(in.UserAgent),
			CreatedAt:      now,
		})
		return baseOut, nil
	}

	// 登录流：加密保存上游 refresh_token，随后在单条数据库事务内建号/同步并签发本地会话。
	extRefreshEnc := ""
	if strings.TrimSpace(tokResp.RefreshToken) != "" {
		extRefreshEnc, err = uc.cipher.Encrypt(strings.TrimSpace(tokResp.RefreshToken))
		if err != nil {
			return baseOut, fmt.Errorf("encrypt external refresh token: %w", err)
		}
	}
	promoteToAdmin := uc.shouldPromoteAdmin(claims)

	provisionPolicy := authndomain.OIDCProvisionPolicy{
		AllowAutoProvision: uc.effectiveAutoProvision(),
		DefaultRole:        uc.effectiveDefaultRole(),
		PromoteToAdmin:     promoteToAdmin,
	}

	var (
		sessionOut LoginOutput
		auditUID   *uuid.UUID
	)
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		prov, pErr := uc.provisioner.ResolveOrProvisionOIDCUser(txCtx, profile, provisionPolicy, now)
		if pErr != nil {
			return pErr
		}
		uid := prov.UserID
		auditUID = &uid
		if prov.Disabled {
			return authndomain.ErrOIDCUserDisabled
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
			PrincipalID: prov.UserID,
			ClientID:    clientID,
			Role:        prov.Role,
			IssuedAt:    now.Unix(),
			ExpiresAt:   accessExp.Unix(),
		})
		if signErr != nil {
			return fmt.Errorf("sign access token: %w", signErr)
		}

		if err := uc.oidcRepo.CreateOIDCSession(txCtx, authndomain.OIDCSessionRecord{
			SessionNo:          sessionNo,
			PrincipalID:        prov.UserID,
			ClientID:           clientID,
			RefreshHash:        refreshHash,
			ExpiresAt:          now.Add(refreshSessionTTL),
			Now:                now,
			ExternalProvider:   authndomain.OIDCProviderTqqSSO,
			ExternalIssuer:     claims.Issuer,
			ExternalSubject:    claims.Subject,
			ExternalSID:        claims.SID,
			ExternalRefreshEnc: extRefreshEnc,
		}); err != nil {
			return fmt.Errorf("create oidc session: %w", err)
		}

		sessionOut = LoginOutput{
			AccessToken:  accessToken,
			RefreshToken: refreshPlain,
			SessionNo:    sessionNo,
			PrincipalID:  prov.UserID,
			Username:     prov.Username,
			Role:         prov.Role,
			ExpiresAt:    accessExp,
		}
		return nil
	}); err != nil {
		reason := "provision_failed"
		switch {
		case errors.Is(err, authndomain.ErrOIDCAutoProvisionOff):
			reason = "auto_provision_disabled"
		case errors.Is(err, authndomain.ErrOIDCUserDisabled):
			reason = "account_disabled"
		}
		uc.recordAuditOutsideTx(ctx, authndomain.AuthAuditRecord{
			ID:             idgen.MustNewV7(),
			PrincipalID:    auditUID,
			IdentifierHash: hashIdentifier(claims.Issuer + "|" + claims.Subject),
			Action:         "oidc_login",
			Outcome:        "failed",
			Reason:         reason,
			MaskedIP:       in.MaskedIP,
			UserAgent:      truncateUA(in.UserAgent),
			CreatedAt:      now,
		})
		return baseOut, err
	}

	uc.recordAuditOutsideTx(ctx, authndomain.AuthAuditRecord{
		ID:             idgen.MustNewV7(),
		PrincipalID:    auditUID,
		IdentifierHash: hashIdentifier(claims.Issuer + "|" + claims.Subject),
		Action:         "oidc_login",
		Outcome:        "success",
		MaskedIP:       in.MaskedIP,
		UserAgent:      truncateUA(in.UserAgent),
		CreatedAt:      now,
	})
	baseOut.Session = sessionOut
	return baseOut, nil
}

// HandleBackchannelLogout 执行 OIDC Back-Channel Logout 1.0 全套验证与本地会话即时吊销。
func (uc *OIDCAuth) HandleBackchannelLogout(ctx context.Context, rawLogoutToken, maskedIP, userAgent string, now time.Time) (int64, error) {
	if !uc.Enabled() {
		return 0, authndomain.ErrOIDCDisabled
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	rawLogoutToken = strings.TrimSpace(rawLogoutToken)
	if rawLogoutToken == "" {
		return 0, authndomain.ErrInvalidToken
	}

	// 六项校验中的前五项（含 JWKS ES256 验签与禁止 nonce）在事务外执行。
	claims, err := uc.client.VerifyLogoutToken(ctx, rawLogoutToken)
	if err != nil {
		uc.recordAuditOutsideTx(ctx, authndomain.AuthAuditRecord{
			ID:             idgen.MustNewV7(),
			IdentifierHash: hashIdentifier("backchannel_invalid"),
			Action:         "oidc_backchannel_logout",
			Outcome:        "failed",
			Reason:         "invalid_logout_token",
			MaskedIP:       maskedIP,
			UserAgent:      truncateUA(userAgent),
			CreatedAt:      now,
		})
		return 0, authndomain.ErrInvalidToken
	}

	jtiExpireAt := claims.ExpiresAt
	if jtiExpireAt.Before(now.Add(minLogoutJTITTL)) {
		jtiExpireAt = now.Add(minLogoutJTITTL)
	}

	var (
		replayed bool
		revoked  int64
	)
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		_, _ = uc.oidcRepo.DeleteExpiredLogoutJTIs(txCtx, now)
		inserted, err := uc.oidcRepo.ConsumeLogoutJTI(txCtx, claims.JTI, claims.Issuer, jtiExpireAt, now)
		if err != nil {
			return err
		}
		if !inserted {
			replayed = true
			return nil
		}
		switch {
		case claims.Subject != "" && claims.SID != "":
			revoked, err = uc.oidcRepo.RevokeSessionsByExternalSID(txCtx, claims.Issuer, claims.Subject, claims.SID, now)
		case claims.SID != "":
			revoked, err = uc.oidcRepo.RevokeSessionsByExternalSIDOnly(txCtx, claims.Issuer, claims.SID, now)
		default:
			revoked, err = uc.oidcRepo.RevokeSessionsByExternalSubject(txCtx, claims.Issuer, claims.Subject, now)
		}
		return err
	}); err != nil {
		return 0, err
	}

	reason := "sessions_revoked"
	if replayed {
		reason = "jti_replayed_idempotent"
	}
	uc.recordAuditOutsideTx(ctx, authndomain.AuthAuditRecord{
		ID:             idgen.MustNewV7(),
		IdentifierHash: hashIdentifier(claims.Issuer + "|" + claims.Subject + "|" + claims.SID),
		Action:         "oidc_backchannel_logout",
		Outcome:        "revoked",
		Reason:         reason,
		MaskedIP:       maskedIP,
		UserAgent:      truncateUA(userAgent),
		CreatedAt:      now,
	})
	return revoked, nil
}

// shouldPromoteAdmin 按严格白名单判定是否授予或提升管理员角色：
// 按邮箱匹配时强制要求 id_token 中 email_verified == true，杜绝未验证邮箱冒领管理员权限。
func (uc *OIDCAuth) shouldPromoteAdmin(claims oidc.IDTokenClaims) bool {
	if _, ok := uc.adminSubjects[claims.Subject]; ok {
		return true
	}
	if claims.EmailVerified && claims.Email != "" {
		if _, ok := uc.adminEmails[strings.ToLower(claims.Email)]; ok {
			return true
		}
	}
	return false
}

func (uc *OIDCAuth) recordAuditOutsideTx(ctx context.Context, rec authndomain.AuthAuditRecord) {
	if uc.audits == nil {
		return
	}
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		return uc.audits.RecordAttempt(txCtx, rec)
	}); err != nil {
		slog.Error("record oidc auth audit failed", "action", rec.Action, "outcome", rec.Outcome, "error", err)
	}
}

// SanitizeReturnTo 仅允许本站相对路径，拒绝协议相对地址（//）及外域跳转，防范开放重定向。
func SanitizeReturnTo(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" || !strings.HasPrefix(v, "/") {
		return "/"
	}
	if strings.HasPrefix(v, "//") || strings.HasPrefix(v, "/\\") {
		return "/"
	}
	if strings.ContainsAny(v, "\r\n") {
		return "/"
	}
	return v
}

func hashSHA256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
