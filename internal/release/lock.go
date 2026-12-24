package release

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

// ErrLocked is returned when another installer or updater already holds the
// install lock. A contender exits without changing the selected runtime
// (FS-10.R13, TS-06.R19).
var ErrLocked = errors.New("another install or update is in progress")

// Lock is a held install lock; call Release when the transaction completes.
type Lock struct {
	f *os.File
	// inherited marks a descriptor another process still holds. Releasing it
	// only closes this copy, because LOCK_UN would unlock the holder too.
	inherited bool
}

// Lock takes the exclusive, non-blocking install lock for this application root.
// The OS releases a flock automatically if the holder crashes, so a stale lock
// never wedges future installs. Returns ErrLocked when a live contender holds it.
func (l *Layout) Lock() (*Lock, error) {
	if err := l.EnsureLayout(); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(l.LockPath(), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock: %w", err)
	}
	if err := flock(f); err != nil {
		f.Close()
		return nil, err
	}
	return &Lock{f: f}, nil
}

func flock(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrLocked
	}
	if err != nil {
		return fmt.Errorf("acquire lock: %w", err)
	}
	return nil
}

// AdoptLock takes over the install lock through an inherited descriptor
// (TS-06.R42). The number alone conveys nothing: the descriptor must be this
// root's physical lock file, and the exclusive flock is claimed or confirmed on
// it. Its open file description is shared with the bootstrap, so the lock
// survives the parent's death until this process exits.
func (l *Layout) AdoptLock(fd int) (*Lock, error) {
	if fd < 3 {
		return nil, fmt.Errorf("invalid install lock descriptor %d", fd)
	}
	// Keep the descriptor out of every program this process starts.
	syscall.CloseOnExec(fd)
	f := os.NewFile(uintptr(fd), "install.lock")
	if f == nil {
		return nil, fmt.Errorf("invalid install lock descriptor %d", fd)
	}
	held, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("inspect inherited install lock: %w", err)
	}
	onDisk, err := os.Lstat(l.LockPath())
	if err != nil || !onDisk.Mode().IsRegular() || !os.SameFile(held, onDisk) {
		f.Close()
		return nil, fmt.Errorf("the inherited descriptor is not the install lock of %s", l.root)
	}
	if err := flock(f); err != nil {
		f.Close()
		return nil, err
	}
	if err := l.EnsureLayout(); err != nil {
		f.Close()
		return nil, err
	}
	return &Lock{f: f, inherited: true}, nil
}

// HandOff arranges for child to continue under this lock and returns the
// arguments that tell it so. Mac writers from released versions understand only
// the marker; every Linux writer verifies the descriptor.
func (lk *Lock) HandOff(child *exec.Cmd) []string {
	if hostTarget.GOOS != "linux" {
		return []string{"--lock-held"}
	}
	child.ExtraFiles = append(child.ExtraFiles, lk.f)
	return []string{"--lock-fd", strconv.Itoa(2 + len(child.ExtraFiles))}
}

// Release unlocks and closes the lock file.
func (lk *Lock) Release() error {
	if lk == nil || lk.f == nil {
		return nil
	}
	var err error
	if !lk.inherited {
		err = syscall.Flock(int(lk.f.Fd()), syscall.LOCK_UN)
	}
	if cerr := lk.f.Close(); err == nil {
		err = cerr
	}
	lk.f = nil
	return err
}
