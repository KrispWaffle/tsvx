// Package runtime has the parts of the standard package of that name that the compiler uses.
package runtime

import "github.com/microsoft/TypeScript/tsc/internal/vxstd/sys"

const (
	GOOS     = "linux"
	GOARCH   = "amd64"
	Compiler = "vx"
)

type Error interface {
	error
	RuntimeError()
}

type MemStats struct {
	Alloc, TotalAlloc, Sys, Mallocs, HeapAlloc uint64
}

func GOMAXPROCS(n int) int { return 1 }
func NumCPU() int          { return 1 }
func NumGoroutine() int    { return 1 }
func GC()                  {}
func Gosched()             {}
func KeepAlive(x any)      {}
func Version() string      { return "vx" }
func ReadMemStats(m *MemStats) {
	m.Alloc = sys.Used()
	m.TotalAlloc = m.Alloc
	m.Sys = m.Alloc
	m.HeapAlloc = m.Alloc
}
func Caller(skip int) (pc uintptr, file string, line int, ok bool) {
	return 0, "", 0, false
}
func Callers(skip int, pc []uintptr) int { return 0 }
func SetFinalizer(obj, finalizer any)    {}

type Frame struct {
	PC       uintptr
	Function string
	File     string
	Line     int
}
type Frames struct{}

func CallersFrames(pc []uintptr) *Frames         { return &Frames{} }
func (f *Frames) Next() (frame Frame, more bool) { return Frame{}, false }

type Func struct{}

func FuncForPC(pc uintptr) *Func { return nil }
func (f *Func) Name() string     { return "" }
