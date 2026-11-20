package outline

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strings"

	indexplugin "github.com/cunninghamcard-bit/attention/native/plugins/index"
)

const codeMaxBytes = 1 << 20

var (
	reRustType = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?(?:unsafe\s+)?(struct|enum|trait|mod)\s+([A-Za-z_][A-Za-z0-9_]*)`)
	reRustImpl = regexp.MustCompile(`^(?:unsafe\s+)?impl(?:<[^>]*>)?\s+(.+?)\s*(?:\{|where\b)`)
	reRustFn   = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?(?:default\s+)?(?:const\s+)?(?:async\s+)?(?:unsafe\s+)?(?:extern\s+"[^"]*"\s+)?fn\s+([A-Za-z_][A-Za-z0-9_]*)`)

	rePyClass = regexp.MustCompile(`^class\s+([A-Za-z_][A-Za-z0-9_]*)`)
	rePyDef   = regexp.MustCompile(`^(?:async\s+)?def\s+([A-Za-z_][A-Za-z0-9_]*)`)

	reTSType   = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:declare\s+)?(?:abstract\s+)?(class|interface|type|enum)\s+([A-Za-z_$][A-Za-z0-9_$]*)`)
	reTSFunc   = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s*\*?\s*([A-Za-z_$][A-Za-z0-9_$]*)`)
	reTSArrow  = regexp.MustCompile(`^(?:export\s+)?(?:const|let|var)\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*(?::[^=]+)?=\s*(?:async\s+)?(?:\([^)]*\)|[A-Za-z_$][A-Za-z0-9_$]*)\s*=>`)
	reTSMethod = regexp.MustCompile(`^(?:(?:public|private|protected|static|readonly|override|abstract|async|get|set)\s+)*([A-Za-z_$][A-Za-z0-9_$]*)\s*(?:<[^>]*>)?\s*\([^)]*\)\s*(?::\s*[^={]+)?\{`)

	tsMethodKeywords = map[string]bool{
		"if": true, "for": true, "while": true, "switch": true, "catch": true, "return": true, "else": true,
	}
)

// isCodeFile reports whether path has a language extension supported by the
// lightweight code-symbol outline extractor.
func isCodeFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go", ".rs", ".py", ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs":
		return true
	}
	return false
}

// extractCodeSymbols returns 0-based line headings for Go, Rust, Python, and
// TypeScript/JavaScript source files without requiring an LSP server.
func extractCodeSymbols(path, src string) []indexplugin.Heading {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return extractGoSymbols(path, src)
	case ".rs":
		return extractRustSymbols(src)
	case ".py":
		return extractPythonSymbols(src)
	case ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs":
		return extractTSSymbols(src)
	default:
		return nil
	}
}

func extractGoSymbols(path, src string) []indexplugin.Heading {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, 0)
	if file == nil && err != nil {
		return nil
	}
	var out []indexplugin.Heading
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok != token.TYPE {
				continue
			}
			for _, spec := range d.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				kind := "type"
				switch ts.Type.(type) {
				case *ast.StructType:
					kind = "struct"
				case *ast.InterfaceType:
					kind = "interface"
				}
				line := fset.Position(ts.Pos()).Line - 1
				out = append(out, indexplugin.Heading{
					Heading: kind + " " + ts.Name.Name,
					Level:   1,
					Line:    max(line, 0),
				})
			}
		case *ast.FuncDecl:
			line := fset.Position(d.Pos()).Line - 1
			if d.Recv != nil && len(d.Recv.List) > 0 {
				recv := goReceiverName(d.Recv.List[0].Type)
				out = append(out, indexplugin.Heading{
					Heading: fmt.Sprintf("(%s) %s", recv, d.Name.Name),
					Level:   2,
					Line:    max(line, 0),
				})
			} else {
				out = append(out, indexplugin.Heading{
					Heading: "func " + d.Name.Name,
					Level:   1,
					Line:    max(line, 0),
				})
			}
		}
	}
	return out
}

func goReceiverName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return "*" + goReceiverName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return goReceiverName(t.X)
	case *ast.IndexListExpr:
		return goReceiverName(t.X)
	default:
		return ""
	}
}

func extractRustSymbols(src string) []indexplugin.Heading {
	var out []indexplugin.Heading
	for i, raw := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		indented := leadingSpace(raw) > 0
		switch {
		case reRustType.MatchString(trimmed):
			m := reRustType.FindStringSubmatch(trimmed)
			level := 1
			if indented {
				level = 2
			}
			out = append(out, indexplugin.Heading{Heading: m[1] + " " + m[2], Level: level, Line: i})
		case reRustImpl.MatchString(trimmed):
			m := reRustImpl.FindStringSubmatch(trimmed)
			out = append(out, indexplugin.Heading{Heading: "impl " + strings.TrimSpace(m[1]), Level: 1, Line: i})
		case reRustFn.MatchString(trimmed):
			m := reRustFn.FindStringSubmatch(trimmed)
			level := 1
			if indented {
				level = 2
			}
			out = append(out, indexplugin.Heading{Heading: "fn " + m[1], Level: level, Line: i})
		}
	}
	return out
}

func extractPythonSymbols(src string) []indexplugin.Heading {
	var out []indexplugin.Heading
	for i, raw := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indented := leadingSpace(raw) > 0
		switch {
		case rePyClass.MatchString(trimmed):
			m := rePyClass.FindStringSubmatch(trimmed)
			level := 1
			if indented {
				level = 2
			}
			out = append(out, indexplugin.Heading{Heading: "class " + m[1], Level: level, Line: i})
		case rePyDef.MatchString(trimmed):
			m := rePyDef.FindStringSubmatch(trimmed)
			level := 1
			if indented {
				level = 2
			}
			out = append(out, indexplugin.Heading{Heading: "def " + m[1], Level: level, Line: i})
		}
	}
	return out
}

func extractTSSymbols(src string) []indexplugin.Heading {
	var out []indexplugin.Heading
	for i, raw := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") {
			continue
		}
		indented := leadingSpace(raw) > 0
		switch {
		case reTSType.MatchString(trimmed):
			m := reTSType.FindStringSubmatch(trimmed)
			out = append(out, indexplugin.Heading{Heading: m[1] + " " + m[2], Level: 1, Line: i})
		case reTSFunc.MatchString(trimmed):
			m := reTSFunc.FindStringSubmatch(trimmed)
			level := 1
			if indented {
				level = 2
			}
			out = append(out, indexplugin.Heading{Heading: "fn " + m[1], Level: level, Line: i})
		case !indented && reTSArrow.MatchString(trimmed):
			m := reTSArrow.FindStringSubmatch(trimmed)
			out = append(out, indexplugin.Heading{Heading: "fn " + m[1], Level: 1, Line: i})
		case indented && reTSMethod.MatchString(trimmed):
			m := reTSMethod.FindStringSubmatch(trimmed)
			if !tsMethodKeywords[m[1]] {
				out = append(out, indexplugin.Heading{Heading: m[1] + "()", Level: 2, Line: i})
			}
		}
	}
	return out
}

func leadingSpace(line string) int {
	n := 0
	for _, r := range line {
		if r == ' ' || r == '\t' {
			n++
		} else {
			break
		}
	}
	return n
}
