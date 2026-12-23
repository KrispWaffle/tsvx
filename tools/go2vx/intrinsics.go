package main

import "strings"

// intrinsics are Go functions that the Vx runtime has a version of.
var intrinsics = map[string]string{
	"internal/bytealg.IndexByte":       "bytes_index_byte",
	"internal/bytealg.IndexByteString": "str_index_byte",
	"internal/bytealg.LastIndexByte":   "bytes_last_index_byte",
	"internal/bytealg.Count":           "bytes_count",
	"internal/bytealg.CountString":     "str_count",
	"internal/bytealg.Compare":         "bytes_cmp",
	"internal/bytealg.CompareString":   "str_cmp",
	"internal/bytealg.Equal":           "bytes_eq",
	"internal/bytealg.Index":           "bytes_index",
	"internal/bytealg.IndexString":     "str_index",
	"internal/bytealg.Cutover":         "index_cutover",
	"internal/bytealg.MakeNoZero":      "bytes_make",
	"bytes.Equal":                      "bytes_eq",
	"internal/abi.NoEscape":            "no_escape",
	"internal/abi.Escape":              "identity",
	"math.archFloor":                   "f64_floor",
	"math.archCeil":                    "f64_ceil",
	"math.archTrunc":                   "f64_trunc",
	"math.archSqrt":                    "f64_sqrt",
	"math.Sqrt":                        "f64_sqrt",
	"math.sqrt":                        "f64_sqrt",
	"math.Floor":                       "f64_floor",
	"math.Ceil":                        "f64_ceil",
	"math.Trunc":                       "f64_trunc",
	"math.Abs":                         "f64_abs",
	"maps.Clone":                       "~map_clone",
	"time.runtimeNow":                  "sys_now",
	"time.now":                         "sys_now",
	"time.runtimeNano":                 "sys_nanotime",
	"time.initLocal":                   "noop",
	"time.runtimeIsBubbled":            "ret_false",
	"math.FMA":                         "f64_fma",
	"math.Float64bits":                 "f64_bits",
	"math.Float64frombits":             "f64_from_bits",
}

// replaceFn are Go functions that package sys has another version of.
var replaceFn = map[string]string{
	"sort.Slice":                   "SortSlice",
	"sort.SliceStable":             "SortSliceStable",
	"sort.SliceIsSorted":           "SliceIsSorted",
	"internal/reflectlite.Swapper": "Swapper",
}

// forbidden says whether a package depends so much on Go's own runtime that a translation of it
// makes no sense. The compiler must not reach it.
func forbidden(path string) bool {
	if strings.Contains(path, "/vxstd/") {
		return false
	}
	for _, p := range []string{"runtime", "reflect", "syscall", "net", "testing", "os/signal", "internal/poll", "internal/reflectlite", "internal/runtime", "internal/godebug", "internal/syscall", "golang.org/x/sys", "github.com/klauspost", "embed", "flag"} {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}
