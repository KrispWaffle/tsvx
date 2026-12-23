// Package cpuid reports no special instructions, so the hash functions use their general versions.
package cpuid

type FeatureID int

const (
	AVX2 FeatureID = iota
	SSE2
	AVX512F
)

type CPUInfo struct{}

func (c *CPUInfo) Has(id FeatureID) bool { return false }

var CPU CPUInfo
