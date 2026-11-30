//go:build ignore

// Command testreport converts `go test -json` output into a JUnit XML report
// (consumed by CI test dashboards such as GitLab, Jenkins and GitHub test
// reporters) and a Markdown summary with per-package results, coverage,
// failure details and the slowest tests.
//
//	go test -json -cover ./... > test.json
//	go run scripts/dev/testreport/main.go -in test.json -junit junit.xml -md summary.md
//
// It exits 0 even when tests failed; the caller decides from go test's status.
package main

import (
	"bufio"
	"encoding/json"
	"encoding/xml"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

type event struct {
	Time    time.Time
	Action  string
	Package string
	Test    string
	Elapsed float64
	Output  string
	// ImportPath is set on Go 1.24+ "build-output"/"build-fail" events.
	ImportPath string
}

type testResult struct {
	name    string
	status  string // pass | fail | skip
	elapsed float64
	output  strings.Builder
}

type pkgResult struct {
	name     string
	status   string // pass | fail | skip (no test files)
	elapsed  float64
	coverage string
	tests    map[string]*testResult
	order    []string
	output   strings.Builder // package-level output (build errors, panics)
}

type slowTest struct {
	pkg, name string
	elapsed   float64
}

var coverageRe = regexp.MustCompile(`coverage: ([0-9.]+%|\[no statements\])`)

func main() {
	in := flag.String("in", "", "go test -json output file (default stdin)")
	junitPath := flag.String("junit", "", "write JUnit XML to this path")
	mdPath := flag.String("md", "", "write Markdown summary to this path (default stdout)")
	title := flag.String("title", "OpenTMD 单元测试报告", "report title")
	totalCov := flag.String("total-coverage", "", "aggregate coverage to show, e.g. 72.3%")
	flag.Parse()

	var src io.Reader = os.Stdin
	if *in != "" {
		f, err := os.Open(*in)
		if err != nil {
			fatal(err)
		}
		defer f.Close()
		src = f
	}

	pkgs, start, end, err := parse(src)
	if err != nil {
		fatal(err)
	}
	if len(pkgs) == 0 {
		fatal(fmt.Errorf("no go test -json events found"))
	}
	if *junitPath != "" {
		if err := writeJUnit(*junitPath, pkgs, start); err != nil {
			fatal(err)
		}
	}
	md := renderMarkdown(*title, *totalCov, pkgs, start, end)
	if *mdPath == "" {
		fmt.Print(md)
		return
	}
	if err := os.WriteFile(*mdPath, []byte(md), 0o644); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "testreport:", err)
	os.Exit(1)
}

func parse(src io.Reader) (map[string]*pkgResult, time.Time, time.Time, error) {
	pkgs := map[string]*pkgResult{}
	buildOut := map[string]*strings.Builder{}
	var start, end time.Time
	sc := bufio.NewScanner(src)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 || line[0] != '{' {
			continue // non-JSON noise such as "go: downloading ..."
		}
		var ev event
		if err := json.Unmarshal(line, &ev); err != nil {
			continue
		}
		if ev.Action == "build-output" && ev.ImportPath != "" {
			// "x/b [x/b.test]" -> "x/b"
			pkg, _, _ := strings.Cut(ev.ImportPath, " ")
			if buildOut[pkg] == nil {
				buildOut[pkg] = &strings.Builder{}
			}
			buildOut[pkg].WriteString(ev.Output)
			continue
		}
		if ev.Package == "" {
			continue
		}
		if !ev.Time.IsZero() {
			if start.IsZero() || ev.Time.Before(start) {
				start = ev.Time
			}
			if ev.Time.After(end) {
				end = ev.Time
			}
		}
		p := pkgs[ev.Package]
		if p == nil {
			p = &pkgResult{name: ev.Package, tests: map[string]*testResult{}}
			pkgs[ev.Package] = p
		}
		if ev.Test == "" {
			switch ev.Action {
			case "output":
				if m := coverageRe.FindStringSubmatch(ev.Output); m != nil {
					p.coverage = m[1]
				}
				if strings.Contains(ev.Output, "[no test files]") {
					p.status = "skip"
				}
				p.output.WriteString(ev.Output)
			case "pass", "fail", "skip":
				if !(ev.Action == "pass" && p.status == "skip") {
					p.status = ev.Action
				}
				p.elapsed = ev.Elapsed
			}
			continue
		}
		t := p.tests[ev.Test]
		if t == nil {
			t = &testResult{name: ev.Test}
			p.tests[ev.Test] = t
			p.order = append(p.order, ev.Test)
		}
		switch ev.Action {
		case "output":
			t.output.WriteString(ev.Output)
		case "pass", "fail", "skip":
			t.status = ev.Action
			t.elapsed = ev.Elapsed
		}
	}
	// With -coverprofile, packages without tests print "coverage: 0.0%"
	// instead of "[no test files]"; classify them by the absence of tests.
	for name, b := range buildOut {
		if p := pkgs[name]; p != nil {
			p.output.Reset()
			p.output.WriteString(b.String())
		}
	}
	for _, p := range pkgs {
		if p.status == "pass" && len(p.order) == 0 {
			p.status = "skip"
		}
	}
	return pkgs, start, end, sc.Err()
}

// ---------------------------------------------------------------- JUnit XML

type junitSuites struct {
	XMLName  xml.Name     `xml:"testsuites"`
	Name     string       `xml:"name,attr"`
	Tests    int          `xml:"tests,attr"`
	Failures int          `xml:"failures,attr"`
	Errors   int          `xml:"errors,attr"`
	Skipped  int          `xml:"skipped,attr"`
	Time     string       `xml:"time,attr"`
	Suites   []junitSuite `xml:"testsuite"`
}

type junitSuite struct {
	Name       string          `xml:"name,attr"`
	Tests      int             `xml:"tests,attr"`
	Failures   int             `xml:"failures,attr"`
	Errors     int             `xml:"errors,attr"`
	Skipped    int             `xml:"skipped,attr"`
	Time       string          `xml:"time,attr"`
	Timestamp  string          `xml:"timestamp,attr,omitempty"`
	Properties []junitProperty `xml:"properties>property,omitempty"`
	Cases      []junitCase     `xml:"testcase"`
}

type junitProperty struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

type junitCase struct {
	Name      string        `xml:"name,attr"`
	Classname string        `xml:"classname,attr"`
	Time      string        `xml:"time,attr"`
	Failure   *junitMessage `xml:"failure,omitempty"`
	Error     *junitMessage `xml:"error,omitempty"`
	Skipped   *junitMessage `xml:"skipped,omitempty"`
}

type junitMessage struct {
	Message string `xml:"message,attr"`
	Body    string `xml:",chardata"`
}

func writeJUnit(path string, pkgs map[string]*pkgResult, start time.Time) error {
	root := junitSuites{Name: "go test"}
	var total float64
	for _, name := range sortedNames(pkgs) {
		p := pkgs[name]
		s := junitSuite{Name: p.name, Time: secs(p.elapsed)}
		if !start.IsZero() {
			s.Timestamp = start.Format(time.RFC3339)
		}
		if p.coverage != "" {
			s.Properties = append(s.Properties, junitProperty{Name: "coverage", Value: p.coverage})
		}
		for _, tn := range p.order {
			t := p.tests[tn]
			c := junitCase{Name: t.name, Classname: p.name, Time: secs(t.elapsed)}
			switch t.status {
			case "fail":
				c.Failure = &junitMessage{Message: "Failed", Body: trimOutput(t.output.String())}
				s.Failures++
			case "skip":
				c.Skipped = &junitMessage{Message: skipReason(t.output.String())}
				s.Skipped++
			}
			s.Cases = append(s.Cases, c)
			s.Tests++
		}
		// A failing package with no failing test is a build error or a panic
		// outside any test: report it as a synthetic error case.
		if p.status == "fail" && s.Failures == 0 {
			s.Cases = append(s.Cases, junitCase{
				Name: "[package]", Classname: p.name, Time: secs(p.elapsed),
				Error: &junitMessage{Message: "package failed (build error or panic)", Body: trimOutput(p.output.String())},
			})
			s.Tests++
			s.Errors++
		}
		root.Tests += s.Tests
		root.Failures += s.Failures
		root.Errors += s.Errors
		root.Skipped += s.Skipped
		total += p.elapsed
		root.Suites = append(root.Suites, s)
	}
	root.Time = secs(total)
	out, err := xml.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append([]byte(xml.Header), append(out, '\n')...), 0o644)
}

// ---------------------------------------------------------------- Markdown

func renderMarkdown(title, totalCov string, pkgs map[string]*pkgResult, start, end time.Time) string {
	var (
		sb                          strings.Builder
		nPass, nFail, nSkip         int
		pkgPass, pkgFail, pkgNoTest int
		failPkgs                    []*pkgResult
		slow                        []slowTest
	)
	names := sortedNames(pkgs)
	for _, n := range names {
		p := pkgs[n]
		switch p.status {
		case "fail":
			pkgFail++
		case "skip":
			pkgNoTest++
		default:
			pkgPass++
		}
		failedTests := 0
		for _, tn := range p.order {
			t := p.tests[tn]
			if t.status == "fail" {
				failedTests++
			}
			if !topLevel(tn) {
				continue
			}
			switch t.status {
			case "pass":
				nPass++
			case "fail":
				nFail++
			case "skip":
				nSkip++
			}
			slow = append(slow, slowTest{short(p.name), tn, t.elapsed})
		}
		if p.status == "fail" && failedTests == 0 {
			failPkgs = append(failPkgs, p)
		}
	}
	verdict := "✅ 全部通过"
	if pkgFail > 0 {
		verdict = "❌ 存在失败"
	}

	fmt.Fprintf(&sb, "# %s\n\n", title)
	if !start.IsZero() {
		fmt.Fprintf(&sb, "- 执行时间：%s（墙钟耗时 %s）\n", start.Local().Format("2006-01-02 15:04:05"), end.Sub(start).Round(time.Millisecond))
	}
	fmt.Fprintf(&sb, "- 结论：**%s**\n", verdict)
	fmt.Fprintf(&sb, "- 包：%d 通过 / %d 失败 / %d 无测试（共 %d）\n", pkgPass, pkgFail, pkgNoTest, len(names))
	fmt.Fprintf(&sb, "- 顶层用例：%d 通过 / %d 失败 / %d 跳过（共 %d）\n", nPass, nFail, nSkip, nPass+nFail+nSkip)
	if totalCov != "" {
		fmt.Fprintf(&sb, "- 总语句覆盖率：**%s**\n", totalCov)
	}

	if nFail > 0 || len(failPkgs) > 0 {
		sb.WriteString("\n## 失败详情\n\n")
		for _, n := range names {
			p := pkgs[n]
			for _, tn := range p.order {
				t := p.tests[tn]
				// Report the deepest failing subtest only, not every parent.
				if t.status != "fail" || hasFailedChild(p, tn) {
					continue
				}
				fmt.Fprintf(&sb, "### `%s` · %s\n\n```text\n%s```\n\n", short(p.name), tn, trimOutput(t.output.String()))
			}
		}
		for _, p := range failPkgs {
			fmt.Fprintf(&sb, "### `%s`（包级失败：编译错误或测试外 panic）\n\n```text\n%s```\n\n", short(p.name), trimOutput(p.output.String()))
		}
	}

	sb.WriteString("\n## 分包结果\n\n| 包 | 结果 | 通过 | 失败 | 跳过 | 覆盖率 | 耗时 |\n|---|:-:|--:|--:|--:|--:|--:|\n")
	for _, n := range names {
		p := pkgs[n]
		var ps, pf, pk int
		for _, tn := range p.order {
			if !topLevel(tn) {
				continue
			}
			switch p.tests[tn].status {
			case "pass":
				ps++
			case "fail":
				pf++
			case "skip":
				pk++
			}
		}
		icon := map[string]string{"pass": "✅", "fail": "❌", "skip": "➖"}[p.status]
		if icon == "" {
			icon = "❔"
		}
		cov := p.coverage
		if cov == "" {
			cov = "—"
		}
		fmt.Fprintf(&sb, "| `%s` | %s | %d | %d | %d | %s | %.2fs |\n", short(p.name), icon, ps, pf, pk, cov, p.elapsed)
	}

	sort.SliceStable(slow, func(i, j int) bool { return slow[i].elapsed > slow[j].elapsed })
	if len(slow) > 10 {
		slow = slow[:10]
	}
	if len(slow) > 0 {
		sb.WriteString("\n## 最慢的 10 个用例\n\n| 包 | 用例 | 耗时 |\n|---|---|--:|\n")
		for _, s := range slow {
			fmt.Fprintf(&sb, "| `%s` | %s | %.2fs |\n", s.pkg, s.name, s.elapsed)
		}
	}
	return sb.String()
}

func topLevel(name string) bool { return !strings.Contains(name, "/") }

func hasFailedChild(p *pkgResult, parent string) bool {
	prefix := parent + "/"
	for _, tn := range p.order {
		if strings.HasPrefix(tn, prefix) && p.tests[tn].status == "fail" {
			return true
		}
	}
	return false
}

func skipReason(out string) string {
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "=== ") && !strings.HasPrefix(l, "--- SKIP") {
			return l
		}
	}
	return "skipped"
}

func trimOutput(s string) string {
	var keep []string
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, "=== RUN") || strings.HasPrefix(l, "=== PAUSE") || strings.HasPrefix(l, "=== CONT") {
			continue
		}
		keep = append(keep, l)
	}
	out := strings.Join(keep, "\n")
	const max = 4000
	if len(out) > max {
		out = "…\n" + out[len(out)-max:]
	}
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return out
}

func short(pkg string) string { return strings.TrimPrefix(pkg, "github.com/opentmd/opentmd-cli/") }

func secs(f float64) string { return fmt.Sprintf("%.3f", f) }

func sortedNames(pkgs map[string]*pkgResult) []string {
	names := make([]string, 0, len(pkgs))
	for n := range pkgs {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
