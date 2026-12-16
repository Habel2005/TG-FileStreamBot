package routes

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"time"
)

// One process owns the cache directory. Reserve space before downloading.
// A concurrent seek never waits for a full cache fill.
var disk = struct {
	sync.Mutex
	pending map[string]int64
}{pending: make(map[string]int64)}
var temporaryName = regexp.MustCompile(`^[a-f0-9]{64}\.bin\.[0-9]+\.tmp$`)
var cacheName = regexp.MustCompile(`^[a-f0-9]{64}\.bin$`)

func cacheDirectory() string {
	if dir := os.Getenv("CACHE_DIR"); dir != "" {
		return dir
	}
	return "/app/cache"
}

func reserve(path string, size int64) bool {
	disk.Lock()
	defer disk.Unlock()
	mb, err := strconv.ParseInt(os.Getenv("CACHE_MAX_MB"), 10, 32)
	if err != nil || mb <= 0 {
		mb = 5120
	}
	budget := mb << 20
	if size <= 0 || size > budget || disk.pending[path] != 0 {
		return false
	}
	for _, n := range disk.pending {
		budget -= n
	}
	if size > budget {
		return false
	}
	dir := filepath.Dir(path)
	if os.MkdirAll(dir, 0700) != nil {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	var files []os.FileInfo
	for _, e := range entries {
		// Count incomplete files left behind by a previous process.
		if temporaryName.MatchString(e.Name()) && disk.pending[filepath.Join(dir, e.Name()[:68])] == 0 {
			if info, err := e.Info(); err == nil {
				budget -= info.Size()
			}
		}
		if !cacheName.MatchString(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			files = append(files, info)
			budget -= info.Size()
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].ModTime().Before(files[j].ModTime()) })
	count := len(files) + len(disk.pending)
	for _, f := range files {
		if size <= budget && count < 8192 {
			break
		}
		if os.Remove(filepath.Join(dir, f.Name())) == nil {
			budget += f.Size()
			count--
		}
	}
	if size > budget || count >= 8192 {
		return false
	}
	disk.pending[path] = size
	return true
}

func copyMedia(w io.Writer, source io.Reader, path string, start, length, size int64) error {
	if start != 0 || length != size || !reserve(path, size) {
		_, err := io.CopyN(w, source, length)
		return err
	}
	defer func() { disk.Lock(); delete(disk.pending, path); disk.Unlock() }()
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		_, err = io.CopyN(w, source, length)
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	// Disk errors should only disable caching, never truncate a client's download.
	cache := &bestEffort{file: tmp}
	_, err = io.CopyN(w, io.TeeReader(source, cache), length)
	if tmp.Close() == nil && err == nil && !cache.failed {
		_ = os.Rename(tmp.Name(), path)
	}
	return err
}

type bestEffort struct {
	file   *os.File
	failed bool
}

func (b *bestEffort) Write(p []byte) (int, error) {
	if !b.failed {
		_, err := b.file.Write(p)
		b.failed = err != nil
	}
	return len(p), nil
}

func openCached(path string, size int64) *os.File {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		_ = f.Close()
		return nil
	}
	now := time.Now()
	_ = os.Chtimes(path, now, now)
	return f
}
