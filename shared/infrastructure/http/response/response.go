package response

import (
	"errors"
	"net/http"

	"github.com/labstack/echo/v5"

	"umami-go/shared/common/apperr"
)

// ErrorBody 为全仓控制台统一的错误响应体形状（规范 §7.3）。
type ErrorBody struct {
	Code      apperr.Code `json:"code"`
	Message   string      `json:"message"`
	RequestID string      `json:"request_id"`
	Data      any         `json:"data,omitempty"`
}

// Success 统一输出 200 与业务数据本体，不套外层壳（规范 §7.3）。
func Success(c *echo.Context, data any) error {
	return c.JSON(http.StatusOK, data)
}

// FailErr 将应用错误或未知错误翻译为标准错误体；底层错误原文永不透出给客户端（通则 §4.6）。
func FailErr(c *echo.Context, err error) error {
	return writeFailure(c, err, nil)
}

// FailWithData 输出带结构化业务明细的标准错误体。
func FailWithData(c *echo.Context, err error, data any) error {
	return writeFailure(c, err, data)
}

func writeFailure(c *echo.Context, err error, extraData any) error {
	code := apperr.CodeInternal
	msg := ""
	data := extraData

	var appErr *apperr.Error
	if errors.As(err, &appErr) {
		code = appErr.Code
		msg = appErr.Message
		if data == nil {
			data = appErr.Data
		}
	}

	spec := apperr.Lookup(code)
	if msg == "" {
		msg = spec.DefaultMessage
	}

	reqID := c.Response().Header().Get(echo.HeaderXRequestID)
	if reqID == "" {
		reqID = c.Request().Header.Get(echo.HeaderXRequestID)
	}

	return c.JSON(spec.HTTPStatus, ErrorBody{
		Code:      spec.Code,
		Message:   msg,
		RequestID: reqID,
		Data:      data,
	})
}
