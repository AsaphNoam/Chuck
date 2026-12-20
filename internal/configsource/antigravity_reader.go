package configsource

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	antigravityFileLimit  = 256 << 10
	antigravityByteLimit  = 2 << 20
	antigravityEntryLimit = 256
	antigravityDepthLimit = 3
)

type sourceEntry struct {
	parent  int
	name    string
	info    unix.Stat_t
	present bool
	stable  bool
}

// Every entry stays anchored to its enumerated parent descriptor until
// verification. Missing entries participate in the same check.
type antigravityReader struct {
	ctx     context.Context
	digest  hash.Hash
	entries []sourceEntry
	dirs    []*os.File
	bytes   int
}

func (r *antigravityReader) close() {
	for _, dir := range r.dirs {
		_ = dir.Close()
	}
}

func (r *antigravityReader) entry(parent int, name string, stable bool) (sourceEntry, error) {
	e := sourceEntry{parent: parent, name: name, stable: stable}
	if err := r.ctx.Err(); err != nil {
		return e, err
	}
	if len(r.entries) == antigravityEntryLimit {
		return e, invalidAntigravity("native configuration entry limit exceeded")
	}
	err := unix.Fstatat(parent, name, &e.info, unix.AT_SYMLINK_NOFOLLOW)
	if err != nil && !errors.Is(err, unix.ENOENT) {
		return e, invalidAntigravity("native configuration metadata is unreadable")
	}
	e.present = err == nil
	r.entries = append(r.entries, e)
	fmt.Fprintf(r.digest, "%q:%t:%v:%v:%v;", name, e.present, e.info.Dev, e.info.Ino, e.info.Mode)
	if stable && e.present {
		fmt.Fprintf(r.digest, "%v:%v:%v:%v;", e.info.Nlink, e.info.Size, e.info.Mtim, e.info.Ctim)
	}
	return e, nil
}

func sameSourceEntry(a, b unix.Stat_t, stable bool) bool {
	if a.Dev != b.Dev || a.Ino != b.Ino || a.Mode != b.Mode {
		return false
	}
	return !stable || (a.Nlink == b.Nlink && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim)
}

func (r *antigravityReader) verify() error {
	for _, e := range r.entries {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		var now unix.Stat_t
		err := unix.Fstatat(e.parent, e.name, &now, unix.AT_SYMLINK_NOFOLLOW)
		if (!e.present && errors.Is(err, unix.ENOENT)) || (e.present && err == nil && sameSourceEntry(e.info, now, e.stable)) {
			continue
		}
		return ErrSourceChanged
	}
	return nil
}

func (r *antigravityReader) open(e sourceEntry, kind uint32) (*os.File, error) {
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	if uint32(e.info.Mode)&unix.S_IFMT != kind || (kind == unix.S_IFREG && e.info.Nlink != 1) {
		return nil, invalidAntigravity("native configuration has an unsupported file type or link")
	}
	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if kind == unix.S_IFDIR {
		flags |= unix.O_DIRECTORY
	}
	fd, err := unix.Openat(e.parent, e.name, flags, 0)
	if err != nil {
		return nil, invalidAntigravity("native configuration changed or could not be opened")
	}
	var opened unix.Stat_t
	if unix.Fstat(fd, &opened) != nil || !sameSourceEntry(e.info, opened, e.stable) {
		_ = unix.Close(fd)
		return nil, ErrSourceChanged
	}
	return os.NewFile(uintptr(fd), "antigravity-source"), nil
}

func (r *antigravityReader) directory(parent int, name string, stable bool) (*os.File, error) {
	e, err := r.entry(parent, name, stable)
	if err != nil || !e.present {
		return nil, err
	}
	dir, err := r.open(e, unix.S_IFDIR)
	if err != nil {
		return nil, err
	}
	r.dirs = append(r.dirs, dir)
	return dir, nil
}

func (r *antigravityReader) root(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return nil, invalidAntigravity("native configuration root is invalid")
	}
	dir, err := r.directory(unix.AT_FDCWD, "/", false)
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if err != nil || dir == nil {
			return nil, err
		}
		dir, err = r.directory(int(dir.Fd()), part, false)
	}
	return dir, err
}

func (r *antigravityReader) read(dir *os.File, name string) ([]byte, error) {
	e, err := r.entry(int(dir.Fd()), name, true)
	if err != nil || !e.present {
		return nil, err
	}
	limit := min(antigravityFileLimit, antigravityByteLimit-r.bytes)
	if e.info.Size < 0 || e.info.Size > int64(limit) {
		return nil, invalidAntigravity("native configuration byte limit exceeded")
	}
	if err := r.verify(); err != nil {
		return nil, err
	}
	file, err := r.open(e, unix.S_IFREG)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if err := r.verify(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, invalidAntigravity("native configuration file is unreadable")
	}
	r.bytes += len(data)
	if len(data) > limit {
		return nil, invalidAntigravity("native configuration byte limit exceeded")
	}
	var after unix.Stat_t
	if int64(len(data)) != e.info.Size || unix.Fstat(int(file.Fd()), &after) != nil || !sameSourceEntry(e.info, after, true) {
		return nil, ErrSourceChanged
	}
	fmt.Fprintf(r.digest, "%x;", sha256.Sum256(data))
	return data, nil
}

func (r *antigravityReader) inventory(dir *os.File, depth int) (int, error) {
	remaining := antigravityEntryLimit - len(r.entries)
	names, err := dir.Readdirnames(remaining + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, invalidAntigravity("native customization inventory is unreadable")
	}
	if len(names) > remaining || (depth >= antigravityDepthLimit && len(names) != 0) {
		return 0, invalidAntigravity("native customization inventory limit exceeded")
	}
	sort.Strings(names)
	count := 0
	for _, name := range names {
		e, err := r.entry(int(dir.Fd()), name, true)
		if err != nil {
			return 0, err
		}
		if !e.present {
			return 0, ErrSourceChanged
		}
		switch uint32(e.info.Mode) & unix.S_IFMT {
		case unix.S_IFDIR:
			child, err := r.open(e, unix.S_IFDIR)
			if err != nil {
				return 0, err
			}
			r.dirs = append(r.dirs, child)
			n, err := r.inventory(child, depth+1)
			if err != nil {
				return 0, err
			}
			count += n
		case unix.S_IFREG:
			if e.info.Nlink != 1 {
				return 0, invalidAntigravity("native customization has an unsupported link")
			}
			count++
		default:
			return 0, invalidAntigravity("native customization has an unsupported file type")
		}
	}
	return count, nil
}
