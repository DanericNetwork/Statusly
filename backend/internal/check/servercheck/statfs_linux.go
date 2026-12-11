//go:build linux

package servercheck

import (
	"errors"
	"syscall"
)

// errNotDir is a mount point that is a file, such as /etc/hosts in a
// container: a bind-mounted file, not a disk.
var errNotDir = errors.New("not a directory")

// statfs asks the kernel about the file system at path, which must be a
// directory.
func statfs(path string) (fsStats, error) {
	var info syscall.Stat_t
	if err := syscall.Stat(path, &info); err != nil {
		return fsStats{}, err
	}
	if info.Mode&syscall.S_IFMT != syscall.S_IFDIR {
		return fsStats{}, errNotDir
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return fsStats{}, err
	}
	return fsStats{
		blocks: st.Blocks,
		bfree:  st.Bfree,
		bavail: st.Bavail,
		frsize: blockSize(st.Frsize),
		bsize:  blockSize(st.Bsize),
		fsid:   st.Fsid.X__val,
	}, nil
}

// blockSize turns statfs's block size, signed and 32 bits wide on some
// architectures, into a size. One below 0 makes no sense and counts as 0.
func blockSize[T int32 | int64](v T) uint64 {
	if v < 0 {
		return 0
	}
	return uint64(v) // #nosec G115 -- not negative.
}
