package trust

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

// setupHome points HOME at a fresh temp dir and creates ~/.opentmd, which the
// CLI creates at startup before trust is consulted.
func setupHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".opentmd"), 0o755); err != nil {
		t.Fatal(err)
	}
	return home
}

func storeFilePath(home string) string {
	return filepath.Join(home, ".opentmd", "trusted-workspaces.json")
}

func readStore(t *testing.T, home string) storeFile {
	t.Helper()
	data, err := os.ReadFile(storeFilePath(home))
	if err != nil {
		t.Fatalf("read store: %v", err)
	}
	var sf storeFile
	if err := json.Unmarshal(data, &sf); err != nil {
		t.Fatalf("parse store: %v", err)
	}
	return sf
}

func mustTrusted(t *testing.T, dir string, want bool) {
	t.Helper()
	got, err := IsTrusted(dir)
	if err != nil {
		t.Fatalf("IsTrusted(%s): %v", dir, err)
	}
	if got != want {
		t.Errorf("IsTrusted(%s) = %v, want %v", dir, got, want)
	}
}

// withStdio replaces os.Stdin with a regular file holding input (never a TTY)
// and silences os.Stderr for the duration of the test.
func withStdio(t *testing.T, input string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	oldIn, oldErr := os.Stdin, os.Stderr
	os.Stdin, os.Stderr = in, devNull
	t.Cleanup(func() {
		os.Stdin, os.Stderr = oldIn, oldErr
		_ = in.Close()
		_ = devNull.Close()
	})
}

func TestTrustStore(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	// config.Dir() -> ~/.opentmd
	home := dir
	_ = os.MkdirAll(filepath.Join(home, ".opentmd"), 0o755)

	ws := filepath.Join(dir, "project")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	ok, err := IsTrusted(ws)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("expected untrusted workspace")
	}

	if err := Trust(ws); err != nil {
		t.Fatal(err)
	}
	ok, err = IsTrusted(ws)
	if err != nil || !ok {
		t.Fatalf("expected trusted, ok=%v err=%v", ok, err)
	}

	if err := Untrust(ws); err != nil {
		t.Fatal(err)
	}
	ok, err = IsTrusted(ws)
	if err != nil || ok {
		t.Fatalf("expected untrusted after revoke, ok=%v err=%v", ok, err)
	}
}

func TestResolveSkipAndAutoTrust(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	_ = os.MkdirAll(filepath.Join(dir, ".opentmd"), 0o755)
	ws := filepath.Join(dir, "repo")
	_ = os.MkdirAll(ws, 0o755)

	trusted, need, err := Resolve(ws, Options{Skip: true})
	if err != nil || !trusted || need {
		t.Fatalf("skip: trusted=%v need=%v err=%v", trusted, need, err)
	}

	trusted, need, err = Resolve(ws, Options{AutoTrust: true})
	if err != nil || !trusted || need {
		t.Fatalf("auto trust: trusted=%v need=%v err=%v", trusted, need, err)
	}
	ok, _ := IsTrusted(ws)
	if !ok {
		t.Fatal("auto trust should persist")
	}
}

func TestNormalize(t *testing.T) {
	if _, err := Normalize(""); err == nil {
		t.Error("Normalize(\"\") should fail")
	}

	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	type normCase struct{ in, want string }
	tests := []normCase{
		{"proj", filepath.Join(wd, "proj")},
		{"sub/../proj", filepath.Join(wd, "proj")},
		{"./proj/", filepath.Join(wd, "proj")},
		{".", wd},
	}
	if runtime.GOOS != "windows" {
		tests = append(tests,
			normCase{"/a/b/../c/", "/a/c"},
			normCase{"/a//b/./", "/a/b"},
			normCase{"/", "/"},
		)
	}
	for _, tc := range tests {
		got, err := Normalize(tc.in)
		if err != nil {
			t.Errorf("Normalize(%q): %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTrustMatchesEquivalentSpellings(t *testing.T) {
	home := setupHome(t)
	// Resolve symlinks in the temp dir so os.Getwd (used for relative paths)
	// agrees with the spelling we store.
	base, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(base, "proj")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	sep := string(filepath.Separator)
	if err := Trust(ws + sep); err != nil {
		t.Fatal(err)
	}
	mustTrusted(t, ws, true)
	mustTrusted(t, ws+sep+"sub"+sep+"..", true)
	mustTrusted(t, ws+sep+"."+sep, true)

	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(base); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(oldWD); err != nil {
			t.Errorf("restore cwd: %v", err)
		}
	})
	mustTrusted(t, "proj", true)
	mustTrusted(t, "."+sep+"proj"+sep, true)
	mustTrusted(t, ".", false)

	if sf := readStore(t, home); len(sf.Workspaces) != 1 || sf.Workspaces[0] != ws {
		t.Errorf("store should hold one normalized path, got %v", sf.Workspaces)
	}
}

func TestTrustIsExactNotHierarchical(t *testing.T) {
	home := setupHome(t)
	parent := filepath.Join(home, "parent")
	child := filepath.Join(parent, "child")
	sibling := filepath.Join(home, "parent2")

	if err := Trust(parent); err != nil {
		t.Fatal(err)
	}
	mustTrusted(t, parent, true)
	// Trusting a directory does not extend to sub-directories, prefix-sharing
	// siblings, or ancestors.
	mustTrusted(t, child, false)
	mustTrusted(t, sibling, false)
	mustTrusted(t, home, false)

	if err := Untrust(parent); err != nil {
		t.Fatal(err)
	}
	if err := Trust(child); err != nil {
		t.Fatal(err)
	}
	mustTrusted(t, child, true)
	mustTrusted(t, parent, false)
}

func TestTrustIsIdempotentAndPersisted(t *testing.T) {
	home := setupHome(t)
	a := filepath.Join(home, "a")
	b := filepath.Join(home, "b")

	for _, p := range []string{a, a + string(filepath.Separator), b, a} {
		if err := Trust(p); err != nil {
			t.Fatalf("Trust(%s): %v", p, err)
		}
	}
	sf := readStore(t, home)
	if len(sf.Workspaces) != 2 || sf.Workspaces[0] != a || sf.Workspaces[1] != b {
		t.Errorf("workspaces = %v, want [%s %s] in insertion order", sf.Workspaces, a, b)
	}

	raw, err := os.ReadFile(storeFilePath(home))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(raw), "\n") || !strings.Contains(string(raw), `"workspaces"`) {
		t.Errorf("unexpected store encoding: %q", raw)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(storeFilePath(home))
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("store permissions = %o, want 600", perm)
		}
	}
}

func TestUntrust(t *testing.T) {
	home := setupHome(t)
	a, b, c := filepath.Join(home, "a"), filepath.Join(home, "b"), filepath.Join(home, "c")

	// No store yet: Untrust is a no-op and must not create the file.
	if err := Untrust(a); err != nil {
		t.Fatalf("Untrust on empty store: %v", err)
	}
	if _, err := os.Stat(storeFilePath(home)); !os.IsNotExist(err) {
		t.Errorf("store should not be created by a no-op Untrust (stat err = %v)", err)
	}

	for _, p := range []string{a, b, c} {
		if err := Trust(p); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.ReadFile(storeFilePath(home))
	if err != nil {
		t.Fatal(err)
	}
	if err := Untrust(filepath.Join(home, "unknown")); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(storeFilePath(home))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Error("untrusting an unknown path should not rewrite the store")
	}

	if err := Untrust(b + string(filepath.Separator)); err != nil {
		t.Fatal(err)
	}
	if sf := readStore(t, home); len(sf.Workspaces) != 2 || sf.Workspaces[0] != a || sf.Workspaces[1] != c {
		t.Errorf("after removing b: %v", sf.Workspaces)
	}

	for _, p := range []string{a, c} {
		if err := Untrust(p); err != nil {
			t.Fatal(err)
		}
	}
	mustTrusted(t, a, false)
	mustTrusted(t, c, false)
}

func TestResolveUntrustedNeedsPrompt(t *testing.T) {
	home := setupHome(t)
	ws := filepath.Join(home, "repo")

	trusted, need, err := Resolve(ws, Options{})
	if err != nil || trusted || !need {
		t.Fatalf("untrusted: trusted=%v need=%v err=%v", trusted, need, err)
	}
	if err := Trust(ws); err != nil {
		t.Fatal(err)
	}
	trusted, need, err = Resolve(ws, Options{})
	if err != nil || !trusted || need {
		t.Fatalf("trusted: trusted=%v need=%v err=%v", trusted, need, err)
	}
}

func TestEmptyWorkspaceRejected(t *testing.T) {
	setupHome(t)
	if _, err := IsTrusted(""); err == nil {
		t.Error("IsTrusted(\"\") should fail")
	}
	if err := Trust(""); err == nil {
		t.Error("Trust(\"\") should fail")
	}
	if err := Untrust(""); err == nil {
		t.Error("Untrust(\"\") should fail")
	}
	if _, _, err := Resolve("", Options{}); err == nil {
		t.Error("Resolve(\"\") should fail")
	}
	if _, _, err := Resolve("", Options{AutoTrust: true}); err == nil {
		t.Error("Resolve(\"\", AutoTrust) should fail")
	}
	// Skip short-circuits before any path handling.
	if trusted, need, err := Resolve("", Options{Skip: true}); err != nil || !trusted || need {
		t.Errorf("Resolve(\"\", Skip) = %v %v %v", trusted, need, err)
	}
}

func TestBrokenStoreSurfacesErrors(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, path string)
		wantErr string
	}{
		{"corrupt json", func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "parse trust store"},
		{"store path is a directory", func(t *testing.T, path string) {
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
		}, "read trust store"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home := setupHome(t)
			tc.setup(t, storeFilePath(home))
			ws := filepath.Join(home, "ws")

			check := func(op string, err error) {
				t.Helper()
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("%s: err = %v, want %q", op, err, tc.wantErr)
				}
			}
			_, err := IsTrusted(ws)
			check("IsTrusted", err)
			check("Trust", Trust(ws))
			check("Untrust", Untrust(ws))
			_, _, err = Resolve(ws, Options{})
			check("Resolve", err)
			_, _, err = Resolve(ws, Options{AutoTrust: true})
			check("Resolve(AutoTrust)", err)

			withStdio(t, "")
			check("EnsureTerminal", EnsureTerminal(ws, Options{}))
			if err := EnsureTerminal(ws, Options{Skip: true}); err != nil {
				t.Errorf("Skip must bypass the store: %v", err)
			}
		})
	}
}

func TestHomeUnresolvable(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "plan9" {
		t.Skip("os.UserHomeDir does not use $HOME here")
	}
	t.Setenv("HOME", "")
	ws := t.TempDir()
	if _, err := IsTrusted(ws); err == nil {
		t.Error("IsTrusted should fail without a home dir")
	}
	if err := Trust(ws); err == nil {
		t.Error("Trust should fail without a home dir")
	}
	if err := Untrust(ws); err == nil {
		t.Error("Untrust should fail without a home dir")
	}
}

func TestConcurrentTrustDoesNotLoseUpdates(t *testing.T) {
	home := setupHome(t)
	const n = 16
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := Trust(filepath.Join(home, fmt.Sprintf("ws-%02d", i))); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("Trust: %v", err)
	}
	if sf := readStore(t, home); len(sf.Workspaces) != n {
		t.Errorf("store has %d workspaces, want %d", len(sf.Workspaces), n)
	}
}

// ---------------------------------------------------------------------------
// prompt

func TestReadKey(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"\n\r", []string{"enter", "enter"}},
		{"aAqQ", []string{"a", "a", "q", "q"}},
		{"\x03\x04", []string{"q", "q"}},
		{"\x1b[A\x1b[B", []string{"up", "down"}},
		{"jkz", []string{"down", "up", "z"}},
		// A lone ESC (or unknown sequence) maps to quit and leaves the rest unread.
		{"\x1b", []string{"q"}},
		{"\x1b[Cx", []string{"q", "[", "C", "x"}},
	}
	for _, tc := range tests {
		r := bufio.NewReader(strings.NewReader(tc.in))
		var got []string
		for {
			k, err := readKey(r)
			if err != nil {
				if !errors.Is(err, io.EOF) {
					t.Errorf("readKey(%q): unexpected error %v", tc.in, err)
				}
				break
			}
			got = append(got, k)
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("readKey(%q) sequence = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPadLine(t *testing.T) {
	tests := []struct {
		s     string
		width int
		want  string
	}{
		{"ab", 5, "ab   "},
		{"", 3, "   "},
		{"abcde", 5, "abcde"},
		{"abcdef", 5, "abcd…"},
		{"/项目/目录", 8, "/项目/… "}, // wide rune never split; padded to width
		{"/项目", 7, "/项目  "},
		{"abcdefgh", 5, "abcd…"},
		{"abc", 1, "a"},
		{"abc", 0, ""},
	}
	for _, tc := range tests {
		if got := padLine(tc.s, tc.width); got != tc.want {
			t.Errorf("padLine(%q, %d) = %q, want %q", tc.s, tc.width, got, tc.want)
		}
	}
}

func TestRenderPromptBox(t *testing.T) {
	box := renderPromptBox("/work/proj", 0)
	if !strings.HasSuffix(box, "\n") {
		t.Error("box should end with newline")
	}
	lines := strings.Split(strings.TrimSuffix(box, "\n"), "\n")
	if len(lines) != 15 {
		t.Fatalf("box has %d lines, want 15:\n%s", len(lines), box)
	}
	if !strings.HasPrefix(lines[0], "  ╭") || !strings.HasPrefix(lines[len(lines)-1], "  ╰") {
		t.Error("missing top/bottom border")
	}
	for i, line := range lines {
		// Lines whose payload is pure ASCII must line up with the border.
		if strings.ContainsAny(line, "⚠▶") {
			continue
		}
		if n := utf8.RuneCountInString(line); n != 74 {
			t.Errorf("line %d has %d runes, want 74: %q", i, n, line)
		}
	}
	for _, want := range []string{"/work/proj", "▶ [a] Trust this workspace", "    [q] Quit"} {
		if !strings.Contains(box, want) {
			t.Errorf("box missing %q", want)
		}
	}

	quit := renderPromptBox("/work/proj", 1)
	if !strings.Contains(quit, "▶ [q] Quit") || strings.Contains(quit, "▶ [a]") {
		t.Errorf("selected=1 should highlight quit only:\n%s", quit)
	}

	long := strings.Repeat("x", 200)
	if b := renderPromptBox(long, 0); strings.Contains(b, long) || !strings.Contains(b, "…") {
		t.Error("long paths should be truncated with an ellipsis")
	}
}

func TestPromptTerminal(t *testing.T) {
	tests := []struct {
		in      string
		wantErr error
		trusted bool
	}{
		{"a", nil, true},
		{"A", nil, true},
		{"\n", nil, true},
		{"\r\n", nil, true},
		{"jk\x1b[Bxa", nil, true},
		{"q", ErrDeclined, false},
		{"\x03", ErrDeclined, false},
		{"\x1b", ErrDeclined, false},
		{"zzz", io.EOF, false},
		{"", io.EOF, false},
	}
	for _, tc := range tests {
		t.Run(fmt.Sprintf("%q", tc.in), func(t *testing.T) {
			home := setupHome(t)
			ws := filepath.Join(home, "ws")
			withStdio(t, tc.in)

			err := promptTerminal(ws)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("promptTerminal err = %v, want %v", err, tc.wantErr)
			}
			mustTrusted(t, ws, tc.trusted)
		})
	}
}

func TestEnsureTerminal(t *testing.T) {
	t.Run("skip does not persist", func(t *testing.T) {
		home := setupHome(t)
		ws := filepath.Join(home, "ws")
		withStdio(t, "")
		if err := EnsureTerminal(ws, Options{Skip: true}); err != nil {
			t.Fatal(err)
		}
		mustTrusted(t, ws, false)
	})

	t.Run("auto trust persists", func(t *testing.T) {
		home := setupHome(t)
		ws := filepath.Join(home, "ws")
		withStdio(t, "")
		if err := EnsureTerminal(ws, Options{AutoTrust: true}); err != nil {
			t.Fatal(err)
		}
		mustTrusted(t, ws, true)
	})

	t.Run("already trusted", func(t *testing.T) {
		home := setupHome(t)
		ws := filepath.Join(home, "ws")
		if err := Trust(ws); err != nil {
			t.Fatal(err)
		}
		withStdio(t, "")
		if err := EnsureTerminal(ws, Options{}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("untrusted without tty fails closed", func(t *testing.T) {
		home := setupHome(t)
		ws := filepath.Join(home, "ws")
		// Input that would trust the workspace must be ignored when stdin is not a TTY.
		withStdio(t, "a\n")
		err := EnsureTerminal(ws, Options{})
		if err == nil || !strings.Contains(err.Error(), "workspace not trusted") || !strings.Contains(err.Error(), ws) {
			t.Fatalf("err = %v", err)
		}
		mustTrusted(t, ws, false)
	})
}

// Regression: Trust failed when ~/.opentmd did not exist yet.
func TestTrustCreatesMissingConfigDir(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	if err := Trust(ws); err != nil {
		t.Fatalf("Trust: %v", err)
	}
	if ok, err := IsTrusted(ws); err != nil || !ok {
		t.Fatalf("IsTrusted = %v, %v", ok, err)
	}
}
