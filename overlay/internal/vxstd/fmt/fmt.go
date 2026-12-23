// Package fmt replaces the standard package of that name. It formats without reflection, so it
// covers the types that the compiler prints.
package fmt

import (
	"io"
	"os"
	"strconv"
	"unicode/utf8"

	"github.com/microsoft/TypeScript/tsc/internal/vxstd/sys"
)

type Stringer interface{ String() string }
type GoStringer interface{ GoString() string }

type State interface {
	Write(b []byte) (n int, err error)
	Width() (wid int, ok bool)
	Precision() (prec int, ok bool)
	Flag(c int) bool
}

type Formatter interface{ Format(f State, verb rune) }

type wrapError struct {
	msg string
	err error
}

func (e *wrapError) Error() string { return e.msg }
func (e *wrapError) Unwrap() error { return e.err }

type plainError struct{ msg string }

func (e *plainError) Error() string { return e.msg }

func Errorf(format string, a ...any) error {
	msg := Sprintf(format, a...)
	for i := 0; i+1 < len(format); i++ {
		if format[i] == '%' {
			if format[i+1] == 'w' {
				for _, v := range a {
					if err, ok := v.(error); ok {
						return &wrapError{msg, err}
					}
				}
			}
			i++
		}
	}
	return &plainError{msg}
}

func Sprint(a ...any) string {
	var b []byte
	prev := true
	for i, v := range a {
		_, str := v.(string)
		if i > 0 && !str && !prev {
			b = append(b, ' ')
		}
		prev = str
		b = value(b, v, 'v', false)
	}
	return string(b)
}

func Sprintln(a ...any) string {
	var b []byte
	for i, v := range a {
		if i > 0 {
			b = append(b, ' ')
		}
		b = value(b, v, 'v', false)
	}
	return string(append(b, '\n'))
}

func Fprint(w io.Writer, a ...any) (int, error)   { return io.WriteString(w, Sprint(a...)) }
func Fprintln(w io.Writer, a ...any) (int, error) { return io.WriteString(w, Sprintln(a...)) }
func Fprintf(w io.Writer, format string, a ...any) (int, error) {
	return io.WriteString(w, Sprintf(format, a...))
}
func Print(a ...any) (int, error)                 { return Fprint(os.Stdout, a...) }
func Println(a ...any) (int, error)               { return Fprintln(os.Stdout, a...) }
func Printf(format string, a ...any) (int, error) { return Fprintf(os.Stdout, format, a...) }

func Append(b []byte, a ...any) []byte                 { return append(b, Sprint(a...)...) }
func Appendln(b []byte, a ...any) []byte               { return append(b, Sprintln(a...)...) }
func Appendf(b []byte, format string, a ...any) []byte { return append(b, Sprintf(format, a...)...) }

func Sprintf(format string, a ...any) string {
	var b []byte
	arg := 0
	for i := 0; i < len(format); {
		c := format[i]
		if c != '%' {
			j := i
			for j < len(format) && format[j] != '%' {
				j++
			}
			b = append(b, format[i:j]...)
			i = j
			continue
		}
		i++
		minus, plus, sharp, zero, space := false, false, false, false, false
	flags:
		for i < len(format) {
			switch format[i] {
			case '-':
				minus = true
			case '+':
				plus = true
			case '#':
				sharp = true
			case '0':
				zero = true
			case ' ':
				space = true
			default:
				break flags
			}
			i++
		}
		width, prec := 0, -1
		if i < len(format) && format[i] == '*' {
			i++
			if arg < len(a) {
				width, _ = a[arg].(int)
				arg++
			}
			if width < 0 {
				minus, width = true, -width
			}
		}
		for i < len(format) && format[i] >= '0' && format[i] <= '9' {
			width = width*10 + int(format[i]-'0')
			i++
		}
		if i < len(format) && format[i] == '.' {
			i++
			prec = 0
			for i < len(format) && format[i] >= '0' && format[i] <= '9' {
				prec = prec*10 + int(format[i]-'0')
				i++
			}
		}
		if i >= len(format) {
			b = append(b, "%!(NOVERB)"...)
			break
		}
		verb, size := utf8.DecodeRuneInString(format[i:])
		i += size
		if verb == '%' {
			b = append(b, '%')
			continue
		}
		if arg >= len(a) {
			b = append(b, "%!"...)
			b = utf8.AppendRune(b, verb)
			b = append(b, "(MISSING)"...)
			continue
		}
		v := a[arg]
		arg++
		var s []byte
		if f, ok := floatOf(v); ok && verb != 'v' && verb != 'T' {
			p := prec
			if p < 0 && (verb == 'f' || verb == 'e') {
				p = 6
			}
			s = strconv.AppendFloat(nil, f, byte(verb), p, 64)
			if plus && f >= 0 {
				s = append([]byte{'+'}, s...)
			}
		} else {
			s = value(nil, v, verb, sharp)
			if _, neg, ok := intOf(v); ok && !neg && verb == 'd' {
				if plus {
					s = append([]byte{'+'}, s...)
				} else if space {
					s = append([]byte{' '}, s...)
				}
			}
			if prec >= 0 && (verb == 's' || verb == 'v') {
				n := 0
				for j := range string(s) {
					if n == prec {
						s = s[:j]
						break
					}
					n++
				}
			}
		}
		pad := width - utf8.RuneCount(s)
		if pad > 0 && !minus {
			if zero {
				k := 0
				if len(s) > 0 && (s[0] == '-' || s[0] == '+') {
					b = append(b, s[0])
					k = 1
				}
				for range pad {
					b = append(b, '0')
				}
				s = s[k:]
			} else {
				for range pad {
					b = append(b, ' ')
				}
			}
		}
		b = append(b, s...)
		if pad > 0 && minus {
			for range pad {
				b = append(b, ' ')
			}
		}
	}
	if arg < len(a) {
		b = append(b, "%!(EXTRA "...)
		for i, v := range a[arg:] {
			if i > 0 {
				b = append(b, ", "...)
			}
			b = append(b, sys.TypeName(v)...)
			b = append(b, '=')
			b = value(b, v, 'v', false)
		}
		b = append(b, ')')
	}
	return string(b)
}

func floatOf(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	}
	return 0, false
}

func intOf(v any) (u uint64, neg bool, ok bool) {
	var i int64
	switch x := v.(type) {
	case int:
		i = int64(x)
	case int8:
		i = int64(x)
	case int16:
		i = int64(x)
	case int32:
		i = int64(x)
	case int64:
		i = x
	case uint:
		return uint64(x), false, true
	case uint8:
		return uint64(x), false, true
	case uint16:
		return uint64(x), false, true
	case uint32:
		return uint64(x), false, true
	case uint64:
		return x, false, true
	case uintptr:
		return uint64(x), false, true
	default:
		kind, bits := sys.IntKind(v)
		if kind == 0 {
			return 0, false, false
		}
		if kind == 2 {
			return uint64(bits), false, true
		}
		i = bits
	}
	if i < 0 {
		return uint64(-i), true, true
	}
	return uint64(i), false, true
}

func value(b []byte, v any, verb rune, sharp bool) []byte {
	switch verb {
	case 'T':
		return append(b, sys.TypeName(v)...)
	case 'p':
		b = append(b, "0x"...)
		return strconv.AppendUint(b, uint64(sys.Address(v)), 16)
	}
	if v == nil {
		if verb == 'v' {
			return append(b, "<nil>"...)
		}
		b = append(b, "%!"...)
		b = utf8.AppendRune(b, verb)
		return append(b, "(<nil>)"...)
	}
	if verb == 'v' || verb == 's' || verb == 'q' || verb == 'w' || verb == 'x' {
		text, ok := "", false
		switch x := v.(type) {
		case error:
			text, ok = x.Error(), true
		case Stringer:
			text, ok = x.String(), true
		case string:
			text, ok = x, true
		case []byte:
			if verb != 'v' {
				text, ok = string(x), true
			}
		default:
			text, ok = sys.StringKind(v)
		}
		if ok {
			switch {
			case verb == 'q' || verb == 'v' && sharp:
				if sharp && verb == 'q' && strconv.CanBackquote(text) {
					return append(append(append(b, '`'), text...), '`')
				}
				return strconv.AppendQuote(b, text)
			case verb == 'x':
				const digits = "0123456789abcdef"
				for i := range len(text) {
					b = append(b, digits[text[i]>>4], digits[text[i]&15])
				}
				return b
			}
			return append(b, text...)
		}
	}
	if u, neg, ok := intOf(v); ok {
		base := 10
		switch verb {
		case 'd', 'v', 's':
		case 'x', 'X':
			base = 16
		case 'o':
			base = 8
		case 'b':
			base = 2
		case 'c':
			return utf8.AppendRune(b, rune(u))
		case 'q':
			return strconv.AppendQuoteRune(b, rune(u))
		case 'U':
			s := strconv.FormatUint(u, 16)
			b = append(b, "U+"...)
			for range 4 - len(s) {
				b = append(b, '0')
			}
			return upper(append(b, s...), len(b))
		}
		if neg {
			b = append(b, '-')
		}
		if sharp && base == 16 {
			b = append(b, '0', byte(verb))
		}
		n := len(b)
		b = strconv.AppendUint(b, u, base)
		if verb == 'X' {
			b = upper(b, n)
		}
		return b
	}
	switch x := v.(type) {
	case bool:
		return strconv.AppendBool(b, x)
	case float64:
		return float(b, x, 64)
	case float32:
		return float(b, float64(x), 32)
	case []string:
		b = append(b, '[')
		for i, s := range x {
			if i > 0 {
				b = append(b, ' ')
			}
			b = value(b, s, verb, sharp)
		}
		return append(b, ']')
	case []int:
		b = append(b, '[')
		for i, s := range x {
			if i > 0 {
				b = append(b, ' ')
			}
			b = value(b, s, verb, sharp)
		}
		return append(b, ']')
	case []any:
		b = append(b, '[')
		for i, s := range x {
			if i > 0 {
				b = append(b, ' ')
			}
			b = value(b, s, verb, sharp)
		}
		return append(b, ']')
	}
	b = append(b, '{')
	b = append(b, sys.TypeName(v)...)
	return append(b, '}')
}

func float(b []byte, x float64, bits int) []byte { return strconv.AppendFloat(b, x, 'g', -1, bits) }

func upper(b []byte, from int) []byte {
	for i := from; i < len(b); i++ {
		if b[i] >= 'a' && b[i] <= 'z' {
			b[i] -= 32
		}
	}
	return b
}
