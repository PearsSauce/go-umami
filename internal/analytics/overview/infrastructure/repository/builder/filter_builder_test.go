package builder

import (
	"errors"
	"strings"
	"testing"

	overviewdomain "umami-go/internal/analytics/overview/domain"
)

func TestBuildWhereSQLWhitelistCOALESCEAndReDoSGuard(t *testing.T) {
	// 1. 正常等值 + 负向 COALESCE + 合法正则。
	sqlFrag, args, err := BuildWhereSQL([]overviewdomain.FilterClause{
		{Column: "url_path", Op: overviewdomain.OpEq, Value: "/pricing"},
		{Column: "referrer_domain", Op: overviewdomain.OpNeq, Value: "google.com"},
		{Column: "utm_source", Op: overviewdomain.OpRegex, Value: "^github|hn$"},
	}, 4)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := " AND url_path = $4 AND COALESCE(referrer_domain, '') != $5 AND COALESCE(utm_source, '') ~ $6"
	if sqlFrag != want {
		t.Fatalf("got SQL %q, want %q", sqlFrag, want)
	}
	if len(args) != 3 || args[0] != "/pricing" || args[1] != "google.com" || args[2] != "^github|hn$" {
		t.Fatalf("unexpected args: %+v", args)
	}

	// 2. 注入列名必须被白名单拒绝。
	if _, _, err := BuildWhereSQL([]overviewdomain.FilterClause{
		{Column: "url_path; DROP TABLE iam_users--", Op: overviewdomain.OpEq, Value: "x"},
	}, 4); !errors.Is(err, overviewdomain.ErrUnsupportedFilter) {
		t.Fatalf("expected ErrUnsupportedFilter on injected column, got %v", err)
	}

	// 3. 嵌套量词 ReDoS 模式必须被拦截。
	if _, _, err := BuildWhereSQL([]overviewdomain.FilterClause{
		{Column: "url_path", Op: overviewdomain.OpRegex, Value: "(a+)+$"},
	}, 4); !errors.Is(err, overviewdomain.ErrUnsupportedFilter) {
		t.Fatalf("expected ErrUnsupportedFilter on nested quantifier, got %v", err)
	}

	// 4. 超长正则必须被拦截。
	if _, _, err := BuildWhereSQL([]overviewdomain.FilterClause{
		{Column: "url_path", Op: overviewdomain.OpRegex, Value: strings.Repeat("a", 200)},
	}, 4); !errors.Is(err, overviewdomain.ErrUnsupportedFilter) {
		t.Fatalf("expected ErrUnsupportedFilter on overly long regex, got %v", err)
	}
}
