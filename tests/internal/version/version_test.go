package version_test

import (
	"testing"

	"github.com/opentmd/opentmd-cli/internal/version"
)

func TestParseAndCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.0", "v0.1.0", 0},
		{"0.1.0", "0.2.0", -1},
		{"1.0.0", "0.9.9", 1},
		{"0.1.9", "0.1.10", -1},
		{"1.0.0-beta", "1.0.0", -1},
		{"1.0.0-beta.1", "1.0.0-beta.2", -1},
		{"dev", "0.1.0", -1},
	}
	for _, c := range cases {
		if got := version.Compare(c.a, c.b); got != c.want {
			t.Errorf("Compare(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestNewer(t *testing.T) {
	if !version.Newer("0.1.0", "0.2.0") {
		t.Fatal("expected newer")
	}
	if version.Newer("0.2.0", "0.2.0") {
		t.Fatal("same should not be newer")
	}
}

func TestInferChannel(t *testing.T) {
	cases := map[string]string{
		"0.1.0":         version.ChannelStable,
		"0.2.0-beta.1":  version.ChannelBeta,
		"0.3.0-rc.1":    version.ChannelBeta,
		"0.4.0-nightly": version.ChannelNightly,
		"dev":           version.ChannelDev,
	}
	for in, want := range cases {
		if got := version.InferChannel(in); got != want {
			t.Errorf("InferChannel(%q)=%q want %q", in, got, want)
		}
	}
}

func TestCompatible(t *testing.T) {
	if !version.Compatible("1.2.0", "1.3.5") {
		t.Fatal("N-1 minor should be compatible")
	}
	if version.Compatible("1.0.0", "2.0.0") {
		t.Fatal("major bump incompatible")
	}
	if version.Compatible("1.0.0", "1.2.0") {
		t.Fatal("minor diff > 1 incompatible")
	}
}

func TestTag(t *testing.T) {
	if version.Tag("0.1.0") != "v0.1.0" {
		t.Fatal(version.Tag("0.1.0"))
	}
}
