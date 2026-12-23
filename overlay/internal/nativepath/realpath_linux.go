package nativepath

import (
	"os"

	"github.com/microsoft/TypeScript/tsc/internal/vxstd/sys"
)

// Realpath gives the path without symbolic links.
func Realpath(path string) (string, error) {
	p, ok := sys.Realpath(path)
	if !ok {
		return "", os.ErrNotExist
	}
	return p, nil
}
