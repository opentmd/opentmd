package llm

import (
	"errors"
	"fmt"
	"time"
)

// Provider error codes. Frontends should switch on Code, not on message text.
const (
	CodeOpenTimeout       = "open_timeout"
	CodeFirstTokenTimeout = "stream_first_token_timeout"
	CodeStreamIdleTimeout = "stream_idle_timeout"
	CodeTransport         = "stream_transport_interrupted"
	CodeNotEventStream    = "not_an_event_stream"
	CodeUpstream          = "upstream_error_body"
	CodeTooManyToolSlots  = "too_many_tool_slots"
	CodeTooManyDeltas     = "too_many_stream_deltas"
	CodeAuthFailed        = "auth_failed"
	CodePaymentRequired   = "payment_required"
	CodeWrongPath         = "wrong_path"
	CodeRateLimited       = "rate_limited"
	CodeCanceled          = "canceled"
)

// ProviderError is the structured failure surface shared by TUI, headless and
// daemon. Retryable means the caller may retry without changing the request.
type ProviderError struct {
	Retryable  bool
	Message    string
	HTTPStatus int
	Code       string
	RetryAfter time.Duration
}

func (e *ProviderError) Error() string {
	var prefix string
	switch {
	case e.Code == CodeAuthFailed || e.HTTPStatus == 401:
		prefix = "认证失败（401）：API Key 无效或已过期，请运行 `opentmd login` 重新配置"
	case e.Code == CodePaymentRequired || e.HTTPStatus == 402:
		prefix = "余额或额度不足（402）：请检查账户余额或套餐"
	case e.Code == CodeWrongPath || e.HTTPStatus == 404:
		prefix = "接口不存在（404）：请检查 base_url 是否正确（通常需要以 /v1 结尾）"
	case e.Code == CodeRateLimited || e.HTTPStatus == 429:
		prefix = "请求过于频繁（429）"
		if e.RetryAfter > 0 {
			prefix += fmt.Sprintf("，建议 %.0f 秒后重试", e.RetryAfter.Seconds())
		}
	case e.Code == CodeFirstTokenTimeout:
		prefix = "等待模型首个响应超时"
	case e.Code == CodeStreamIdleTimeout:
		prefix = "模型流式响应空闲超时"
	case e.Code == CodeOpenTimeout:
		prefix = "连接模型服务超时"
	case e.Code == CodeTransport:
		prefix = "模型流式连接中断"
	case e.Code == CodeNotEventStream:
		prefix = "响应不是 SSE 事件流"
	case e.Code == CodeTooManyToolSlots:
		prefix = "工具调用槽位超过上限"
	case e.Code == CodeTooManyDeltas:
		prefix = "流式增量超过上限"
	case e.Code == CodeUpstream:
		prefix = "上游返回错误"
	case e.Code == CodeCanceled:
		prefix = "请求已取消"
	case e.HTTPStatus > 0:
		prefix = fmt.Sprintf("API error %d", e.HTTPStatus)
	default:
		prefix = "provider error"
	}
	if e.Message == "" {
		return prefix
	}
	return prefix + ": " + e.Message
}

// AsProviderError extracts a structured provider error, if any.
func AsProviderError(err error) (*ProviderError, bool) {
	var pe *ProviderError
	if errors.As(err, &pe) {
		return pe, true
	}
	return nil, false
}

// IsCode reports whether err is a ProviderError with the given code.
func IsCode(err error, code string) bool {
	pe, ok := AsProviderError(err)
	return ok && pe.Code == code
}
