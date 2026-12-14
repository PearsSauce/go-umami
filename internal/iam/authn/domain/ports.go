package domain

import "context"

// PasswordHasher 抽象口令散列与等时燃烧能力（规范 §9.1）。
type PasswordHasher interface {
	Hash(plain string) (string, error)
	Verify(plain, encoded string) (bool, error)
	// BurnPasswordCycle 在所有登录早退分支支付等量 Argon2id 耗时，防止账号存在性与设密状态枚举。
	BurnPasswordCycle()
}

// SessionRepository 仅提供三元归属判定接口，严禁提供只查存活的轻量方法（规范 §9.1）。
// 违约表现：若存在只查 sid 是否存活的方法，调用方易绕过主体与客户端归属校验。
type SessionRepository interface {
	IsActiveSessionFor(ctx context.Context, sessionNo, principalID, clientID string) (bool, error)
	RevokeAllByPrincipal(ctx context.Context, principalID string) error
}
