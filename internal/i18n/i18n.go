// Package i18n is a zero-dependency message catalog for CLI-facing strings.
//
// Locale resolution: OPENTMD_LANG → LC_ALL → LC_MESSAGES → LANG, falling back
// to English. All MsgIDs must exist in every locale (enforced by tests).
package i18n

import "strings"

type Locale string

const (
	LocaleZH Locale = "zh"
	LocaleEN Locale = "en"
)

type MsgID int

const (
	MsgProviderNotReady MsgID = iota
	MsgReachable
	MsgKeyRejected
	MsgPaymentRequired
	MsgModelMissing
	MsgWrongPath
	MsgRateLimited
	MsgUnreachable
	MsgProbeError
	MsgProbeMeaning
	MsgTelemetryLocalOnly
	MsgTelemetryQueueCleared

	msgCount
)

// Env reads an environment variable (os.Getenv in production).
type Env func(string) string

// Resolve picks the UI locale from the environment.
func Resolve(getenv Env) Locale {
	if getenv == nil {
		return LocaleEN
	}
	for _, name := range []string{"OPENTMD_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		v := strings.ToLower(strings.TrimSpace(getenv(name)))
		if v == "" {
			continue
		}
		switch {
		case strings.HasPrefix(v, "zh"):
			return LocaleZH
		case strings.HasPrefix(v, "en"):
			return LocaleEN
		}
	}
	return LocaleEN
}

var messages = map[Locale]map[MsgID]string{
	LocaleEN: {
		MsgProviderNotReady:      "provider is not ready",
		MsgReachable:             "endpoint and API key are usable",
		MsgKeyRejected:           "API key was rejected (401/403)",
		MsgPaymentRequired:       "account needs payment or quota (402)",
		MsgModelMissing:          "the configured model does not exist",
		MsgWrongPath:             "endpoint path is wrong; check base_url (usually ends with /v1)",
		MsgRateLimited:           "rate limited (429); wait and retry",
		MsgUnreachable:           "endpoint is unreachable",
		MsgProbeError:            "provider returned an unexpected error",
		MsgProbeMeaning:          "meaning",
		MsgTelemetryLocalOnly:    "events stay local (no endpoint configured)",
		MsgTelemetryQueueCleared: "telemetry queue cleared",
	},
	LocaleZH: {
		MsgProviderNotReady:      "Provider 尚未就绪",
		MsgReachable:             "端点与 API Key 可用",
		MsgKeyRejected:           "API Key 被拒绝（401/403）",
		MsgPaymentRequired:       "账户需要充值或额度不足（402）",
		MsgModelMissing:          "配置的模型不存在",
		MsgWrongPath:             "接口路径错误，请检查 base_url（通常以 /v1 结尾）",
		MsgRateLimited:           "请求过于频繁（429），请稍后重试",
		MsgUnreachable:           "端点不可达",
		MsgProbeError:            "Provider 返回了未预期的错误",
		MsgProbeMeaning:          "含义",
		MsgTelemetryLocalOnly:    "未配置 endpoint，事件仅保存在本机",
		MsgTelemetryQueueCleared: "遥测队列已清空",
	},
}

// T returns the message for id, falling back to English and then a marker.
func T(loc Locale, id MsgID) string {
	if m, ok := messages[loc]; ok {
		if s, ok := m[id]; ok && s != "" {
			return s
		}
	}
	if s, ok := messages[LocaleEN][id]; ok && s != "" {
		return s
	}
	return "<missing message>"
}

// Missing returns MsgIDs absent from locale (tests and diagnostics).
func Missing(loc Locale) []MsgID {
	var out []MsgID
	for id := MsgID(0); id < msgCount; id++ {
		if messages[loc][id] == "" {
			out = append(out, id)
		}
	}
	return out
}
