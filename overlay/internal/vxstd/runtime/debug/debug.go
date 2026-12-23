// Package debug has the parts of the standard package of that name that the compiler uses.
package debug

func SetMaxStack(n int) int        { return n }
func SetGCPercent(n int) int       { return n }
func SetMemoryLimit(n int64) int64 { return n }
func FreeOSMemory()                {}
func Stack() []byte                { return nil }
func PrintStack()                  {}
