package rsi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

func (c Catalog) lock(ctx context.Context, name string, exclusive bool) (*os.File, error) {
	if err := os.MkdirAll(c.Root, 0700); err != nil {
		return nil, err
	}
	fd, err := unix.Open(filepath.Join(c.Root, name), unix.O_CREAT|unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	mode := unix.LOCK_SH
	if exclusive {
		mode = unix.LOCK_EX
	}
	for ctx.Err() == nil {
		err = unix.Flock(fd, mode|unix.LOCK_NB)
		if err == nil {
			return file, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			file.Close()
			return nil, err
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
		}
	}
	file.Close()
	return nil, ctx.Err()
}
