package tool

import (
	"fmt"
	"sort"
	"strings"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
	tsgrep "github.com/odvcencio/gotreesitter/grep"
)

// The bundled structural-search engine parses a pattern as a standalone
// snippet. Some grammars (notably Go) cannot parse a bare expression or
// statement, so the compiled query degenerates into ERROR nodes and never
// matches. wrappedPattern works around that by embedding the pattern in a
// small host snippet, locating the pattern node in the host tree and matching
// that node against candidate nodes directly.

type wrappedPattern struct {
	lang *gotreesitter.Language
	tree *gotreesitter.Tree
	node *gotreesitter.Node
	src  []byte
	vars map[string]*tsgrep.MetaVar
}

type astBindings map[string]string

type astMatch struct {
	start    uint32
	end      uint32
	bindings astBindings
}

func (p *wrappedPattern) Close() {
	if p != nil && p.tree != nil {
		p.tree.Release()
		p.tree = nil
	}
}

// hostWrappers returns candidate host snippets for a language, in the order
// they should be tried. The %s placeholder receives the preprocessed pattern.
func hostWrappers(langName string) []string {
	switch langName {
	case "go":
		return []string{
			"package p\n\n%s\n",
			"package p\n\nfunc _() {\n%s\n}\n",
			"package p\n\nvar _ = %s\n",
		}
	case "rust":
		return []string{"%s", "fn _() {\n%s\n}\n"}
	case "python":
		return []string{"%s", "def _():\n    %s\n", "_ = %s\n"}
	case "javascript", "typescript":
		return []string{"%s", "function _() {\n%s\n}\n", "const _ = %s;\n"}
	case "c", "cpp", "java", "csharp":
		return []string{"%s", "void _() {\n%s\n}\n"}
	default:
		return []string{"%s"}
	}
}

func compileWrappedPattern(langName, pattern string) (*wrappedPattern, error) {
	entry := grammars.DetectLanguageByName(langName)
	if entry == nil {
		return nil, fmt.Errorf("unsupported language %q", langName)
	}
	lang := entry.Language()
	pre, vars, err := tsgrep.Preprocess(pattern)
	if err != nil {
		return nil, err
	}

	for _, tmpl := range hostWrappers(langName) {
		host := fmt.Sprintf(tmpl, pre)
		offset := strings.Index(host, pre)
		if offset < 0 {
			continue
		}
		src := []byte(host)
		parser := gotreesitter.NewParser(lang)
		tree, err := parser.Parse(src)
		if err != nil {
			continue
		}
		node := smallestSpanning(tree.RootNode(), uint32(offset), uint32(offset+len(pre)))
		if node == nil {
			tree.Release()
			continue
		}
		return &wrappedPattern{lang: lang, tree: tree, node: node, src: src, vars: vars}, nil
	}
	return nil, fmt.Errorf("pattern could not be embedded in a %s host snippet", langName)
}

// smallestSpanning returns the deepest error-free node covering [start,end).
func smallestSpanning(n *gotreesitter.Node, start, end uint32) *gotreesitter.Node {
	if n == nil || n.StartByte() > start || n.EndByte() < end {
		return nil
	}
	if n.HasError() || n.IsError() || n.IsMissing() {
		return nil
	}
	best := n
	for i := 0; i < n.NamedChildCount(); i++ {
		if c := smallestSpanning(n.NamedChild(i), start, end); c != nil {
			best = c
		}
	}
	return best
}

// matchNode reports whether node matches the pattern, filling binds.
func (p *wrappedPattern) matchNode(pat, node *gotreesitter.Node, src []byte, binds astBindings) bool {
	if pat == nil || node == nil {
		return false
	}
	if v := p.metavarFor(pat); v != nil && !v.Variadic {
		if v.Wildcard || v.Name == "_" {
			return true
		}
		if v.TypeConstraint != "" && node.Type(p.lang) != v.TypeConstraint {
			return false
		}
		text := node.Text(src)
		if prev, ok := binds[v.Name]; ok {
			return prev == text
		}
		binds[v.Name] = text
		return true
	}
	if pat.Type(p.lang) != node.Type(p.lang) {
		return false
	}
	patChildren := p.sigChildren(pat)
	nodeChildren := p.sigChildren(node)
	// Leaf nodes carry their identity in the token text (identifiers, literal
	// values, field names), so compare it directly.
	if len(patChildren) == 0 && len(nodeChildren) == 0 {
		return strings.TrimSpace(pat.Text(p.src)) == strings.TrimSpace(node.Text(src))
	}
	return p.matchChildren(patChildren, nodeChildren, src, binds)
}

func (p *wrappedPattern) matchChildren(pat, node []*gotreesitter.Node, src []byte, binds astBindings) bool {
	if len(pat) == 0 {
		return len(node) == 0
	}
	head := pat[0]
	if v := p.metavarFor(head); v != nil && v.Variadic {
		for k := 0; k <= len(node); k++ {
			trial := cloneBindings(binds)
			text := joinNodeText(node[:k], src)
			if !v.Wildcard && v.Name != "_" {
				if prev, ok := trial[v.Name]; ok && prev != text {
					continue
				}
				trial[v.Name] = text
			}
			if p.matchChildren(pat[1:], node[k:], src, trial) {
				for k2, v2 := range trial {
					binds[k2] = v2
				}
				return true
			}
		}
		return false
	}
	if len(node) == 0 {
		return false
	}
	if head.IsNamed() {
		if !p.matchNode(head, node[0], src, binds) {
			return false
		}
	} else if strings.TrimSpace(head.Text(p.src)) != strings.TrimSpace(node[0].Text(src)) {
		return false
	}
	return p.matchChildren(pat[1:], node[1:], src, binds)
}

// sigChildren returns the children that participate in matching, dropping
// comments and other extras.
func (p *wrappedPattern) sigChildren(n *gotreesitter.Node) []*gotreesitter.Node {
	out := make([]*gotreesitter.Node, 0, n.ChildCount())
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if c == nil || c.IsExtra() {
			continue
		}
		out = append(out, c)
	}
	return out
}

func (p *wrappedPattern) metavarFor(n *gotreesitter.Node) *tsgrep.MetaVar {
	return p.vars[strings.TrimSpace(n.Text(p.src))]
}

func cloneBindings(b astBindings) astBindings {
	out := make(astBindings, len(b))
	for k, v := range b {
		out[k] = v
	}
	return out
}

func joinNodeText(nodes []*gotreesitter.Node, src []byte) string {
	if len(nodes) == 0 {
		return ""
	}
	start := nodes[0].StartByte()
	end := nodes[len(nodes)-1].EndByte()
	if int(end) > len(src) {
		end = uint32(len(src))
	}
	return string(src[start:end])
}

// searchTree walks a parsed tree and returns structural matches.
func (p *wrappedPattern) searchTree(root *gotreesitter.Node, src []byte, limit int) []astMatch {
	var out []astMatch
	var walk func(n *gotreesitter.Node)
	walk = func(n *gotreesitter.Node) {
		if n == nil || len(out) >= limit {
			return
		}
		if !n.HasError() && !n.IsError() && !n.IsMissing() {
			binds := astBindings{}
			if p.matchNode(p.node, n, src, binds) {
				out = append(out, astMatch{start: n.StartByte(), end: n.EndByte(), bindings: binds})
				return
			}
		}
		for i := 0; i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i))
		}
	}
	walk(root)
	return out
}

// substituteTemplate expands $NAME / $$$NAME references in a rewrite template.
func substituteTemplate(template string, binds astBindings) string {
	names := make([]string, 0, len(binds))
	for name := range binds {
		names = append(names, name)
	}
	// Longer names first so $FOO does not clobber $FOOBAR.
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	out := template
	for _, name := range names {
		out = strings.ReplaceAll(out, "$$$"+name, binds[name])
		out = strings.ReplaceAll(out, "$"+name, binds[name])
	}
	return out
}
