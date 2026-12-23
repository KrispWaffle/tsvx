// Package sys is what the replacements of standard packages use from the Vx runtime. The functions
// without a body are in runtime/sys.vx.
package sys

import (
	"sort"
	"unsafe"
)

func Write(fd int, s string) int
func Exit(code int)

// TypeName gives the Go name of the type of v.
func TypeName(v any) string

// Address gives the address that v holds.
func Address(v any) uintptr

// IntKind gives 1 and the value for a signed integer type, 2 for an unsigned one, or 0.
func IntKind(v any) (kind int, bits int64)

// StringKind gives the text of a value whose type is a string type.
func StringKind(v any) (string, bool)

// Kind gives the kind of the type of v, as package reflect numbers it.
func Kind(v any) int

// Unpack gives the number of the type of v, and the address of the value. For a pointer type it
// gives the pointer itself.
func Unpack(v any) (typ int, p unsafe.Pointer)
func Pack(typ int, p unsafe.Pointer) any
func Alloc(size int) unsafe.Pointer
func Copy(dst, src unsafe.Pointer, size int)

// TypeInfo describes a type that goes to or comes from JSON. n is the number of fields of a
// struct, the length of an array, the size of an element of a slice, or the number of methods of
// an interface. ptr is the type of a pointer to the type.
func TypeInfo(typ int) (kind, size, elem, key, n, ptr int)
func TypeField(typ, i int) (name, tag string, offset, ftype int, embedded bool)

// MapEntry gives the first entry from i on, and where the search for the next one starts, or -1.
func MapEntry(typ int, m unsafe.Pointer, i int) (next int, key, value unsafe.Pointer)

// MapPut sets an entry of the map variable at m.
func MapPut(typ int, m, key, value unsafe.Pointer)

// AppendZero adds a zero element to the slice variable at s and gives its address.
func AppendZero(s unsafe.Pointer, size int) unsafe.Pointer
func Hash(s string) uint64

// Used gives the bytes of memory in use.
func Used() uint64
func Utimes(path string, asec, ansec, msec, mnsec int64) int

// ElemSize gives the size of an element of a slice.
func ElemSize(slice any) int

// SliceLen gives the length of a slice.
func SliceLen(slice any) int

// SwapElems swaps elements i and j of a slice.
func SwapElems(slice any, size, i, j int)

// Errno is what the last failed call of the system says.
func Errno() int
func Open(path string, flags int, mode int) int
func Close(fd int) int
func Read(fd int, b []byte) int
func Mkdir(path string, mode int) int
func Unlink(path string) int
func Rmdir(path string) int
func Cwd() string
func Getenv(name string) (string, bool)
func Args() []string
func Nanotime() int64
func Walltime() (sec int64, nsec int32)

// Stat gives the mode, the size and the time of the last change of a file. ok is false on failure.
func Stat(path string, follow bool) (mode int, size int64, sec int64, nsec int64, ok bool)

// ReadDir gives the names in a directory, each after a byte with its type as in getdents.
func ReadDir(path string) ([]string, bool)
func Readlink(path string) (string, bool)
func Realpath(path string) (string, bool)

// Panic ends the program with a message. Nothing in the compiler recovers from a panic.
func Panic(v any) {
	Write(2, "panic: "+Text(v)+"\n")
	Exit(2)
}

// Text gives the text of a value for a message.
func Text(v any) string {
	switch x := v.(type) {
	case nil:
		return "nil"
	case string:
		return x
	case error:
		return x.Error()
	case interface{ String() string }:
		return x.String()
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int:
		return Itoa(x)
	case int32:
		return Itoa(int(x))
	}
	return "a value"
}

func Itoa(n int) string {
	if n < 0 {
		return "-" + Itoa(-n)
	}
	if n < 10 {
		return string(rune('0' + n))
	}
	return Itoa(n/10) + string(rune('0'+n%10))
}

type sliceSorter struct {
	slice any
	size  int
	less  func(i, j int) bool
}

func (s *sliceSorter) Len() int           { return SliceLen(s.slice) }
func (s *sliceSorter) Less(i, j int) bool { return s.less(i, j) }
func (s *sliceSorter) Swap(i, j int)      { SwapElems(s.slice, s.size, i, j) }

// SortSlice is sort.Slice.
func SortSlice(x any, less func(i, j int) bool) { sort.Sort(&sliceSorter{x, ElemSize(x), less}) }

// SortSliceStable is sort.SliceStable.
func SortSliceStable(x any, less func(i, j int) bool) {
	sort.Stable(&sliceSorter{x, ElemSize(x), less})
}

// SliceIsSorted is sort.SliceIsSorted.
func SliceIsSorted(x any, less func(i, j int) bool) bool {
	return sort.IsSorted(&sliceSorter{x, ElemSize(x), less})
}

// Swapper is reflect.Swapper.
func Swapper(slice any) func(i, j int) {
	size := ElemSize(slice)
	return func(i, j int) { SwapElems(slice, size, i, j) }
}
