package builder

import (
	"fmt"
	"regexp"
	"strings"

	overviewdomain "umami-go/internal/analytics/overview/domain"
)

const maxRegexLen = 128

// ColumnMeta 描述单个白名单筛选列的静态安全标识与维度属性。
type ColumnMeta struct {
	SQLIdent   string
	DimType    int16
	IsEventDim bool
}

// allowedColumns 为受控动态构造器的唯一静态列白名单，严禁拼接任何用户输入列名（规范 §8.1）。
var allowedColumns = map[string]ColumnMeta{
	"browser":         {SQLIdent: "browser", DimType: 1, IsEventDim: false},
	"os":              {SQLIdent: "os", DimType: 2, IsEventDim: false},
	"device":          {SQLIdent: "device", DimType: 3, IsEventDim: false},
	"country":         {SQLIdent: "country", DimType: 4, IsEventDim: false},
	"referrer_domain": {SQLIdent: "referrer_domain", DimType: 5, IsEventDim: true},
	"url_path":        {SQLIdent: "url_path", DimType: 6, IsEventDim: true},
	"utm_source":      {SQLIdent: "utm_source", DimType: 7, IsEventDim: true},
	"event_name":      {SQLIdent: "event_name", DimType: 8, IsEventDim: true},
	"region":          {SQLIdent: "region", DimType: 9, IsEventDim: false},
	"city":            {SQLIdent: "city", DimType: 10, IsEventDim: false},
}

// nestedQuantifierRe 拦截典型回溯炸弹模式，防止恶意正则触发 PostgreSQL POSIX ReDoS（总报告风险 #6）。
var nestedQuantifierRe = regexp.MustCompile(`\([^)]*[+*][^)]*\)[+*?]`)

// LookupColumn 查询白名单列元数据。
func LookupColumn(name string) (ColumnMeta, bool) {
	meta, ok := allowedColumns[strings.TrimSpace(strings.ToLower(name))]
	return meta, ok
}

// ClassifyFilters 统计筛选条件中的会话维、事件等值维与正则/负向特征，供全时区精确 UV 路由器决策。
func ClassifyFilters(filters []overviewdomain.FilterClause) (sessionDims, eventEqualDims int, hasFuzzyOrNeg bool, err error) {
	for _, f := range filters {
		meta, ok := LookupColumn(f.Column)
		if !ok {
			return 0, 0, false, fmt.Errorf("%w: unknown column %q", overviewdomain.ErrUnsupportedFilter, f.Column)
		}
		switch f.Op {
		case overviewdomain.OpEq:
			if meta.IsEventDim {
				eventEqualDims++
			} else {
				sessionDims++
			}
		case overviewdomain.OpNeq:
			// 负向筛选含 NULL 视为空串语义，直接走 Hypercore 精确 COALESCE 路径。
			hasFuzzyOrNeg = true
		case overviewdomain.OpRegex:
			if err := ValidateRegex(f.Value); err != nil {
				return 0, 0, false, err
			}
			hasFuzzyOrNeg = true
		default:
			return 0, 0, false, fmt.Errorf("%w: unknown op %q", overviewdomain.ErrUnsupportedFilter, f.Op)
		}
	}
	return sessionDims, eventEqualDims, hasFuzzyOrNeg, nil
}

// BuildWhereSQL 将筛选条件编译为参数化 WHERE 片段（从 startArgIdx 起编号），返回片段与绑定参数。
// 负向条件强制生成 COALESCE(<col>, '') != $N，保持与原版 Umami NULL 语义一致（规范 §8.1）。
func BuildWhereSQL(filters []overviewdomain.FilterClause, startArgIdx int) (string, []any, error) {
	if len(filters) == 0 {
		return "", nil, nil
	}
	clauses := make([]string, 0, len(filters))
	args := make([]any, 0, len(filters))
	argIdx := startArgIdx

	for _, f := range filters {
		meta, ok := LookupColumn(f.Column)
		if !ok {
			return "", nil, fmt.Errorf("%w: unknown column %q", overviewdomain.ErrUnsupportedFilter, f.Column)
		}
		switch f.Op {
		case overviewdomain.OpEq:
			clauses = append(clauses, fmt.Sprintf("%s = $%d", meta.SQLIdent, argIdx))
			args = append(args, f.Value)
		case overviewdomain.OpNeq:
			clauses = append(clauses, fmt.Sprintf("COALESCE(%s, '') != $%d", meta.SQLIdent, argIdx))
			args = append(args, f.Value)
		case overviewdomain.OpRegex:
			if err := ValidateRegex(f.Value); err != nil {
				return "", nil, err
			}
			clauses = append(clauses, fmt.Sprintf("COALESCE(%s, '') ~ $%d", meta.SQLIdent, argIdx))
			args = append(args, f.Value)
		default:
			return "", nil, fmt.Errorf("%w: unknown op %q", overviewdomain.ErrUnsupportedFilter, f.Op)
		}
		argIdx++
	}
	return " AND " + strings.Join(clauses, " AND "), args, nil
}

// ValidateRegex 在 Go 侧以线性时间 RE2 预检正则合法性与长度并拦截嵌套量词。
func ValidateRegex(pattern string) error {
	if pattern == "" || len(pattern) > maxRegexLen {
		return fmt.Errorf("%w: regex length must be 1..%d", overviewdomain.ErrUnsupportedFilter, maxRegexLen)
	}
	if nestedQuantifierRe.MatchString(pattern) {
		return fmt.Errorf("%w: nested quantifier disallowed", overviewdomain.ErrUnsupportedFilter)
	}
	if _, err := regexp.Compile(pattern); err != nil {
		return fmt.Errorf("%w: invalid regex: %w", overviewdomain.ErrUnsupportedFilter, err)
	}
	return nil
}
