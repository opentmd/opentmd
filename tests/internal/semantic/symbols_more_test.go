package semantic

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeSrc(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestListSymbolsRegexPerLanguage(t *testing.T) {
	tests := []struct {
		lang string
		src  string
		want []Symbol
	}{
		{
			lang: "go",
			src: "package main\n" +
				"// comment\n" +
				"func Hello() {\n" +
				"}\n" +
				"func (w *Widget) Run(x int) {\n" +
				"}\n" +
				"type Widget struct {\n" +
				"const Max = 3\n" +
				"var debug = false\n",
			want: []Symbol{
				{"Hello", "func", 3, 4},
				{"Run", "func", 5, 6},
				{"Widget", "type", 7, 7},
				{"Max", "const", 8, 8},
				{"debug", "var", 9, 9},
			},
		},
		{
			lang: "rust",
			src: "pub fn open() {}\n" +
				"fn helper() {}\n" +
				"pub struct Config {\n" +
				"}\n" +
				"struct Inner;\n" +
				"pub enum Mode { A }\n" +
				"#[derive(Debug)]\n" +
				"impl<T> Wrapper {\n" +
				"}\n",
			want: []Symbol{
				{"open", "fn", 1, 1},
				{"helper", "fn", 2, 2},
				{"Config", "struct", 3, 4},
				{"Inner", "struct", 5, 5},
				{"Mode", "enum", 6, 7},
				{"Wrapper", "impl", 8, 9},
			},
		},
		{
			lang: "python",
			src: "import os\n" +
				"# comment\n" +
				"class Foo:\n" +
				"    def method(self):\n" +
				"        pass\n" +
				"def top(a):\n" +
				"    return a\n" +
				"async def fetch(url):\n" +
				"    pass\n",
			want: []Symbol{
				{"Foo", "class", 3, 3},
				{"method", "def", 4, 5},
				{"top", "def", 6, 7},
				{"fetch", "async def", 8, 9},
			},
		},
		{
			lang: "javascript",
			src: "function alpha(x) {\n" +
				"}\n" +
				"export const beta = () => 1;\n" +
				"class Gamma {\n" +
				"  async delta(a, b) {\n" +
				"  }\n" +
				"}\n",
			want: []Symbol{
				{"alpha", "function", 1, 2},
				{"beta", "const", 3, 3},
				{"Gamma", "class", 4, 4},
				{"delta", "method", 5, 7},
			},
		},
		{
			lang: "typescript",
			src:  "const x = 1\nfunction f() {\n}\n",
			want: []Symbol{
				{"x", "const", 1, 1},
				{"f", "function", 2, 3},
			},
		},
		{
			lang: "java",
			src: "package x;\n" +
				"public class Shop {\n" +
				"    private static int count(List<String> xs) {\n" +
				"        return 0;\n" +
				"    }\n" +
				"}\n" +
				"interface Api {\n" +
				"}\n",
			want: []Symbol{
				{"Shop", "class", 2, 2},
				{"count", "method", 3, 6},
				{"Api", "interface", 7, 8},
			},
		},
		{
			lang: "c",
			src: "#include <stdio.h>\n" +
				"struct point {\n" +
				"  int x;\n" +
				"};\n" +
				"static int add(int a, int b) {\n" +
				"  return a + b;\n" +
				"}\n" +
				"int decl(void);\n",
			want: []Symbol{
				{"point", "struct", 2, 4},
				{"add", "function", 5, 8},
			},
		},
		{
			lang: "cpp",
			src: "class Engine {\n" +
				"};\n" +
				"struct Part {};\n" +
				"std::vector<int> build(int n) {\n" +
				"}\n",
			want: []Symbol{
				{"Engine", "class", 1, 2},
				{"Part", "struct", 3, 3},
				{"build", "function", 4, 5},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.lang, func(t *testing.T) {
			got, err := listSymbolsRegex("f", []byte(tc.src), tc.lang)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("symbols mismatch\n got: %+v\nwant: %+v", got, tc.want)
			}
		})
	}
}

func TestListSymbolsRegexEdgeCases(t *testing.T) {
	if _, err := listSymbolsRegex("f.cs", []byte("class A {}"), "csharp"); err == nil ||
		!strings.Contains(err.Error(), "no symbol patterns for csharp") {
		t.Fatalf("unsupported lang err = %v", err)
	}

	got, err := listSymbolsRegex("f.go", []byte("package main\n\n// nothing here\n"), "go")
	if err != nil || got != nil {
		t.Fatalf("no symbols: got %+v, %v", got, err)
	}

	// A line longer than bufio.Scanner's default limit surfaces as an error.
	long := "func Big() {\n// " + strings.Repeat("x", 70*1024) + "\n}\n"
	if _, err := listSymbolsRegex("f.go", []byte(long), "go"); err == nil {
		t.Fatal("expected scanner error for over-long line")
	}
}

func TestDetectLanguage(t *testing.T) {
	cases := map[string]string{
		"a.go": "go", "a.rs": "rust", "a.py": "python",
		"a.js": "javascript", "a.JSX": "javascript", "a.mjs": "javascript", "a.cjs": "javascript",
		"a.ts": "typescript", "a.tsx": "typescript",
		"A.java": "java", "a.c": "c", "a.h": "c",
		"a.cpp": "cpp", "a.cc": "cpp", "a.cxx": "cpp", "a.hpp": "cpp", "a.hh": "cpp",
		"a.cs": "csharp", "a.php": "php",
		"README": "", "a.txt": "", "dir.go/file": "",
	}
	for path, want := range cases {
		if got := DetectLanguage(path); got != want {
			t.Errorf("DetectLanguage(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestSymbolsQueryFiles(t *testing.T) {
	cases := map[string]string{
		"tsx": "javascript.scm", "jsx": "javascript.scm",
		"c_sharp": "csharp.scm", "go": "go.scm", "python": "python.scm",
	}
	for lang, want := range cases {
		if got := queryLanguageFile(lang); got != want {
			t.Errorf("queryLanguageFile(%q) = %q, want %q", lang, got, want)
		}
	}
	for _, lang := range []string{"go", "rust", "python", "javascript", "typescript", "tsx", "java", "c", "cpp", "c_sharp", "php"} {
		q, err := symbolsQuery(lang)
		if err != nil || !strings.Contains(q, "@definition") {
			t.Errorf("symbolsQuery(%q) = %d bytes, err %v", lang, len(q), err)
		}
	}
	if _, err := symbolsQuery("cobol"); err == nil || !strings.Contains(err.Error(), `"cobol"`) {
		t.Fatalf("missing query err = %v", err)
	}
}

func TestListSymbolsTreeSitterUnsupported(t *testing.T) {
	if _, err := listSymbolsTreeSitter("notes.zzqq", []byte("hello")); err == nil {
		t.Fatal("expected error for unknown extension")
	}
}

func TestListSymbolsErrors(t *testing.T) {
	if _, err := ListSymbols(filepath.Join(t.TempDir(), "missing.go")); err == nil {
		t.Fatal("expected error for missing file")
	}
	path := writeSrc(t, "notes.zzqq", "func Hello() {}\n")
	if _, err := ListSymbols(path); err == nil || !strings.Contains(err.Error(), "unsupported language") {
		t.Fatalf("unsupported err = %v", err)
	}
}

func TestListSymbolsGoFileWithoutSymbols(t *testing.T) {
	path := writeSrc(t, "empty.go", "package main\n")
	syms, err := ListSymbols(path)
	if err != nil || len(syms) != 0 {
		t.Fatalf("got %+v, %v", syms, err)
	}
}

func TestListSymbolsMultiLanguageNames(t *testing.T) {
	tests := []struct {
		file string
		src  string
		want []string
	}{
		{"m.py", "class Foo:\n    def method(self):\n        pass\n\ndef top(a):\n    return a\n", []string{"Foo", "method", "top"}},
		{"m.rs", "pub struct Config {\n    a: i32,\n}\n\nfn helper() -> i32 {\n    1\n}\n", []string{"Config", "helper"}},
		{"m.js", "function alpha(x) {\n  return x;\n}\n\nclass Gamma {\n}\n", []string{"alpha", "Gamma"}},
		{"m.java", "public class Shop {\n    public int count() {\n        return 0;\n    }\n}\n", []string{"Shop", "count"}},
		{"m.c", "struct point {\n  int x;\n};\n\nint add(int a, int b) {\n  return a + b;\n}\n", []string{"add"}},
	}
	for _, tc := range tests {
		t.Run(tc.file, func(t *testing.T) {
			syms, err := ListSymbols(writeSrc(t, tc.file, tc.src))
			if err != nil {
				t.Fatal(err)
			}
			names := map[string]bool{}
			for _, s := range syms {
				names[s.Name] = true
				if s.StartLine < 1 || s.EndLine < s.StartLine {
					t.Errorf("bad range for %+v", s)
				}
			}
			for _, w := range tc.want {
				if !names[w] {
					t.Errorf("missing %q in %+v", w, syms)
				}
			}
			for i := 1; i < len(syms); i++ {
				if syms[i].StartLine < syms[i-1].StartLine {
					t.Errorf("symbols not sorted by line: %+v", syms)
				}
			}
		})
	}
}

func TestFormatSymbols(t *testing.T) {
	if got := FormatSymbols("x.go", nil); got != "no symbols found in x.go" {
		t.Fatalf("empty = %q", got)
	}
	got := FormatSymbols("x.go", []Symbol{
		{Name: "A", Kind: "func", StartLine: 1, EndLine: 3},
		{Name: "B", Kind: "type", StartLine: 5, EndLine: 5},
	})
	want := "Symbols in x.go:\n  func A @ L1-L3\n  type B @ L5-L5"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

const readSymbolSrc = "package main\n" + // 1
	"\n" + // 2
	"// Hello greets.\n" + // 3
	"func Hello() string {\n" + // 4
	"\treturn \"hi\"\n" + // 5
	"}\n" + // 6
	"\n" + // 7
	"func Other() {}\n" // 8

func TestReadSymbolWithContext(t *testing.T) {
	path := writeSrc(t, "main.go", readSymbolSrc)
	out, err := ReadSymbol(path, "Hello", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, " Hello in "+path+" (L4-L6, showing L3-L7):") {
		t.Fatalf("header missing:\n%s", out)
	}
	for _, want := range []string{"   3| // Hello greets.", "   4| func Hello() string {", "   7| "} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "   2| ") || strings.Contains(out, "   8| ") {
		t.Fatalf("context should be limited to 1 line:\n%s", out)
	}
}

func TestReadSymbolDefaultContextClamps(t *testing.T) {
	path := writeSrc(t, "main.go", readSymbolSrc)
	out, err := ReadSymbol(path, "Other", 0)
	if err != nil {
		t.Fatal(err)
	}
	// Default context is 8 lines, clamped to the file boundaries.
	if !strings.Contains(out, "showing L1-L9)") {
		t.Fatalf("unexpected header:\n%s", out)
	}
	if !strings.Contains(out, "   1| package main") || !strings.Contains(out, "   8| func Other() {}") {
		t.Fatalf("missing lines:\n%s", out)
	}
}

func TestReadSymbolErrors(t *testing.T) {
	path := writeSrc(t, "main.go", readSymbolSrc)
	if _, err := ReadSymbol(path, "Nope", 2); err == nil || !strings.Contains(err.Error(), `symbol "Nope" not found`) {
		t.Fatalf("missing symbol err = %v", err)
	}
	if _, err := ReadSymbol(filepath.Join(t.TempDir(), "gone.go"), "Hello", 2); err == nil {
		t.Fatal("expected error for missing file")
	}
}

// Regression: control statements such as "if (x) {" were reported as methods.
func TestListSymbolsRegexSkipsControlKeywords(t *testing.T) {
	src := "class A {\n  run(x) {\n    if (x) {\n    }\n    for (;;) {\n    }\n    while (x) {\n    }\n  }\n}\n"
	got, err := listSymbolsRegex("a.js", []byte(src), "javascript")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range got {
		names = append(names, s.Kind+":"+s.Name)
	}
	if strings.Join(names, ",") != "class:A,method:run" {
		t.Fatalf("symbols = %v", names)
	}
}
