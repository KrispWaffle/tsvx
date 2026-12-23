package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"

	"github.com/microsoft/TypeScript/tsc/internal/ast"
	"github.com/microsoft/TypeScript/tsc/internal/core"
	"github.com/microsoft/TypeScript/tsc/internal/diagnostics"
	"github.com/microsoft/TypeScript/tsc/internal/scanner"
)

func hasValue(k ast.Kind) bool {
	return k >= ast.KindFirstLiteralToken && k <= ast.KindLastTemplateToken && k != ast.KindJsxTextAllWhiteSpaces || k == ast.KindIdentifier || k == ast.KindPrivateIdentifier || k == ast.KindJSDocCommentTextToken
}
func endsOperand(k ast.Kind) bool {
	return k >= ast.KindFirstLiteralToken && k <= ast.KindLastTemplateToken || k >= ast.KindFirstKeyword || k == ast.KindIdentifier || k == ast.KindCloseParenToken || k == ast.KindCloseBracketToken || k == ast.KindCloseBraceToken
}

type errT struct {
	pos int
	s   string
}

func dump(text string, mode string) []byte {
	var out bytes.Buffer
	var errs []errT
	s := scanner.NewScanner()
	s.SetText(text)
	if mode == "jsx" {
		s.SetLanguageVariant(core.LanguageVariantJSX)
	}
	s.SetOnError(func(m *diagnostics.Message, start, length int, args ...any) {
		if len(errs) > 0 && errs[len(errs)-1].pos == start {
			return
		}
		t := fmt.Sprintf("%d %d %d ", m.Code(), start, length)
		for _, a := range args {
			t += fmt.Sprint(a) + " "
		}
		errs = append(errs, errT{start, t})
	})
	var templates []int
	kind := ast.KindUnknown
	for {
		before := kind
		switch mode {
		case "code":
			kind = s.Scan()
			switch {
			case kind == ast.KindGreaterThanToken:
				kind = s.ReScanGreaterThanToken()
			case (kind == ast.KindSlashToken || kind == ast.KindSlashEqualsToken) && !endsOperand(before):
				kind = s.ReScanSlashToken()
			case kind == ast.KindNoSubstitutionTemplateLiteral || kind == ast.KindTemplateHead:
				kind = s.ReScanTemplateToken(false)
			}
			d := len(templates)
			if kind == ast.KindTemplateHead {
				templates = append(templates, 0)
			} else if d > 0 {
				if kind == ast.KindOpenBraceToken {
					templates[d-1]++
				} else if kind == ast.KindCloseBraceToken && templates[d-1] > 0 {
					templates[d-1]--
				} else if kind == ast.KindCloseBraceToken {
					kind = s.ReScanTemplateToken(true)
					if kind == ast.KindTemplateTail {
						templates = templates[:d-1]
					}
				}
			}
		case "jsx":
			if before == ast.KindGreaterThanToken || before == ast.KindCloseBraceToken {
				kind = s.ScanJsxToken()
			} else if before == ast.KindEqualsToken {
				kind = s.ScanJsxAttributeValue()
			} else {
				s.Scan()
				kind = s.ScanJsxIdentifier()
			}
		case "jsdoc":
			kind = s.ScanJSDocToken()
		default:
			kind = s.ScanJSDocCommentTextToken(false)
		}
		start := s.TokenStart()
		if kind == ast.KindEndOfFile { // The JSDoc functions leave the old start.
			start = s.TokenEnd()
		}
		fmt.Fprintf(&out, "%d %d %d %d %d ", kind, s.TokenFullStart(), start, s.TokenEnd(), s.TokenFlags())
		if hasValue(kind) {
			v := s.TokenValue()
			for i := 0; i < len(v); i++ {
				if v[i] < 32 {
					fmt.Fprintf(&out, "\\%02x", v[i])
				} else {
					out.WriteByte(v[i])
				}
			}
		}
		out.WriteByte('\n')
		if kind == ast.KindEndOfFile {
			break
		}
	}
	for _, e := range errs {
		out.WriteString(e.s + "\n")
	}
	for _, d := range s.CommentDirectives() {
		w := "ignore "
		if d.Kind == ast.CommentDirectiveKindExpectError {
			w = "expect "
		}
		fmt.Fprintf(&out, "%s%d %d \n", w, d.Loc.Pos(), d.Loc.End())
	}
	return out.Bytes()
}

func main() {
	list, _ := os.ReadFile(os.Args[2])
	var out bytes.Buffer
	for _, p := range strings.Split(strings.TrimSuffix(string(list), "\n"), "\n") {
		text, err := os.ReadFile(p)
		if err != nil {
			panic(err)
		}
		t := dump(string(text), os.Args[1])
		h := uint32(2166136261)
		for _, b := range t {
			h = (h ^ uint32(b)) * 16777619
		}
		fmt.Fprintf(&out, "0 %d %s\n", h, p)
		if len(os.Args) > 3 {
			out.Write(t)
		}
	}
	os.Stdout.Write(out.Bytes())
}
