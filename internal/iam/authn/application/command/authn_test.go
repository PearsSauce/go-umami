package command_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	authncmd "umami-go/internal/iam/authn/application/command"
	authndomain "umami-go/internal/iam/authn/domain"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	"umami-go/shared/infrastructure/database"
)

type spyTx struct {
	committed  bool
	rolledBack bool
}

func (s *spyTx) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}
func (s *spyTx) Query(context.Context, string, ...any) (pgx.Rows, error) { return nil, nil }
func (s *spyTx) QueryRow(context.Context, string, ...any) pgx.Row        { return nil }
func (s *spyTx) CopyFrom(context.Context, pgx.Identifier, []string, pgx.CopyFromSource) (int64, error) {
	return 0, nil
}
func (s *spyTx) Commit(context.Context) error   { s.committed = true; return nil }
func (s *spyTx) Rollback(context.Context) error { s.rolledBack = true; return nil }

type spyTxMgr struct {
	txs []*spyTx
}

func (m *spyTxMgr) Begin(context.Context) (database.Transaction, error) {
	tx := &spyTx{}
	m.txs = append(m.txs, tx)
	return tx, nil
}

func (m *spyTxMgr) BeginReadOnly(context.Context) (database.Transaction, error) {
	return m.Begin(context.Background())
}

type fakeUsers struct {
	byName map[string]authndomain.UserCredential
}

func (f *fakeUsers) FindCredentialByUsername(ctx context.Context, username string) (authndomain.UserCredential, error) {
	if _, err := database.MustTx(ctx); err != nil {
		return authndomain.UserCredential{}, err
	}
	u, ok := f.byName[username]
	if !ok {
		return authndomain.UserCredential{}, authndomain.ErrUserNotFound
	}
	return u, nil
}

type fakeSessions struct {
	sessions   map[string]authndomain.RefreshSessionState
	revokedAll map[uuid.UUID]int
	audits     []authndomain.AuthAuditRecord
}

func (f *fakeSessions) CreateSession(ctx context.Context, rec authndomain.SessionRecord) error {
	if _, err := database.MustTx(ctx); err != nil {
		return err
	}
	f.sessions[rec.SessionNo] = authndomain.RefreshSessionState{
		SessionNo:   rec.SessionNo,
		PrincipalID: rec.PrincipalID,
		ClientID:    rec.ClientID,
		RefreshHash: rec.RefreshHash,
		ExpiresAt:   rec.ExpiresAt,
	}
	return nil
}

func (f *fakeSessions) IsActiveSessionFor(ctx context.Context, sessionNo string, principalID uuid.UUID, clientID string, now time.Time) (bool, error) {
	if _, err := database.MustTx(ctx); err != nil {
		return false, err
	}
	s, ok := f.sessions[sessionNo]
	return ok && s.PrincipalID == principalID && s.ClientID == clientID && !s.Revoked && s.ExpiresAt.After(now), nil
}

func (f *fakeSessions) GetSessionForRefresh(ctx context.Context, sessionNo string, principalID uuid.UUID, clientID string) (authndomain.RefreshSessionState, error) {
	if _, err := database.MustTx(ctx); err != nil {
		return authndomain.RefreshSessionState{}, err
	}
	s, ok := f.sessions[sessionNo]
	if !ok || s.PrincipalID != principalID || s.ClientID != clientID {
		return authndomain.RefreshSessionState{}, authndomain.ErrSessionNotFound
	}
	return s, nil
}

func (f *fakeSessions) RotateRefreshCAS(ctx context.Context, sessionNo string, principalID uuid.UUID, clientID, expectedHash, newHash string, now time.Time) (bool, error) {
	if _, err := database.MustTx(ctx); err != nil {
		return false, err
	}
	s, ok := f.sessions[sessionNo]
	if !ok || s.PrincipalID != principalID || s.ClientID != clientID || s.Revoked || !s.ExpiresAt.After(now) || s.RefreshHash != expectedHash {
		return false, nil
	}
	s.RefreshHash = newHash
	f.sessions[sessionNo] = s
	return true, nil
}

func (f *fakeSessions) RevokeSession(ctx context.Context, sessionNo string, principalID uuid.UUID, clientID string, _ time.Time) error {
	if _, err := database.MustTx(ctx); err != nil {
		return err
	}
	if s, ok := f.sessions[sessionNo]; ok && s.PrincipalID == principalID && s.ClientID == clientID {
		s.Revoked = true
		f.sessions[sessionNo] = s
	}
	return nil
}

func (f *fakeSessions) RevokeAllByPrincipal(ctx context.Context, principalID uuid.UUID, _ time.Time) error {
	if _, err := database.MustTx(ctx); err != nil {
		return err
	}
	f.revokedAll[principalID]++
	for k, s := range f.sessions {
		if s.PrincipalID == principalID {
			s.Revoked = true
			f.sessions[k] = s
		}
	}
	return nil
}

func (f *fakeSessions) RevokeOtherByPrincipal(ctx context.Context, principalID uuid.UUID, keepSessionNo string, _ time.Time) error {
	if _, err := database.MustTx(ctx); err != nil {
		return err
	}
	for k, s := range f.sessions {
		if s.PrincipalID == principalID && s.SessionNo != keepSessionNo {
			s.Revoked = true
			f.sessions[k] = s
		}
	}
	return nil
}

func (f *fakeSessions) RecordAttempt(ctx context.Context, rec authndomain.AuthAuditRecord) error {
	if _, err := database.MustTx(ctx); err != nil {
		return err
	}
	f.audits = append(f.audits, rec)
	return nil
}

type spyHasher struct {
	burns int
}

func (s *spyHasher) Hash(plain string) (string, error) { return "h:" + plain, nil }
func (s *spyHasher) Verify(plain, encoded string) (bool, error) {
	return "h:"+plain == encoded, nil
}
func (s *spyHasher) BurnPasswordCycle() { s.burns++ }

func TestLoginEarlyExitsBurnCycleAndAuditOutsideTx(t *testing.T) {
	now := time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)
	signer, err := authncrypto.NewEphemeralES256Signer("k-test")
	if err != nil {
		t.Fatal(err)
	}
	txMgr := &spyTxMgr{}
	hasher := &spyHasher{}
	store := &fakeSessions{sessions: map[string]authndomain.RefreshSessionState{}, revokedAll: map[uuid.UUID]int{}}
	users := &fakeUsers{byName: map[string]authndomain.UserCredential{
		"disabled": {UserID: uuid.New(), Username: "disabled", PasswordHash: "h:secret", Disabled: true},
		"nopass":   {UserID: uuid.New(), Username: "nopass", PasswordHash: "", Disabled: false},
	}}

	uc := authncmd.NewLogin(txMgr, users, store, store, hasher, signer)

	for _, uname := range []string{"ghost", "disabled", "nopass"} {
		_, err := uc.Handle(context.Background(), authncmd.LoginInput{
			Username: uname,
			Password: "Password123",
			Now:      now,
		})
		if !errors.Is(err, authndomain.ErrInvalidCredentials) {
			t.Fatalf("%s: expected ErrInvalidCredentials, got %v", uname, err)
		}
	}

	if hasher.burns != 3 {
		t.Fatalf("expected 3 BurnPasswordCycle calls across early-exit branches, got %d", hasher.burns)
	}
	if len(store.audits) != 3 {
		t.Fatalf("expected 3 outside-tx failure audits, got %d", len(store.audits))
	}
	// 每次失败包含 2 条事务：第 1 条主事务回滚，第 2 条事务外记账提交。
	if len(txMgr.txs) != 6 {
		t.Fatalf("expected 6 transactions (3 rolled-back main + 3 committed audit), got %d", len(txMgr.txs))
	}
	for i := 0; i < 3; i++ {
		if !txMgr.txs[i*2].rolledBack || !txMgr.txs[i*2+1].committed {
			t.Fatalf("case %d: expected main rollback + audit commit", i)
		}
	}
}

func TestRefreshCASAndReplayPurgesAllSessionsOutsideTx(t *testing.T) {
	now := time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)
	signer, err := authncrypto.NewEphemeralES256Signer("k-test")
	if err != nil {
		t.Fatal(err)
	}
	txMgr := &spyTxMgr{}
	hasher := &spyHasher{}
	uid := uuid.New()
	store := &fakeSessions{sessions: map[string]authndomain.RefreshSessionState{}, revokedAll: map[uuid.UUID]int{}}
	users := &fakeUsers{byName: map[string]authndomain.UserCredential{
		"alice": {UserID: uid, Username: "alice", PasswordHash: "h:StrongPass123", Role: "admin"},
	}}

	loginUC := authncmd.NewLogin(txMgr, users, store, store, hasher, signer)
	res, err := loginUC.Handle(context.Background(), authncmd.LoginInput{
		Username: "alice",
		Password: "StrongPass123",
		Now:      now,
	})
	if err != nil {
		t.Fatalf("login failed: %v", err)
	}

	refreshUC := authncmd.NewRefresh(txMgr, store, store, signer)
	rotated, err := refreshUC.Handle(context.Background(), authncmd.RefreshInput{
		SessionNo:    res.SessionNo,
		PrincipalID:  uid,
		Role:         "admin",
		RefreshToken: res.RefreshToken,
		Now:          now.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("first refresh CAS failed: %v", err)
	}
	if rotated.RefreshToken == res.RefreshToken {
		t.Fatalf("expected rotated refresh token to differ")
	}

	// 重放已花掉的旧 refresh 令牌：必须触发 ErrRefreshReplay，并在事务外撤销整个人全部会话。
	txBefore := len(txMgr.txs)
	_, err = refreshUC.Handle(context.Background(), authncmd.RefreshInput{
		SessionNo:    res.SessionNo,
		PrincipalID:  uid,
		Role:         "admin",
		RefreshToken: res.RefreshToken,
		Now:          now.Add(2 * time.Minute),
	})
	if !errors.Is(err, authndomain.ErrRefreshReplay) {
		t.Fatalf("expected ErrRefreshReplay, got %v", err)
	}
	if store.revokedAll[uid] != 1 {
		t.Fatalf("expected RevokeAllByPrincipal called once, got %d", store.revokedAll[uid])
	}
	if !txMgr.txs[txBefore].rolledBack || !txMgr.txs[txBefore+1].committed {
		t.Fatalf("expected replay main tx rolled back and purge tx committed outside main tx")
	}
}
