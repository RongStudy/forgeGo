//go:build unix

package config

import (
	"os"

	"golang.org/x/sys/unix"
)

func openSource(root *os.Root, name string) (*os.File, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	// name is a single ReadDir entry. O_NONBLOCK avoids hanging on a FIFO
	// substituted after Lstat; readSource verifies the actual file type.
	for {
		fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(fd), name), nil
	}
}
