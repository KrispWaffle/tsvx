// Package maphash replaces the standard package of that name with the hash of the runtime.
package maphash

import "github.com/microsoft/TypeScript/tsc/internal/vxstd/sys"

type Seed struct{ s uint64 }

func MakeSeed() Seed                    { return Seed{1} }
func String(seed Seed, s string) uint64 { return sys.Hash(s) }
