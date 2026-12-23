// Package atomic replaces the standard package of that name for a program with one thread.
package atomic

type integer interface {
	~int32 | ~int64 | ~uint32 | ~uint64 | ~uintptr
}

type Int32 struct{ v int32 }

func (x *Int32) Load() int32                    { return x.v }
func (x *Int32) Store(v int32)                  { x.v = v }
func (x *Int32) Add(d int32) int32              { x.v += d; return x.v }
func (x *Int32) Swap(v int32) int32             { o := x.v; x.v = v; return o }
func (x *Int32) CompareAndSwap(o, n int32) bool { return cas(&x.v, o, n) }

type Int64 struct{ v int64 }

func (x *Int64) Load() int64                    { return x.v }
func (x *Int64) Store(v int64)                  { x.v = v }
func (x *Int64) Add(d int64) int64              { x.v += d; return x.v }
func (x *Int64) Swap(v int64) int64             { o := x.v; x.v = v; return o }
func (x *Int64) CompareAndSwap(o, n int64) bool { return cas(&x.v, o, n) }

type Uint32 struct{ v uint32 }

func (x *Uint32) Load() uint32                    { return x.v }
func (x *Uint32) Store(v uint32)                  { x.v = v }
func (x *Uint32) Add(d uint32) uint32             { x.v += d; return x.v }
func (x *Uint32) Or(m uint32) uint32              { o := x.v; x.v |= m; return o }
func (x *Uint32) And(m uint32) uint32             { o := x.v; x.v &= m; return o }
func (x *Uint32) CompareAndSwap(o, n uint32) bool { return cas(&x.v, o, n) }

type Uint64 struct{ v uint64 }

func (x *Uint64) Load() uint64                    { return x.v }
func (x *Uint64) Store(v uint64)                  { x.v = v }
func (x *Uint64) Add(d uint64) uint64             { x.v += d; return x.v }
func (x *Uint64) CompareAndSwap(o, n uint64) bool { return cas(&x.v, o, n) }

type Bool struct{ v bool }

func (x *Bool) Load() bool       { return x.v }
func (x *Bool) Store(v bool)     { x.v = v }
func (x *Bool) Swap(v bool) bool { o := x.v; x.v = v; return o }
func (x *Bool) CompareAndSwap(o, n bool) bool {
	if x.v != o {
		return false
	}
	x.v = n
	return true
}

type Pointer[T any] struct{ p *T }

func (x *Pointer[T]) Load() *T     { return x.p }
func (x *Pointer[T]) Store(p *T)   { x.p = p }
func (x *Pointer[T]) Swap(p *T) *T { o := x.p; x.p = p; return o }
func (x *Pointer[T]) CompareAndSwap(o, n *T) bool {
	if x.p != o {
		return false
	}
	x.p = n
	return true
}

type Value struct{ v any }

func (x *Value) Load() any   { return x.v }
func (x *Value) Store(v any) { x.v = v }

func cas[T integer](p *T, o, n T) bool {
	if *p != o {
		return false
	}
	*p = n
	return true
}

func add[T integer](p *T, d T) T { *p += d; return *p }

func AddInt32(p *int32, d int32) int32                 { return add(p, d) }
func AddInt64(p *int64, d int64) int64                 { return add(p, d) }
func AddUint32(p *uint32, d uint32) uint32             { return add(p, d) }
func AddUint64(p *uint64, d uint64) uint64             { return add(p, d) }
func LoadInt32(p *int32) int32                         { return *p }
func LoadInt64(p *int64) int64                         { return *p }
func LoadUint32(p *uint32) uint32                      { return *p }
func LoadUint64(p *uint64) uint64                      { return *p }
func StoreInt32(p *int32, v int32)                     { *p = v }
func StoreInt64(p *int64, v int64)                     { *p = v }
func StoreUint32(p *uint32, v uint32)                  { *p = v }
func StoreUint64(p *uint64, v uint64)                  { *p = v }
func CompareAndSwapInt32(p *int32, o, n int32) bool    { return cas(p, o, n) }
func CompareAndSwapInt64(p *int64, o, n int64) bool    { return cas(p, o, n) }
func CompareAndSwapUint32(p *uint32, o, n uint32) bool { return cas(p, o, n) }
func CompareAndSwapUint64(p *uint64, o, n uint64) bool { return cas(p, o, n) }
