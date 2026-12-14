package apperr

import (
	"errors"
	"net/http"
)

// Code 是全仓唯一的对外错误码类型。错误码、默认中文文案与 HTTP 状态位
// 只在本包定义一次（规范 §6.2），接口层只抛码，由出口统一翻译。
type Code string

const (
	CodeInvalidRequest     Code = "INVALID_REQUEST"
	CodeInvalidBody        Code = "INVALID_BODY"
	CodeMissingField       Code = "MISSING_FIELD"
	CodeUnauthorized       Code = "UNAUTHORIZED"
	CodeForbidden          Code = "FORBIDDEN"
	CodeNotFound           Code = "NOT_FOUND"
	CodeConflict           Code = "CONFLICT"
	CodeRateLimited        Code = "RATE_LIMITED"
	CodeMethodNotAllowed   Code = "METHOD_NOT_ALLOWED"
	CodeInternal           Code = "INTERNAL_ERROR"
	CodeServiceUnavailable Code = "SERVICE_UNAVAILABLE"

	// 以下为带 401 语义的登录与再确认内核码，已登录链路复用时必须经 DemoteLoginGrade 降级。
	CodeLoginFailed        Code = "LOGIN_FAILED"
	CodeChallengeExpired   Code = "CHALLENGE_EXPIRED"
	CodePasskeyFailed      Code = "PASSKEY_FAILED"
	CodeSecondFactorFailed Code = "SECOND_FACTOR_FAILED"
	CodeAccountLocked      Code = "ACCOUNT_LOCKED"

	// 站点与分析业务码。
	CodeInvalidTimezone   Code = "INVALID_TIMEZONE"
	CodeQueryTimeout      Code = "QUERY_TIMEOUT"
	CodeFilterUnsupported Code = "FILTER_UNSUPPORTED"
)

// Spec 定义单枚错误码的权威元数据。
type Spec struct {
	Code           Code
	HTTPStatus     int
	DefaultMessage string
	LoginGrade     bool
}

// Catalog 为全仓错误码单一真源，cmd/proccheck 构建期扫描校验本表完整性。
var Catalog = map[Code]Spec{
	CodeInvalidRequest:     {Code: CodeInvalidRequest, HTTPStatus: http.StatusBadRequest, DefaultMessage: "请求参数不正确，请检查输入后重试"},
	CodeInvalidBody:        {Code: CodeInvalidBody, HTTPStatus: http.StatusBadRequest, DefaultMessage: "请求体格式无法解析，请确认字段结构"},
	CodeMissingField:       {Code: CodeMissingField, HTTPStatus: http.StatusBadRequest, DefaultMessage: "缺少必填字段，请补全后提交"},
	CodeUnauthorized:       {Code: CodeUnauthorized, HTTPStatus: http.StatusUnauthorized, DefaultMessage: "当前会话已失效，请重新登录"},
	CodeForbidden:          {Code: CodeForbidden, HTTPStatus: http.StatusForbidden, DefaultMessage: "当前账号没有执行该操作的权限"},
	CodeNotFound:           {Code: CodeNotFound, HTTPStatus: http.StatusNotFound, DefaultMessage: "目标资源不存在或已被移除"},
	CodeConflict:           {Code: CodeConflict, HTTPStatus: http.StatusConflict, DefaultMessage: "当前资源状态发生冲突，请刷新后重试"},
	CodeRateLimited:        {Code: CodeRateLimited, HTTPStatus: http.StatusTooManyRequests, DefaultMessage: "请求过于频繁，请稍后再试"},
	CodeMethodNotAllowed:   {Code: CodeMethodNotAllowed, HTTPStatus: http.StatusMethodNotAllowed, DefaultMessage: "当前接口不支持该请求方法"},
	CodeInternal:           {Code: CodeInternal, HTTPStatus: http.StatusInternalServerError, DefaultMessage: "服务内部处理失败，请稍后重试"},
	CodeServiceUnavailable: {Code: CodeServiceUnavailable, HTTPStatus: http.StatusServiceUnavailable, DefaultMessage: "依赖服务暂不可用，请稍后重试"},

	CodeLoginFailed:        {Code: CodeLoginFailed, HTTPStatus: http.StatusUnauthorized, DefaultMessage: "账号或口令不正确", LoginGrade: true},
	CodeChallengeExpired:   {Code: CodeChallengeExpired, HTTPStatus: http.StatusUnauthorized, DefaultMessage: "这一步已经失效（超时或已被使用），请重新发起操作", LoginGrade: true},
	CodePasskeyFailed:      {Code: CodePasskeyFailed, HTTPStatus: http.StatusUnauthorized, DefaultMessage: "通行密钥校验未通过，请重试", LoginGrade: true},
	CodeSecondFactorFailed: {Code: CodeSecondFactorFailed, HTTPStatus: http.StatusUnauthorized, DefaultMessage: "二次验证码不正确，请核对后重试", LoginGrade: true},
	CodeAccountLocked:      {Code: CodeAccountLocked, HTTPStatus: http.StatusTooManyRequests, DefaultMessage: "连续验证失败次数过多，账号已临时锁定，请稍后再试"},

	CodeInvalidTimezone:   {Code: CodeInvalidTimezone, HTTPStatus: http.StatusBadRequest, DefaultMessage: "无效的 IANA 时区标识，请重新选择"},
	CodeQueryTimeout:      {Code: CodeQueryTimeout, HTTPStatus: http.StatusGatewayTimeout, DefaultMessage: "统计查询超出时限，请缩小时间范围或减少筛选条件"},
	CodeFilterUnsupported: {Code: CodeFilterUnsupported, HTTPStatus: http.StatusBadRequest, DefaultMessage: "筛选条件语法或规则不受支持，请调整后重试"},
}

// Error 携带对外错误码与可选覆盖文案、明细及底层原因链。
type Error struct {
	Code    Code
	Message string
	Data    any
	Cause   error
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if spec, ok := Catalog[e.Code]; ok {
		return spec.DefaultMessage
	}
	return string(e.Code)
}

func (e *Error) Unwrap() error {
	return e.Cause
}

// New 构造标准应用错误，默认文案取自 Catalog。
func New(code Code, cause error) *Error {
	return &Error{Code: code, Cause: cause}
}

// WithMessage 在保留错误码与状态位前提下覆写面向客户的提示文案。
func WithMessage(code Code, message string, cause error) *Error {
	return &Error{Code: code, Message: message, Cause: cause}
}

// WithData 构造携带业务明细的错误，供 response.FailWithData 输出。
func WithData(code Code, message string, data any, cause error) *Error {
	return &Error{Code: code, Message: message, Data: data, Cause: cause}
}

// Lookup 返回错误码对应的权威规范；未登记码按 500 处理，避免静默暴露未知状态。
func Lookup(code Code) Spec {
	if spec, ok := Catalog[code]; ok {
		return spec
	}
	return Catalog[CodeInternal]
}

// DemoteLoginGrade 将已登录链路复用的 401 登录内核码降级为 400（规范 §6.4）。
// 违约表现：若直接把带 401 语义的内核码抛给已登录端点，前端守门会误判会话已死并整页登出。
func DemoteLoginGrade(err error) error {
	var appErr *Error
	if !errors.As(err, &appErr) {
		return err
	}
	spec, ok := Catalog[appErr.Code]
	if !ok || !spec.LoginGrade {
		return err
	}
	msg := appErr.Message
	if msg == "" {
		msg = spec.DefaultMessage
	}
	return &Error{
		Code:    CodeInvalidRequest,
		Message: msg,
		Data:    appErr.Data,
		Cause:   appErr,
	}
}
