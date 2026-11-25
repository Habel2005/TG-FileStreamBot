package routes

import (
	"EverythingSuckz/fsb/config"
	"EverythingSuckz/fsb/internal/bot"
	"EverythingSuckz/fsb/internal/stream"
	"EverythingSuckz/fsb/internal/transcode"
	"EverythingSuckz/fsb/internal/types"
	"EverythingSuckz/fsb/internal/utils"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gotd/td/tg"
	range_parser "github.com/quantumsheep/range-parser"
	"go.uber.org/zap"
)

var (
	log          *zap.Logger
	cacheMu      sync.Mutex
	inFlightLock sync.Mutex
	inFlightKeys = make(map[string]*sync.Mutex)
)

type cacheConfig struct {
	dir   string
	maxMB int64
}

func getCacheConfig() cacheConfig {
	dir := os.Getenv("CACHE_DIR")
	if dir == "" {
		dir = "/app/cache"
	}
	maxMB := int64(5120)
	if raw := os.Getenv("CACHE_MAX_MB"); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			maxMB = parsed
		}
	}
	return cacheConfig{dir: dir, maxMB: maxMB}
}

func cacheKeyHash(messageID int, authHash string, file *types.File) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%s:%d:%d", messageID, authHash, file.ID, file.FileSize)))
	return hex.EncodeToString(sum[:])
}

func getKeyMutex(key string) *sync.Mutex {
	inFlightLock.Lock()
	defer inFlightLock.Unlock()
	m, ok := inFlightKeys[key]
	if !ok {
		m = &sync.Mutex{}
		inFlightKeys[key] = m
	}
	return m
}

func enforceCacheLimit(cfg cacheConfig) {
	cacheMu.Lock()
	defer cacheMu.Unlock()

	maxBytes := cfg.maxMB * 1024 * 1024
	entries, err := os.ReadDir(cfg.dir)
	if err != nil {
		return
	}

	type fileEntry struct {
		path    string
		size    int64
		modTime time.Time
	}

	var files []fileEntry
	var totalBytes int64

	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		fullPath := filepath.Join(cfg.dir, e.Name())
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, fileEntry{
			path:    fullPath,
			size:    info.Size(),
			modTime: info.ModTime(),
		})
		totalBytes += info.Size()
	}

	if totalBytes <= maxBytes {
		return
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.Before(files[j].modTime)
	})

	for _, f := range files {
		if totalBytes <= maxBytes {
			break
		}
		if err := os.Remove(f.path); err == nil {
			totalBytes -= f.size
		}
	}
}

func (e *allRoutes) LoadHome(r *Route) {
	log = e.log.Named("Stream")
	defer log.Info("Loaded stream route")
	r.Engine.GET("/stream/:messageID", getStreamRoute)
	r.Engine.GET("/hls/:sessionID/*filename", getHLSFile)
	r.Engine.Any("/hls-source/:sessionID", getHLSSource)
}

func getStreamRoute(ctx *gin.Context) {
	w := ctx.Writer
	r := ctx.Request

	ctx.Header("Access-Control-Allow-Origin", "*")
	ctx.Header("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges")

	messageID, err := strconv.Atoi(ctx.Param("messageID"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	authHash := ctx.Query("hash")
	if authHash == "" {
		http.Error(w, "missing hash param", http.StatusBadRequest)
		return
	}

	worker := bot.GetNextWorker()
	file, err := utils.TimeFuncWithResult(log, "FileFromMessage", func() (*types.File, error) {
		return utils.FileFromMessage(ctx, worker.Client, messageID)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	expectedHash := utils.PackFile(file.FileName, file.FileSize, file.MimeType, file.ID)
	if !utils.CheckHash(authHash, expectedHash) {
		http.Error(w, "invalid hash", http.StatusBadRequest)
		return
	}

	if r.Method == http.MethodGet && strings.HasPrefix(strings.ToLower(file.MimeType), "video/") && config.ValueOf.TranscodeEnabled {
		requested := ctx.Query("transcode")
		if requested != "off" {
			height := config.ValueOf.TranscodeHeight
			if requested != "" {
				height, err = strconv.Atoi(requested)
				if err != nil || height <= 0 {
					http.Error(w, "invalid transcode height", http.StatusBadRequest)
					return
				}
			}

			startSecond := 0.0
			if rawStart := ctx.Query("start"); rawStart != "" {
				startSecond, err = strconv.ParseFloat(rawStart, 64)
				if err != nil || startSecond < 0 {
					http.Error(w, "invalid start parameter", http.StatusBadRequest)
					return
				}
			}

			key := fmt.Sprintf("%d:%d:%d:%.3f", file.ID, file.FileSize, height, startSecond)
			sessionID, _, startErr := transcode.StartOrGet(key, worker.Client, file.Location, file.FileSize, height, startSecond, log)
			if startErr != nil {
				log.Error("Failed to start transcoder", zap.Error(startErr))
				http.Error(w, "failed to start transcoder", http.StatusServiceUnavailable)
				return
			}
			ctx.Redirect(http.StatusFound, "/hls/"+sessionID+"/index.m3u8")
			return
		}
	}

	if file.FileSize == 0 {
		res, err := worker.Client.API().UploadGetFile(ctx, &tg.UploadGetFileRequest{Location: file.Location, Offset: 0, Limit: 1024 * 1024})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		result, ok := res.(*tg.UploadFile)
		if !ok {
			http.Error(w, "unexpected response", http.StatusInternalServerError)
			return
		}
		fileBytes := result.GetBytes()
		ctx.Header("Content-Disposition", fmt.Sprintf("inline; filename=\"%s\"", file.FileName))
		if r.Method != "HEAD" {
			ctx.Data(http.StatusOK, file.MimeType, fileBytes)
		}
		return
	}

	ctx.Header("Accept-Ranges", "bytes")
	var start, end int64
	rangeHeader := r.Header.Get("Range")
	isRange := rangeHeader != ""
	if !isRange {
		start, end = 0, file.FileSize-1
	} else {
		ranges, err := range_parser.Parse(file.FileSize, rangeHeader)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		start, end = ranges[0].Start, ranges[0].End
		ctx.Header("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, file.FileSize))
		log.Info("Content-Range", zap.Int64("start", start), zap.Int64("end", end), zap.Int64("fileSize", file.FileSize))
	}

	contentLength := end - start + 1
	mimeType := file.MimeType
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	ctx.Header("Content-Type", mimeType)
	ctx.Header("Content-Length", strconv.FormatInt(contentLength, 10))
	disposition := "inline"
	if ctx.Query("d") == "true" {
		disposition = "attachment"
	}
	ctx.Header("Content-Disposition", fmt.Sprintf("%s; filename=\"%s\"", disposition, file.FileName))

	cfg := getCacheConfig()
	_ = os.MkdirAll(cfg.dir, 0o755)
	keyHash := cacheKeyHash(messageID, authHash, file)
	cachePath := filepath.Join(cfg.dir, keyHash+".bin")

	keyMu := getKeyMutex(keyHash)
	keyMu.Lock()

	// Serve from disk cache if already complete and matching expected size
	if info, statErr := os.Stat(cachePath); statErr == nil && info.Size() == file.FileSize {
		now := time.Now()
		_ = os.Chtimes(cachePath, now, now)
		keyMu.Unlock()

		f, openErr := os.Open(cachePath)
		if openErr != nil {
			http.Error(w, "failed to open cached file", http.StatusInternalServerError)
			return
		}
		defer f.Close()

		if isRange {
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.WriteHeader(http.StatusOK)
		}

		section := io.NewSectionReader(f, start, contentLength)
		if _, err := io.Copy(w, section); err != nil && !utils.IsClientDisconnectError(err) {
			log.Error("Error serving cached file", zap.Error(err))
		}
		return
	}

	// Cache miss: download full file to temp file while streaming requested slice to client
	tmpPath := fmt.Sprintf("%s.%d.tmp", cachePath, time.Now().UnixNano())
	tmpFile, createErr := os.Create(tmpPath)
	if createErr != nil {
		keyMu.Unlock()
		log.Warn("Cache file create failed, falling back to direct pipe", zap.Error(createErr))
		if isRange {
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		pipe, err := stream.NewStreamPipe(ctx, worker.Client, file.Location, start, end, log)
		if err != nil {
			log.Error("Failed to create stream pipe", zap.Error(err))
			return
		}
		defer pipe.Close()
		if _, err := io.CopyN(w, pipe, contentLength); err != nil && !utils.IsClientDisconnectError(err) {
			log.Error("Error while copying stream", zap.Error(err))
		}
		return
	}

	fullPipe, pipeErr := stream.NewStreamPipe(ctx, worker.Client, file.Location, 0, file.FileSize-1, log)
	if pipeErr != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		keyMu.Unlock()
		log.Error("Failed to create full stream pipe for cache", zap.Error(pipeErr))
		return
	}

	if isRange {
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.WriteHeader(http.StatusOK)
	}

	// Tee full stream into tmpFile while extracting [start..end] for current client
	var writtenToTmp int64
	tee := io.TeeReader(fullPipe, tmpFile)

	var copyErr error
	if start > 0 {
		if _, err := io.CopyN(io.Discard, tee, start); err != nil {
			copyErr = err
		}
	}
	if copyErr == nil {
		if _, err := io.CopyN(w, tee, contentLength); err != nil {
			copyErr = err
		}
	}
	// Finish writing remainder of file to tmpFile if client disconnected early or requested a range
	if copyErr == nil || utils.IsClientDisconnectError(copyErr) {
		n, remErr := io.Copy(tmpFile, fullPipe)
		writtenToTmp = file.FileSize
		_ = n
		if remErr != nil && copyErr == nil {
			copyErr = remErr
		}
	}

	_ = fullPipe.Close()
	_ = tmpFile.Close()

	if info, stErr := os.Stat(tmpPath); stErr == nil && info.Size() == file.FileSize && writtenToTmp >= 0 {
		if renErr := os.Rename(tmpPath, cachePath); renErr == nil {
			go enforceCacheLimit(cfg)
		} else {
			_ = os.Remove(tmpPath)
		}
	} else {
		_ = os.Remove(tmpPath)
	}

	keyMu.Unlock()

	if copyErr != nil && !utils.IsClientDisconnectError(copyErr) {
		log.Error("Error while copying stream", zap.Error(copyErr))
	}
}

func getHLSFile(ctx *gin.Context) {
	sessionID := ctx.Param("sessionID")
	name := filepath.Base(ctx.Param("filename"))
	if name == "." || name == "" {
		name = "index.m3u8"
	}

	session, ok := transcode.Touch(sessionID)
	if !ok {
		http.Error(ctx.Writer, "stream session expired", http.StatusNotFound)
		return
	}

	var path string
	for i := 0; i < 450; i++ {
		if candidate, exists := transcode.FilePath(session, name); exists {
			path = candidate
			break
		}
		if transcode.IsFinished(session) {
			break
		}
		select {
		case <-ctx.Request.Context().Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
	if path == "" {
		if transcode.IsFinished(session) {
			http.Error(ctx.Writer, "transcoder stopped before creating requested HLS file", http.StatusServiceUnavailable)
		} else {
			http.Error(ctx.Writer, "stream segment not ready", http.StatusGatewayTimeout)
		}
		return
	}

	if strings.HasSuffix(name, ".m3u8") {
		ctx.Header("Content-Type", "application/vnd.apple.mpegurl")
		ctx.Header("Cache-Control", "no-cache, no-store, must-revalidate")
	} else {
		ctx.Header("Content-Type", "video/mp2t")
		ctx.Header("Cache-Control", "public, max-age=60")
	}
	ctx.Header("Access-Control-Allow-Origin", "*")
	http.ServeFile(ctx.Writer, ctx.Request, path)
}

func getHLSSource(ctx *gin.Context) {
	transcode.ServeSource(ctx.Writer, ctx.Request, ctx.Param("sessionID"), log)
}
