// Package json replaces encoding/json/v2. It walks values by the type descriptions that the
// translator writes, in place of package reflect. Reading and writing the text itself stays with
// encoding/json/jsontext.
package json

import (
	"bytes"
	"encoding"
	"encoding/base64"
	"encoding/json/jsontext"
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"
	"unsafe"

	"github.com/microsoft/TypeScript/tsc/internal/vxstd/sys"
)

type Options = jsontext.Options

type Marshaler interface{ MarshalJSON() ([]byte, error) }
type MarshalerTo interface{ MarshalJSONTo(*jsontext.Encoder) error }
type Unmarshaler interface{ UnmarshalJSON([]byte) error }
type UnmarshalerFrom interface{ UnmarshalJSONFrom(*jsontext.Decoder) error }

// Deterministic asks for sorted maps. This package always sorts them.
func Deterministic(v bool) Options { return jsontext.AllowDuplicateNames(false) }

// The kinds of types, as package reflect numbers them.
const (
	kindBool      = 1
	kindInt       = 2
	kindInt64     = 6
	kindUint      = 7
	kindUint8     = 8
	kindUintptr   = 12
	kindFloat32   = 13
	kindFloat64   = 14
	kindArray     = 17
	kindInterface = 20
	kindMap       = 21
	kindPointer   = 22
	kindSlice     = 23
	kindString    = 24
	kindStruct    = 25
)

func Marshal(in any, opts ...Options) ([]byte, error) {
	var b bytes.Buffer
	if err := MarshalWrite(&b, in, opts...); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func MarshalWrite(out io.Writer, in any, opts ...Options) error {
	var b bytes.Buffer
	enc := jsontext.NewEncoder(&b, opts...)
	if err := marshalAny(enc, in); err != nil {
		return err
	}
	_, err := out.Write(bytes.TrimSuffix(b.Bytes(), []byte("\n")))
	return err
}

func MarshalEncode(out *jsontext.Encoder, in any, opts ...Options) error { return marshalAny(out, in) }

func marshalAny(enc *jsontext.Encoder, in any) error {
	switch x := in.(type) {
	case nil:
		return enc.WriteToken(jsontext.Null)
	case string:
		return enc.WriteToken(jsontext.String(x))
	case bool:
		return enc.WriteToken(jsontext.Bool(x))
	case float64:
		return enc.WriteToken(jsontext.Float(x))
	case int:
		return enc.WriteToken(jsontext.Int(int64(x)))
	case []any:
		if err := enc.WriteToken(jsontext.BeginArray); err != nil {
			return err
		}
		for _, v := range x {
			if err := marshalAny(enc, v); err != nil {
				return err
			}
		}
		return enc.WriteToken(jsontext.EndArray)
	}
	typ, p := sys.Unpack(in)
	if kind, _, elem, _, _, _ := sys.TypeInfo(typ); kind == kindPointer {
		if done, err := marshalMethod(enc, in, p == nil); done {
			return err
		}
		if p == nil {
			return enc.WriteToken(jsontext.Null)
		}
		return marshal(enc, elem, p)
	}
	return marshal(enc, typ, p)
}

func marshalMethod(enc *jsontext.Encoder, v any, isNil bool) (bool, error) {
	switch m := v.(type) {
	case MarshalerTo:
		if isNil {
			return true, enc.WriteToken(jsontext.Null)
		}
		return true, m.MarshalJSONTo(enc)
	case Marshaler:
		if isNil {
			return true, enc.WriteToken(jsontext.Null)
		}
		b, err := m.MarshalJSON()
		if err != nil {
			return true, err
		}
		return true, enc.WriteValue(b)
	case encoding.TextMarshaler:
		if isNil {
			return true, enc.WriteToken(jsontext.Null)
		}
		b, err := m.MarshalText()
		if err != nil {
			return true, err
		}
		return true, enc.WriteToken(jsontext.String(string(b)))
	}
	return false, nil
}

type rawSlice struct {
	p    unsafe.Pointer
	n, c int
}

func integer(kind, size int, p unsafe.Pointer) (int64, uint64) {
	if kind >= kindUint {
		switch size {
		case 1:
			return 0, uint64(*(*uint8)(p))
		case 2:
			return 0, uint64(*(*uint16)(p))
		case 4:
			return 0, uint64(*(*uint32)(p))
		}
		return 0, *(*uint64)(p)
	}
	switch size {
	case 1:
		return int64(*(*int8)(p)), 0
	case 2:
		return int64(*(*int16)(p)), 0
	case 4:
		return int64(*(*int32)(p)), 0
	}
	return *(*int64)(p), 0
}

// marshal writes the value of a type at p.
func marshal(enc *jsontext.Encoder, typ int, p unsafe.Pointer) error {
	kind, size, elem, _, n, ptr := sys.TypeInfo(typ)
	switch kind {
	case 0:
		return errors.New("json: no description of type " + sys.TypeName(sys.Pack(typ, p)))
	case kindInterface:
		if n > 0 {
			return marshalAny(enc, *(*any)(p))
		}
		return marshalAny(enc, *(*any)(p))
	case kindPointer:
		return marshalAny(enc, sys.Pack(typ, *(*unsafe.Pointer)(p)))
	}
	if ptr != 0 {
		if done, err := marshalMethod(enc, sys.Pack(ptr, p), false); done {
			return err
		}
	}
	switch {
	case kind == kindBool:
		return enc.WriteToken(jsontext.Bool(*(*bool)(p)))
	case kind == kindString:
		return enc.WriteToken(jsontext.String(*(*string)(p)))
	case kind == kindFloat64:
		return enc.WriteToken(jsontext.Float(*(*float64)(p)))
	case kind == kindFloat32:
		return enc.WriteToken(jsontext.Float(float64(*(*float32)(p))))
	case kind >= kindInt && kind <= kindInt64:
		i, _ := integer(kind, size, p)
		return enc.WriteToken(jsontext.Int(i))
	case kind >= kindUint && kind <= kindUintptr:
		_, u := integer(kind, size, p)
		return enc.WriteToken(jsontext.Uint(u))
	case kind == kindSlice || kind == kindArray:
		base, count, step := p, n, 0
		if kind == kindSlice {
			s := (*rawSlice)(p)
			base, count, step = s.p, s.n, n
			if ek, _, _, _, _, _ := sys.TypeInfo(elem); ek == kindUint8 {
				return enc.WriteToken(jsontext.String(base64.StdEncoding.EncodeToString(*(*[]byte)(p))))
			}
		} else {
			_, step, _, _, _, _ = sys.TypeInfo(elem)
		}
		if err := enc.WriteToken(jsontext.BeginArray); err != nil {
			return err
		}
		for i := range count {
			if err := marshal(enc, elem, unsafe.Add(base, i*step)); err != nil {
				return err
			}
		}
		return enc.WriteToken(jsontext.EndArray)
	case kind == kindMap:
		return marshalMap(enc, typ, *(*unsafe.Pointer)(p))
	case kind == kindStruct:
		if err := enc.WriteToken(jsontext.BeginObject); err != nil {
			return err
		}
		for _, f := range fieldsOf(typ) {
			fp := f.at(p, false)
			if fp == nil || f.omitZero && isZero(f.typ, fp) || f.omitEmpty && isEmpty(f.typ, fp) {
				continue
			}
			if err := enc.WriteToken(jsontext.String(f.name)); err != nil {
				return err
			}
			if err := marshal(enc, f.typ, fp); err != nil {
				return err
			}
		}
		return enc.WriteToken(jsontext.EndObject)
	}
	return errors.New("json: cannot write type " + sys.TypeName(sys.Pack(typ, p)))
}

type mapEntry struct {
	key   string
	value unsafe.Pointer
}

func marshalMap(enc *jsontext.Encoder, typ int, m unsafe.Pointer) error {
	_, _, elem, key, _, _ := sys.TypeInfo(typ)
	var entries []mapEntry
	if m != nil {
		for i := 0; ; {
			next, k, v := sys.MapEntry(typ, m, i)
			if next < 0 {
				break
			}
			i = next
			name, err := keyText(key, k)
			if err != nil {
				return err
			}
			entries = append(entries, mapEntry{name, v})
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].key < entries[j].key })
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	for _, e := range entries {
		if err := enc.WriteToken(jsontext.String(e.key)); err != nil {
			return err
		}
		if err := marshal(enc, elem, e.value); err != nil {
			return err
		}
	}
	return enc.WriteToken(jsontext.EndObject)
}

func keyText(typ int, p unsafe.Pointer) (string, error) {
	kind, size, _, _, _, ptr := sys.TypeInfo(typ)
	if ptr != 0 {
		if m, ok := sys.Pack(ptr, p).(encoding.TextMarshaler); ok {
			b, err := m.MarshalText()
			return string(b), err
		}
	}
	switch {
	case kind == kindString:
		return *(*string)(p), nil
	case kind >= kindInt && kind <= kindInt64:
		i, _ := integer(kind, size, p)
		return strconv.FormatInt(i, 10), nil
	case kind >= kindUint && kind <= kindUintptr:
		_, u := integer(kind, size, p)
		return strconv.FormatUint(u, 10), nil
	}
	return "", errors.New("json: cannot use this type as a name")
}

// field is a member of a JSON object. A field of an embedded struct has more than one step.
type field struct {
	name      string
	typ       int
	steps     []step
	omitZero  bool
	omitEmpty bool
}

type step struct {
	offset int
	alloc  int // the size of what a pointer on the way points at, or 0
}

func (f *field) at(p unsafe.Pointer, create bool) unsafe.Pointer {
	for i, s := range f.steps {
		p = unsafe.Add(p, s.offset)
		if s.alloc > 0 && i < len(f.steps)-1 {
			q := (*unsafe.Pointer)(p)
			if *q == nil {
				if !create {
					return nil
				}
				*q = sys.Alloc(s.alloc)
			}
			p = *q
		}
	}
	return p
}

var fieldCache = map[int][]field{}

func fieldsOf(typ int) []field {
	if f, ok := fieldCache[typ]; ok {
		return f
	}
	all := addFields(nil, typ, nil)
	// A name closer to the outside hides the same name further in.
	var out []field
	for _, f := range all {
		best := true
		for _, g := range all {
			if g.name == f.name && len(g.steps) < len(f.steps) {
				best = false
			}
		}
		if best {
			out = append(out, f)
		}
	}
	fieldCache[typ] = out
	return out
}

func addFields(out []field, typ int, steps []step) []field {
	_, _, _, _, n, _ := sys.TypeInfo(typ)
	for i := range n {
		name, tag, offset, ftype, embedded := sys.TypeField(typ, i)
		text, tagged := jsonTag(tag)
		if text == "-" {
			continue
		}
		parts := strings.Split(text, ",")
		s := append(steps[:len(steps):len(steps)], step{offset: offset})
		inline := false
		f := field{name: name, typ: ftype, steps: s}
		if tagged && parts[0] != "" {
			f.name = strings.Trim(parts[0], "'")
		}
		for _, o := range parts[1:] {
			switch o {
			case "omitzero":
				f.omitZero = true
			case "omitempty":
				f.omitEmpty = true
			case "inline", "embed":
				inline = true
			}
		}
		if inline || embedded && (!tagged || parts[0] == "") {
			kind, _, elem, _, _, _ := sys.TypeInfo(ftype)
			if kind == kindPointer {
				_, size, _, _, _, _ := sys.TypeInfo(elem)
				s[len(s)-1].alloc = size
				ftype = elem
			}
			out = addFields(out, ftype, s)
			continue
		}
		out = append(out, f)
	}
	return out
}

func jsonTag(tag string) (string, bool) {
	const key = `json:"`
	i := strings.Index(tag, key)
	if i < 0 {
		return "", false
	}
	rest := tag[i+len(key):]
	return rest[:strings.IndexByte(rest, '"')], true
}

func isZero(typ int, p unsafe.Pointer) bool {
	kind, size, _, _, _, ptr := sys.TypeInfo(typ)
	if ptr != 0 {
		if z, ok := sys.Pack(ptr, p).(interface{ IsZero() bool }); ok {
			return z.IsZero()
		}
	}
	switch kind {
	case kindString:
		return *(*string)(p) == ""
	case kindSlice:
		return (*rawSlice)(p).p == nil
	}
	for i := range size {
		if *(*byte)(unsafe.Add(p, i)) != 0 {
			return false
		}
	}
	return true
}

func isEmpty(typ int, p unsafe.Pointer) bool {
	kind, _, _, _, _, _ := sys.TypeInfo(typ)
	switch kind {
	case kindString:
		return *(*string)(p) == ""
	case kindSlice:
		return (*rawSlice)(p).n == 0
	case kindMap:
		m := *(*unsafe.Pointer)(p)
		if m == nil {
			return true
		}
		next, _, _ := sys.MapEntry(typ, m, 0)
		return next < 0
	case kindPointer, kindInterface:
		return *(*uintptr)(p) == 0
	}
	return false
}

func Unmarshal(in []byte, out any, opts ...Options) error {
	return UnmarshalRead(bytes.NewReader(in), out, opts...)
}

func UnmarshalRead(in io.Reader, out any, opts ...Options) error {
	dec := jsontext.NewDecoder(in, opts...)
	if err := UnmarshalDecode(dec, out); err != nil {
		if err == io.EOF {
			return io.ErrUnexpectedEOF
		}
		return err
	}
	if _, err := dec.ReadToken(); err != io.EOF {
		if err == nil {
			err = errors.New("json: more data after the value")
		}
		return err
	}
	return nil
}

func UnmarshalDecode(in *jsontext.Decoder, out any, opts ...Options) error {
	typ, p := sys.Unpack(out)
	_, _, elem, _, _, _ := sys.TypeInfo(typ)
	if elem == 0 {
		return errors.New("json: no description of type " + sys.TypeName(out))
	}
	return unmarshal(in, elem, p)
}

func mismatch(dec *jsontext.Decoder, typ int, p unsafe.Pointer) error {
	k := dec.PeekKind()
	if k == 0 {
		_, err := dec.ReadToken()
		return err
	}
	if err := dec.SkipValue(); err != nil {
		return err
	}
	return errors.New("json: cannot unmarshal JSON " + k.String() + " into Go " + sys.TypeName(sys.Pack(typ, p)))
}

func unmarshal(dec *jsontext.Decoder, typ int, p unsafe.Pointer) error {
	kind, size, elem, key, n, ptr := sys.TypeInfo(typ)
	if ptr != 0 {
		switch m := sys.Pack(ptr, p).(type) {
		case UnmarshalerFrom:
			return m.UnmarshalJSONFrom(dec)
		case Unmarshaler:
			v, err := dec.ReadValue()
			if err != nil {
				return err
			}
			return m.UnmarshalJSON(v)
		case encoding.TextUnmarshaler:
			if dec.PeekKind() == '"' {
				t, err := dec.ReadToken()
				if err != nil {
					return err
				}
				return m.UnmarshalText([]byte(t.String()))
			}
		}
	}
	k := dec.PeekKind()
	if k == 'n' {
		if _, err := dec.ReadToken(); err != nil {
			return err
		}
		sys.Copy(p, sys.Alloc(size), size)
		return nil
	}
	switch {
	case kind == kindInterface && n == 0:
		v, err := readAny(dec)
		if err != nil {
			return err
		}
		*(*any)(p) = v
		return nil
	case kind == kindPointer:
		q := (*unsafe.Pointer)(p)
		if *q == nil {
			_, size, _, _, _, _ := sys.TypeInfo(elem)
			*q = sys.Alloc(size)
		}
		return unmarshal(dec, elem, *q)
	case kind == kindBool:
		if k != 't' && k != 'f' {
			return mismatch(dec, typ, p)
		}
		t, err := dec.ReadToken()
		if err != nil {
			return err
		}
		*(*bool)(p) = t.Bool()
		return nil
	case kind == kindString:
		if k != '"' {
			return mismatch(dec, typ, p)
		}
		t, err := dec.ReadToken()
		if err != nil {
			return err
		}
		*(*string)(p) = strings.Clone(t.String())
		return nil
	case kind >= kindInt && kind <= kindFloat64:
		if k != '0' {
			return mismatch(dec, typ, p)
		}
		t, err := dec.ReadToken()
		if err != nil {
			return err
		}
		return setNumber(kind, size, p, t.String())
	case kind == kindSlice && k == '"':
		if ek, _, _, _, _, _ := sys.TypeInfo(elem); ek != kindUint8 {
			return mismatch(dec, typ, p)
		}
		t, err := dec.ReadToken()
		if err != nil {
			return err
		}
		*(*[]byte)(p), err = base64.StdEncoding.DecodeString(t.String())
		return err
	case kind == kindSlice || kind == kindArray:
		if k != '[' {
			return mismatch(dec, typ, p)
		}
		if _, err := dec.ReadToken(); err != nil {
			return err
		}
		if kind == kindSlice {
			*(*[]byte)(p) = []byte{}
		}
		for i := 0; dec.PeekKind() != ']'; i++ {
			var at unsafe.Pointer
			if kind == kindSlice {
				at = sys.AppendZero(p, n)
			} else {
				_, step, _, _, _, _ := sys.TypeInfo(elem)
				if i >= n {
					return errors.New("json: too many array elements")
				}
				at = unsafe.Add(p, i*step)
			}
			if err := unmarshal(dec, elem, at); err != nil {
				return err
			}
			if kind == kindArray && i == n-1 && dec.PeekKind() != ']' {
				return errors.New("json: too many array elements")
			}
			if kind == kindArray && i < n-1 && dec.PeekKind() == ']' {
				return errors.New("json: too few array elements")
			}
		}
		_, err := dec.ReadToken()
		return err
	case kind == kindMap:
		if k != '{' {
			return mismatch(dec, typ, p)
		}
		if _, err := dec.ReadToken(); err != nil {
			return err
		}
		keyKind, keySize, _, _, _, keyPtr := sys.TypeInfo(key)
		_, elemSize, _, _, _, _ := sys.TypeInfo(elem)
		sys.MapPut(typ, p, nil, nil)
		for dec.PeekKind() != '}' {
			t, err := dec.ReadToken()
			if err != nil {
				return err
			}
			kp, vp := sys.Alloc(keySize), sys.Alloc(elemSize)
			name := strings.Clone(t.String())
			if m, ok := sys.Pack(keyPtr, kp).(encoding.TextUnmarshaler); ok {
				if err := m.UnmarshalText([]byte(name)); err != nil {
					return err
				}
			} else if keyKind == kindString {
				*(*string)(kp) = name
			} else if err := setNumber(keyKind, keySize, kp, name); err != nil {
				return err
			}
			if err := unmarshal(dec, elem, vp); err != nil {
				return err
			}
			sys.MapPut(typ, p, kp, vp)
		}
		_, err := dec.ReadToken()
		return err
	case kind == kindStruct:
		if k != '{' {
			return mismatch(dec, typ, p)
		}
		if _, err := dec.ReadToken(); err != nil {
			return err
		}
		fields := fieldsOf(typ)
	members:
		for dec.PeekKind() != '}' {
			t, err := dec.ReadToken()
			if err != nil {
				return err
			}
			name := t.String()
			for i := range fields {
				if f := &fields[i]; f.name == name {
					if err := unmarshal(dec, f.typ, f.at(p, true)); err != nil {
						return err
					}
					continue members
				}
			}
			if err := dec.SkipValue(); err != nil {
				return err
			}
		}
		_, err := dec.ReadToken()
		return err
	}
	return mismatch(dec, typ, p)
}

func setNumber(kind, size int, p unsafe.Pointer, text string) error {
	switch {
	case kind == kindFloat64:
		f, err := strconv.ParseFloat(text, 64)
		*(*float64)(p) = f
		return err
	case kind == kindFloat32:
		f, err := strconv.ParseFloat(text, 32)
		*(*float32)(p) = float32(f)
		return err
	}
	var bits uint64
	if kind >= kindUint {
		u, err := strconv.ParseUint(text, 10, size*8)
		if err != nil {
			return err
		}
		bits = u
	} else {
		i, err := strconv.ParseInt(text, 10, size*8)
		if err != nil {
			return err
		}
		bits = uint64(i)
	}
	switch size {
	case 1:
		*(*uint8)(p) = uint8(bits)
	case 2:
		*(*uint16)(p) = uint16(bits)
	case 4:
		*(*uint32)(p) = uint32(bits)
	default:
		*(*uint64)(p) = bits
	}
	return nil
}

// readAny reads a value as nil, bool, float64, string, []any or map[string]any.
func readAny(dec *jsontext.Decoder) (any, error) {
	t, err := dec.ReadToken()
	if err != nil {
		return nil, err
	}
	switch t.Kind() {
	case 't', 'f':
		return t.Bool(), nil
	case '"':
		return strings.Clone(t.String()), nil
	case '0':
		f, err := strconv.ParseFloat(t.String(), 64)
		return f, err
	case '[':
		list := []any{}
		for dec.PeekKind() != ']' {
			v, err := readAny(dec)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		_, err := dec.ReadToken()
		return list, err
	case '{':
		m := map[string]any{}
		for dec.PeekKind() != '}' {
			k, err := dec.ReadToken()
			if err != nil {
				return nil, err
			}
			name := strings.Clone(k.String())
			v, err := readAny(dec)
			if err != nil {
				return nil, err
			}
			m[name] = v
		}
		_, err := dec.ReadToken()
		return m, err
	}
	return nil, nil
}
