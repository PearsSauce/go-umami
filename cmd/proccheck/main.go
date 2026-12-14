package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"umami-go/shared/common/apperr"
)

func main() {
	if err := selfTest(); err != nil {
		fmt.Fprintf(os.Stderr, "proccheck self-test failed: %v\n", err)
		os.Exit(1)
	}
	if err := validateCatalog(apperr.Catalog); err != nil {
		fmt.Fprintf(os.Stderr, "proccheck failed:\n%v\n", err)
		os.Exit(1)
	}
	fmt.Printf("proccheck: OK (%d error codes and DemoteLoginGrade invariants verified)\n", len(apperr.Catalog))
}

func selfTest() error {
	broken := map[apperr.Code]apperr.Spec{
		"BROKEN": {Code: "BROKEN", HTTPStatus: 200, DefaultMessage: ""},
	}
	if err := validateCatalog(broken); err == nil {
		return fmt.Errorf("expected broken catalog entry to fail validation")
	}
	return nil
}

func validateCatalog(catalog map[apperr.Code]apperr.Spec) error {
	if len(catalog) == 0 {
		return fmt.Errorf("scanner blind: apperr.Catalog is empty")
	}
	var errs []string
	loginGradeCount := 0
	for k, spec := range catalog {
		if k != spec.Code {
			errs = append(errs, fmt.Sprintf("apperr.Catalog key %q != spec.Code %q", k, spec.Code))
		}
		if spec.HTTPStatus < 400 || spec.HTTPStatus > 599 {
			errs = append(errs, fmt.Sprintf("code %q has non-error status %d", k, spec.HTTPStatus))
		}
		if strings.TrimSpace(spec.DefaultMessage) == "" {
			errs = append(errs, fmt.Sprintf("code %q has empty default message", k))
		}
		if strings.Contains(spec.DefaultMessage, "!") || strings.Contains(spec.DefaultMessage, "！") {
			errs = append(errs, fmt.Sprintf("code %q default message violates tone discipline (exclamation mark)", k))
		}
		if spec.LoginGrade {
			loginGradeCount++
			if spec.HTTPStatus != http.StatusUnauthorized {
				errs = append(errs, fmt.Sprintf("login-grade code %q must use HTTP 401", k))
			}
			demoted := apperr.DemoteLoginGrade(apperr.New(k, nil))
			var appErr *apperr.Error
			if !errors.As(demoted, &appErr) || appErr.Code != apperr.CodeInvalidRequest {
				errs = append(errs, fmt.Sprintf("login-grade code %q failed DemoteLoginGrade check", k))
			}
		}
	}
	if loginGradeCount == 0 {
		errs = append(errs, "scanner blind: no login-grade codes found in apperr.Catalog")
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "\n"))
	}
	return nil
}
