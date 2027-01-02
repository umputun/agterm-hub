package hub

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	lockFile  = "server.lock"
	lockTries = 10

	// handedLock names the open file of the lock that the last version left to this one
	handedLock = "AGTERM_HUB_LOCK"
)

// ErrRunning says that another server has this state folder.
var ErrRunning = errors.New("agterm-hub runs already")

// Lock keeps every other server out of a state folder until it is released or the process ends.
type Lock struct{ file *os.File }

// Take gets the lock of a state folder, also the one that the last version left with HandOver. It is ErrRunning when
// another server has it.
func Take(ctx context.Context, folder string) (*Lock, error) {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, fmt.Errorf("make the state folder: %w", err)
	}
	path := filepath.Join(folder, lockFile)
	if l := handed(path); l != nil {
		return l, nil
	}
	l, err := take(path)
	for range lockTries {
		if !errors.Is(err, ErrRunning) {
			break
		}
		// who looks whether a server runs has the lock for a moment
		pause(ctx)
		l, err = take(path)
	}
	return l, err
}

func take(path string) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // the program's own folder
	if err != nil {
		return nil, fmt.Errorf("open the lock of the server: %w", err)
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			err = ErrRunning
		}
		return nil, errors.Join(err, f.Close())
	}
	return &Lock{f}, nil
}

// handed is the lock of the last version, nil when there is none.
func handed(path string) *Lock {
	fd, err := strconv.Atoi(os.Getenv(handedLock)) //nolint:forbidigo // the last version leaves it there for this one
	_ = os.Unsetenv(handedLock)
	if err != nil || fd <= int(os.Stderr.Fd()) {
		return nil
	}
	var own, there syscall.Stat_t
	if syscall.Fstat(fd, &own) != nil || syscall.Stat(path, &there) != nil || own.Dev != there.Dev || own.Ino != there.Ino {
		return nil
	}
	// a lock that is held already is taken again, while an open file without it says nothing
	if syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return nil
	}
	syscall.CloseOnExec(fd)
	return &Lock{os.NewFile(uintptr(fd), path)}
}

// Release lets the next server in.
func (l *Lock) Release() { _ = l.file.Close() }

// HandOver has another program go on in this process, which keeps the lock. It returns only when that failed.
func (l *Lock) HandOver(program string, args, env []string) error {
	// a child that starts right now would keep the lock too
	syscall.ForkLock.Lock()
	defer syscall.ForkLock.Unlock()
	if _, err := unix.FcntlInt(l.file.Fd(), unix.F_SETFD, 0); err != nil {
		return fmt.Errorf("keep the lock: %w", err)
	}
	defer syscall.CloseOnExec(int(l.file.Fd()))
	err := syscall.Exec(program, append([]string{program}, args...), append(env, handedLock+"="+strconv.Itoa(int(l.file.Fd())))) //nolint:gosec // the path of this program
	return fmt.Errorf("start %s: %w", program, err)
}

// Held tells whether a server has a state folder, also one that does not answer yet or any more.
func Held(folder string) bool {
	l, err := take(filepath.Join(folder, lockFile))
	if err != nil {
		return errors.Is(err, ErrRunning)
	}
	l.Release()
	return false
}
