package apperr

import (
	"errors"
	"net/http"
	"testing"
)

func TestCatalogCompleteness(t *testing.T) {
	for code, spec := range Catalog {
		if code != spec.Code {
			t.Fatalf("catalog key %q does not match spec.Code %q", code, spec.Code)
		}
		if spec.HTTPStatus < 400 || spec.HTTPStatus > 599 {
			t.Fatalf("code %q has non-error HTTP status %d", code, spec.HTTPStatus)
		}
		if spec.DefaultMessage == "" {
			t.Fatalf("code %q missing default message", code)
		}
	}
}

func TestDemoteLoginGrade(t *testing.T) {
	loginCodes := []Code{
		CodeLoginFailed,
		CodeChallengeExpired,
		CodePasskeyFailed,
		CodeSecondFactorFailed,
	}
	for _, code := range loginCodes {
		err := DemoteLoginGrade(New(code, nil))
		var appErr *Error
		if !errors.As(err, &appErr) {
			t.Fatalf("expected *Error for %q", code)
		}
		if appErr.Code != CodeInvalidRequest {
			t.Fatalf("expected %q to demote to %q, got %q", code, CodeInvalidRequest, appErr.Code)
		}
		if Lookup(appErr.Code).HTTPStatus != http.StatusBadRequest {
			t.Fatalf("demoted error must map to 400")
		}
	}

	nonLogin := New(CodeForbidden, nil)
	if !errors.Is(DemoteLoginGrade(nonLogin), nonLogin) {
		t.Fatalf("non-login error must not be modified")
	}
}
