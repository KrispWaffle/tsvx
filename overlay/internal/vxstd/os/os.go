// Package os replaces the standard package of that name with calls of the runtime.
package os

import (
	"io"
	"io/fs"
	"sort"
	"time"

	"github.com/microsoft/TypeScript/tsc/internal/vxstd/sys"
)

const (
	O_RDONLY = 0
	O_WRONLY = 1
	O_RDWR   = 2
	O_APPEND = 0x400
	O_CREATE = 0x40
	O_EXCL   = 0x80
	O_SYNC   = 0x101000
	O_TRUNC  = 0x200

	PathSeparator     = '/'
	PathListSeparator = ':'
	DevNull           = "/dev/null"

	ModeDir     = fs.ModeDir
	ModeSymlink = fs.ModeSymlink
	ModePerm    = fs.ModePerm
)

type (
	FileMode  = fs.FileMode
	FileInfo  = fs.FileInfo
	DirEntry  = fs.DirEntry
	PathError = fs.PathError
)

var (
	ErrNotExist   = fs.ErrNotExist
	ErrExist      = fs.ErrExist
	ErrPermission = fs.ErrPermission
	ErrInvalid    = fs.ErrInvalid

	Args   = sys.Args()
	Stdin  = &File{0, "/dev/stdin"}
	Stdout = &File{1, "/dev/stdout"}
	Stderr = &File{2, "/dev/stderr"}
)

type File struct {
	fd   int
	name string
}

func (f *File) Name() string { return f.name }
func (f *File) Fd() uintptr  { return uintptr(f.fd) }

func (f *File) Write(b []byte) (int, error) { return f.WriteString(string(b)) }

func (f *File) WriteString(s string) (int, error) {
	n := 0
	for n < len(s) {
		k := sys.Write(f.fd, s[n:])
		if k < 0 {
			return n, failure("write", f.name)
		}
		n += k
	}
	return n, nil
}

func (f *File) Read(b []byte) (int, error) {
	n := sys.Read(f.fd, b)
	if n < 0 {
		return 0, failure("read", f.name)
	}
	if n == 0 && len(b) > 0 {
		return 0, io.EOF
	}
	return n, nil
}

func (f *File) Close() error {
	if sys.Close(f.fd) != 0 {
		return failure("close", f.name)
	}
	return nil
}

func (f *File) Stat() (FileInfo, error) { return Stat(f.name) }

type errno int

func (e errno) Error() string {
	switch e {
	case 1:
		return "operation not permitted"
	case 2:
		return "no such file or directory"
	case 13:
		return "permission denied"
	case 17:
		return "file exists"
	case 20:
		return "not a directory"
	case 21:
		return "is a directory"
	case 39:
		return "directory not empty"
	}
	return "error " + sys.Itoa(int(e))
}

func (e errno) Is(target error) bool {
	switch target {
	case fs.ErrPermission:
		return e == 1 || e == 13
	case fs.ErrExist:
		return e == 17 || e == 39
	case fs.ErrNotExist:
		return e == 2
	}
	return false
}

func failure(op, path string) error {
	return &PathError{Op: op, Path: path, Err: errno(sys.Errno())}
}

func underlying(err error) error {
	if p, ok := err.(*PathError); ok {
		return p.Err
	}
	return err
}

func IsNotExist(err error) bool {
	err = underlying(err)
	return err == fs.ErrNotExist || err == errno(2)
}

func IsExist(err error) bool {
	err = underlying(err)
	return err == fs.ErrExist || err == errno(17) || err == errno(39)
}

func Open(name string) (*File, error)   { return OpenFile(name, O_RDONLY, 0) }
func Create(name string) (*File, error) { return OpenFile(name, O_RDWR|O_CREATE|O_TRUNC, 0o666) }

func OpenFile(name string, flag int, perm FileMode) (*File, error) {
	fd := sys.Open(name, flag|0x80000, int(perm.Perm()))
	if fd < 0 {
		return nil, failure("open", name)
	}
	return &File{fd, name}, nil
}

func ReadFile(name string) ([]byte, error) {
	f, err := Open(name)
	if err != nil {
		return nil, err
	}
	size := 512
	if _, n, _, _, ok := sys.Stat(name, true); ok && n > 0 {
		size = int(n) + 1
	}
	b := make([]byte, size)
	n := 0
	for {
		if n == len(b) {
			b = append(b, make([]byte, len(b))...)
		}
		k := sys.Read(f.fd, b[n:])
		if k < 0 {
			err := failure("read", name)
			f.Close()
			return nil, err
		}
		if k == 0 {
			break
		}
		n += k
	}
	f.Close()
	return b[:n], nil
}

func WriteFile(name string, data []byte, perm FileMode) error {
	f, err := OpenFile(name, O_WRONLY|O_CREATE|O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err1 := f.Close(); err1 != nil && err == nil {
		err = err1
	}
	return err
}

func Mkdir(path string, perm FileMode) error {
	if sys.Mkdir(path, int(perm.Perm())) != 0 {
		return failure("mkdir", path)
	}
	return nil
}

func MkdirAll(path string, perm FileMode) error {
	if info, err := Stat(path); err == nil {
		if info.IsDir() {
			return nil
		}
		return &PathError{Op: "mkdir", Path: path, Err: errno(20)}
	}
	i := len(path)
	for i > 0 && path[i-1] == '/' {
		i--
	}
	for i > 0 && path[i-1] != '/' {
		i--
	}
	if i > 1 {
		if err := MkdirAll(path[:i-1], perm); err != nil {
			return err
		}
	}
	err := Mkdir(path, perm)
	if err != nil {
		if info, err1 := Stat(path); err1 == nil && info.IsDir() {
			return nil
		}
	}
	return err
}

func Remove(name string) error {
	if sys.Unlink(name) == 0 || sys.Rmdir(name) == 0 {
		return nil
	}
	return failure("remove", name)
}

func RemoveAll(path string) error {
	info, err := Lstat(path)
	if err != nil {
		if IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.IsDir() {
		entries, _ := ReadDir(path)
		for _, e := range entries {
			if err := RemoveAll(path + "/" + e.Name()); err != nil {
				return err
			}
		}
	}
	return Remove(path)
}

type fileInfo struct {
	name string
	mode FileMode
	size int64
	time time.Time
}

func (i *fileInfo) Name() string       { return i.name }
func (i *fileInfo) Size() int64        { return i.size }
func (i *fileInfo) Mode() FileMode     { return i.mode }
func (i *fileInfo) ModTime() time.Time { return i.time }
func (i *fileInfo) IsDir() bool        { return i.mode.IsDir() }
func (i *fileInfo) Sys() any           { return nil }

func base(path string) string {
	i := len(path)
	for i > 1 && path[i-1] == '/' {
		i--
	}
	path = path[:i]
	for i > 0 && path[i-1] != '/' {
		i--
	}
	if i == len(path) {
		return path
	}
	return path[i:]
}

func stat(op, path string, follow bool) (FileInfo, error) {
	m, size, sec, nsec, ok := sys.Stat(path, follow)
	if !ok {
		return nil, failure(op, path)
	}
	mode := FileMode(m & 0o777)
	switch m & 0xF000 {
	case 0x4000:
		mode |= fs.ModeDir
	case 0xA000:
		mode |= fs.ModeSymlink
	case 0x1000:
		mode |= fs.ModeNamedPipe
	case 0xC000:
		mode |= fs.ModeSocket
	case 0x2000:
		mode |= fs.ModeDevice | fs.ModeCharDevice
	case 0x6000:
		mode |= fs.ModeDevice
	}
	return &fileInfo{base(path), mode, size, time.Unix(sec, nsec)}, nil
}

func Stat(path string) (FileInfo, error)  { return stat("stat", path, true) }
func Lstat(path string) (FileInfo, error) { return stat("lstat", path, false) }

type dirEntry struct {
	dir  string
	name string
	typ  FileMode
}

func (e *dirEntry) Name() string            { return e.name }
func (e *dirEntry) IsDir() bool             { return e.typ.IsDir() }
func (e *dirEntry) Type() FileMode          { return e.typ }
func (e *dirEntry) Info() (FileInfo, error) { return Lstat(e.dir + "/" + e.name) }

func ReadDir(path string) ([]DirEntry, error) {
	names, ok := sys.ReadDir(path)
	if !ok {
		return nil, failure("open", path)
	}
	sort.Slice(names, func(i, j int) bool { return names[i][1:] < names[j][1:] })
	r := make([]DirEntry, 0, len(names))
	for _, n := range names {
		e := &dirEntry{dir: path, name: n[1:]}
		switch n[0] {
		case 4:
			e.typ = fs.ModeDir
		case 10:
			e.typ = fs.ModeSymlink
		case 0:
			if info, err := Lstat(path + "/" + e.name); err == nil {
				e.typ = info.Mode().Type()
			}
		}
		r = append(r, e)
	}
	return r, nil
}

func Getwd() (string, error)               { return sys.Cwd(), nil }
func LookupEnv(name string) (string, bool) { return sys.Getenv(name) }

func Getenv(name string) string {
	s, _ := sys.Getenv(name)
	return s
}

func UserHomeDir() (string, error) { return Getenv("HOME"), nil }

func Executable() (string, error) {
	s, ok := sys.Realpath("/proc/self/exe")
	if !ok {
		return "", failure("readlink", "/proc/self/exe")
	}
	return s, nil
}

func Exit(code int) { sys.Exit(code) }

type Signal interface {
	String() string
	Signal()
}

func IsPathSeparator(c uint8) bool { return c == '/' }

func Readlink(name string) (string, error) {
	s, ok := sys.Readlink(name)
	if !ok {
		return "", failure("readlink", name)
	}
	return s, nil
}

func UserCacheDir() (string, error) {
	if dir := Getenv("XDG_CACHE_HOME"); dir != "" {
		return dir, nil
	}
	if dir := Getenv("HOME"); dir != "" {
		return dir + "/.cache", nil
	}
	return "", ErrNotExist
}

func Chtimes(name string, atime time.Time, mtime time.Time) error {
	if sys.Utimes(name, atime.Unix(), int64(atime.Nanosecond()), mtime.Unix(), int64(mtime.Nanosecond())) != 0 {
		return failure("chtimes", name)
	}
	return nil
}

func Getpid() int { return 1 }

type dirFS string

// DirFS gives the files under dir.
func DirFS(dir string) fs.FS { return dirFS(dir) }

func (dir dirFS) join(name string) string {
	if name == "." {
		return string(dir)
	}
	if n := len(dir); n > 0 && dir[n-1] == '/' {
		return string(dir) + name
	}
	return string(dir) + "/" + name
}

func (dir dirFS) Open(name string) (fs.File, error) {
	f, err := Open(dir.join(name))
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (dir dirFS) ReadFile(name string) ([]byte, error)    { return ReadFile(dir.join(name)) }
func (dir dirFS) ReadDir(name string) ([]DirEntry, error) { return ReadDir(dir.join(name)) }
func (dir dirFS) Stat(name string) (FileInfo, error)      { return Stat(dir.join(name)) }
func (dir dirFS) Lstat(name string) (FileInfo, error)     { return Lstat(dir.join(name)) }
func (dir dirFS) ReadLink(name string) (string, error)    { return Readlink(dir.join(name)) }
