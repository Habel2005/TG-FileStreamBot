package transcode

import (
	"EverythingSuckz/fsb/config"
	"EverythingSuckz/fsb/internal/stream"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/celestix/gotgproto"
	"github.com/gotd/td/tg"
	"go.uber.org/zap"
)

const (
	maxSessions    = 6
	sessionIdleTTL = 90 * time.Second
)

type Session struct {
	Dir         string
	mu          sync.Mutex
	lastAccess  time.Time
	cmd         *exec.Cmd
	finished    bool
	client      *gotgproto.Client
	location    tg.InputFileLocationClass
	size        int64
	startSecond float64
}

var sessions = struct {
	sync.RWMutex
	items map[string]*Session
	keys  map[string]string
}{items: make(map[string]*Session), keys: make(map[string]string)}

var cleanupOnce sync.Once

func command(dir, sourceURL, sourceKey string, height int, startSecond float64) *exec.Cmd {
	playlist := filepath.Join(dir, "index.m3u8")
	segments := filepath.Join(dir, "segment-%06d.ts")
	args := []string{"-hide_banner", "-loglevel", "warning"}
	if startSecond > 0 {
		args = append(args, "-ss", strconv.FormatFloat(startSecond, 'f', 3, 64))
	}
	args = append(args,
		"-protocol_whitelist", "http,tcp", "-format_whitelist", "mov,matroska,webm,avi,mpeg,mpegts,flv,asf,ogg,mp4,m4a,3gp,3g2,mj2",
		"-headers", "X-Source-Key: "+sourceKey+"\r\n", "-seekable", "1", "-readrate", "1.1", "-i", sourceURL,
		"-map", "0:v:0?", "-map", "0:a:0?",
		"-vf", fmt.Sprintf("scale=-2:%d", height),
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "28", "-maxrate", "6M", "-bufsize", "12M", "-pix_fmt", "yuv420p",
		"-force_key_frames", "expr:gte(t,n_forced*6)", "-sc_threshold", "0",
		"-c:a", "aac", "-b:a", "96k",
		"-f", "hls", "-hls_time", "6", "-hls_list_size", "8",
		"-hls_flags", "delete_segments+independent_segments+temp_file",
		"-hls_segment_filename", segments, playlist)

	cmd := exec.Command("ffmpeg", args...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	return cmd
}

func StartOrGet(key string, client *gotgproto.Client, location tg.InputFileLocationClass, size int64, height int, startSecond float64, log *zap.Logger) (string, *Session, error) {
	return startNew(key, client, location, size, height, startSecond, log)
}

func startNew(key string, client *gotgproto.Client, location tg.InputFileLocationClass, size int64, height int, startSecond float64, log *zap.Logger) (string, *Session, error) {
	if size <= 0 {
		return "", nil, fmt.Errorf("invalid source size: %d", size)
	}
	if height < 144 {
		height = 144
	}
	if height > 1080 {
		height = 1080
	}
	if startSecond < 0 {
		startSecond = 0
	}

	sessions.Lock()
	defer sessions.Unlock()
	if id, ok := sessions.keys[key]; ok {
		if s := sessions.items[id]; s != nil {
			s.mu.Lock()
			finished := s.finished
			if !finished {
				s.lastAccess = time.Now()
			}
			s.mu.Unlock()
			if !finished {
				return id, s, nil
			}
		}
	}

	if len(sessions.items) >= maxSessions || config.ValueOf.Lockdown {
		return "", nil, fmt.Errorf("transcoder unavailable")
	}
	id, err := randomID()
	if err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp("", "fsb-hls-")
	if err != nil {
		return "", nil, err
	}

	sourceKey, err := randomID()
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, err
	}
	server := &http.Server{Handler: sourceHandler(id, sourceKey, log), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	sourceURL := "http://" + listener.Addr().String() + "/source"

	cmd := command(dir, sourceURL, sourceKey, height, startSecond)
	s := &Session{Dir: dir, lastAccess: time.Now(), cmd: cmd, client: client, location: location, size: size, startSecond: startSecond}
	if err := cmd.Start(); err != nil {
		_ = listener.Close()
		_ = os.RemoveAll(dir)
		return "", nil, fmt.Errorf("failed to start ffmpeg")
	}
	sessions.items[id] = s
	sessions.keys[key] = id
	go server.Serve(listener)
	go func() {
		err := cmd.Wait()
		_ = server.Close()
		s.mu.Lock()
		s.finished = true
		s.mu.Unlock()
		if err != nil {
			log.Warn("transcoder_stopped")
		}
	}()
	cleanupOnce.Do(func() { go cleanupLoop() })
	return id, s, nil
}

func Start(client *gotgproto.Client, location tg.InputFileLocationClass, size int64, height int, log *zap.Logger) (string, *Session, error) {
	key, err := randomID()
	if err != nil {
		return "", nil, err
	}
	return startNew(key, client, location, size, height, 0, log)
}

// Each transcoder has an independent loopback listener and random key. The
// public Gin router has no route to this handler, even with gateway credentials.
func sourceHandler(id, key string, log *zap.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if config.ValueOf.Lockdown || r.URL.Path != "/source" || (r.Method != "GET" && r.Method != "HEAD") ||
			subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Source-Key")), []byte(key)) != 1 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		serveSource(w, r, id, log)
	})
}

func Touch(id string) (*Session, bool) {
	sessions.RLock()
	s := sessions.items[id]
	sessions.RUnlock()
	if s == nil {
		return nil, false
	}
	s.mu.Lock()
	s.lastAccess = time.Now()
	s.mu.Unlock()
	return s, true
}

func IsFinished(s *Session) bool { s.mu.Lock(); finished := s.finished; s.mu.Unlock(); return finished }

func FilePath(s *Session, name string) (string, bool) {
	name = filepath.Base(name)
	if name != "index.m3u8" && !strings.HasSuffix(name, ".ts") {
		return "", false
	}
	path := filepath.Join(s.Dir, name)
	if _, err := os.Stat(path); err != nil {
		return "", false
	}
	return path, true
}

func serveSource(w http.ResponseWriter, r *http.Request, id string, log *zap.Logger) {
	sessions.RLock()
	s := sessions.items[id]
	sessions.RUnlock()
	if s == nil {
		http.NotFound(w, r)
		return
	}
	s.mu.Lock()
	client, location, size := s.client, s.location, s.size
	s.mu.Unlock()
	if client == nil || size <= 0 {
		http.Error(w, "invalid source session", http.StatusServiceUnavailable)
		return
	}

	rangeHeader := r.Header.Get("Range")
	var start, end int64
	if rangeHeader == "" {
		start, end = 0, size-1
	} else {
		if !strings.HasPrefix(rangeHeader, "bytes=") {
			http.Error(w, "invalid range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		parts := strings.Split(strings.TrimPrefix(rangeHeader, "bytes="), "-")
		if len(parts) != 2 {
			http.Error(w, "invalid range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		var err error
		start, err = strconv.ParseInt(parts[0], 10, 64)
		if err != nil || start < 0 || start >= size {
			http.Error(w, "invalid range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		end = size - 1
		if parts[1] != "" {
			end, err = strconv.ParseInt(parts[1], 10, 64)
			if err != nil || end < start {
				http.Error(w, "invalid range", http.StatusRequestedRangeNotSatisfiable)
				return
			}
			if end >= size {
				end = size - 1
			}
		}
	}
	length := end - start + 1
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	w.Header().Set("Content-Type", "video/mp4")
	if rangeHeader != "" {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	if r.Method == http.MethodHead {
		return
	}

	pipe, err := stream.NewStreamPipe(r.Context(), client, location, start, end, log)
	if err != nil {
		http.Error(w, "telegram source unavailable", http.StatusBadGateway)
		return
	}
	defer pipe.Close()
	if _, err := io.CopyN(w, pipe, length); err != nil {
		log.Debug("source_closed")
	}
}

func Remove(id string) {
	sessions.Lock()
	s := sessions.items[id]
	delete(sessions.items, id)
	for key, sessionID := range sessions.keys {
		if sessionID == id {
			delete(sessions.keys, key)
		}
	}
	sessions.Unlock()
	if s != nil {
		s.mu.Lock()
		if s.cmd != nil && s.cmd.Process != nil && !s.finished {
			_ = s.cmd.Process.Kill()
		}
		s.mu.Unlock()
		_ = os.RemoveAll(s.Dir)
	}
}

func cleanupLoop() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		now := time.Now()
		var expired []string
		sessions.RLock()
		for id, s := range sessions.items {
			s.mu.Lock()
			last := s.lastAccess
			s.mu.Unlock()
			if now.Sub(last) > sessionIdleTTL {
				expired = append(expired, id)
			}
		}
		sessions.RUnlock()
		for _, id := range expired {
			Remove(id)
		}
	}
}

func randomID() (string, error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
