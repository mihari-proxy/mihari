package platform

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// A PID directory's inode distinguishes its lifetime when Linux recycles its
// numeric PID. Both fields are already in getdents64, avoiding a stat per PID.
type procDirectory struct {
	name  string
	inode uint64
}

func procDirectories(ctx context.Context, root string) (map[procDirectory]bool, error) {
	dir, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	result := map[procDirectory]bool{}
	var buffer [32768]byte
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := unix.ReadDirent(int(dir.Fd()), buffer[:])
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return result, nil
		}
		// linux_dirent64: ino64, off64, reclen16, type8, NUL-terminated name.
		for raw := buffer[:n]; len(raw) > 0; {
			const nameOffset = 19
			if len(raw) <= nameOffset {
				return nil, unix.EIO
			}
			size := int(binary.NativeEndian.Uint16(raw[16:18]))
			if size <= nameOffset || size > len(raw) {
				return nil, unix.EIO
			}
			name, _, ok := bytes.Cut(raw[nameOffset:size], []byte{0})
			if !ok {
				return nil, unix.EIO
			}
			if pid, err := strconv.Atoi(string(name)); err == nil && pid > 0 {
				ino := binary.NativeEndian.Uint64(raw[:8])
				if ino <= 1 {
					return nil, unix.EIO
				}
				result[procDirectory{string(name), ino}] = true
			}
			raw = raw[size:]
		}
	}
}
