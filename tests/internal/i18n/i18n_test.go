package i18n

import (
	"strings"
	"testing"
)

func TestAllMessagesExistInEveryLocale(t *testing.T) {
	for _, loc := range []Locale{LocaleEN, LocaleZH} {
		if missing := Missing(loc); len(missing) > 0 {
			t.Fatalf("%s is missing messages: %v", loc, missing)
		}
	}
}

func TestChineseAndEnglishDiffer(t *testing.T) {
	for id := MsgID(0); id < msgCount; id++ {
		en := T(LocaleEN, id)
		zh := T(LocaleZH, id)
		if en == "" || zh == "" {
			t.Fatalf("msg %d has an empty translation", id)
		}
		if en == zh {
			t.Fatalf("msg %d has identical en/zh text %q", id, en)
		}
	}
}

func TestResolveLocalePrecedence(t *testing.T) {
	cases := []struct {
		env  map[string]string
		want Locale
	}{
		{map[string]string{}, LocaleEN},
		{map[string]string{"LANG": "zh_CN.UTF-8"}, LocaleZH},
		{map[string]string{"LANG": "en_US.UTF-8"}, LocaleEN},
		{map[string]string{"LANG": "zh_CN.UTF-8", "LC_ALL": "en_US.UTF-8"}, LocaleEN},
		{map[string]string{"OPENTMD_LANG": "en", "LC_ALL": "zh_CN.UTF-8"}, LocaleEN},
		{map[string]string{"OPENTMD_LANG": "zh"}, LocaleZH},
		{map[string]string{"LANG": "fr_FR.UTF-8"}, LocaleEN},
	}
	for _, c := range cases {
		got := Resolve(func(k string) string { return c.env[k] })
		if got != c.want {
			t.Errorf("Resolve(%v) = %s, want %s", c.env, got, c.want)
		}
	}
}

func TestFallbackToEnglish(t *testing.T) {
	if got := T(Locale("xx"), MsgReachable); got != messages[LocaleEN][MsgReachable] {
		t.Fatalf("unknown locale should fall back to English, got %q", got)
	}
	if got := T(LocaleZH, MsgID(9999)); !strings.Contains(got, "missing") {
		t.Fatalf("unknown message marker = %q", got)
	}
}
