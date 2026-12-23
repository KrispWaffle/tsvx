// Package reflect has the few parts of the standard package of that name that the compiler uses.
package reflect

import "github.com/microsoft/TypeScript/tsc/internal/vxstd/sys"

type Kind uint

const (
	Invalid Kind = iota
	Bool
	Int
	Int8
	Int16
	Int32
	Int64
	Uint
	Uint8
	Uint16
	Uint32
	Uint64
	Uintptr
	Float32
	Float64
	Complex64
	Complex128
	Array
	Chan
	Func
	Interface
	Map
	Pointer
	Slice
	String
	Struct
	UnsafePointer
)

const Ptr = Pointer

type Type interface {
	Kind() Kind
	String() string
}

type rtype struct {
	id   int
	kind Kind
	name string
}

func (t rtype) Kind() Kind     { return t.kind }
func (t rtype) String() string { return t.name }

func TypeOf(v any) Type {
	if v == nil {
		return nil
	}
	id, _ := sys.Unpack(v)
	return rtype{id, Kind(sys.Kind(v)), sys.TypeName(v)}
}

func TypeFor[T any]() Type {
	var v T
	return TypeOf(v)
}

type Value struct{ v any }

func ValueOf(v any) Value          { return Value{v} }
func (v Value) IsValid() bool      { return v.v != nil }
func (v Value) Kind() Kind         { return Kind(sys.Kind(v.v)) }
func (v Value) Type() Type         { return TypeOf(v.v) }
func (v Value) Interface() any     { return v.v }
func (v Value) CanInterface() bool { return v.v != nil }

func (v Value) IsNil() bool {
	_, p := sys.Unpack(v.v)
	if v.Kind() == Slice {
		return *(*uintptr)(p) == 0
	}
	return p == nil
}

func (v Value) String() string {
	s, _ := sys.StringKind(v.v)
	return s
}

func (v Value) Int() int64 {
	_, n := sys.IntKind(v.v)
	return n
}

func (v Value) Uint() uint64 {
	_, n := sys.IntKind(v.v)
	return uint64(n)
}

func (v Value) Len() int { return sys.SliceLen(v.v) }

func (v Value) Index(i int) Value {
	switch x := v.v.(type) {
	case []any:
		return Value{x[i]}
	case []string:
		return Value{x[i]}
	}
	panic("reflect: Index of " + sys.TypeName(v.v))
}

func TypeAssert[T any](v Value) (T, bool) {
	r, ok := v.v.(T)
	return r, ok
}

func DeepEqual(a, b any) bool { panic("reflect: DeepEqual") }
