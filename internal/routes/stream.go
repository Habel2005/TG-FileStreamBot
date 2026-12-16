package routes

import (
	"EverythingSuckz/fsb/config"
	"EverythingSuckz/fsb/internal/bot"
	"EverythingSuckz/fsb/internal/stream"
	"EverythingSuckz/fsb/internal/transcode"
	"EverythingSuckz/fsb/internal/types"
	"EverythingSuckz/fsb/internal/utils"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gotd/td/tg"
	"go.uber.org/zap"
)

var log *zap.Logger

func cacheKeyHash(messageID int, authHash string, file *types.File) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%s:%d:%d", messageID, authHash, file.ID, file.FileSize)))
	return hex.EncodeToString(sum[:])
}

func (e *allRoutes) LoadHome(r *Route) {
	log = e.log.Named("Stream")
	protected := r.Engine.Group("/", gatewayOnly(log))
	protected.GET("/stream/:messageID", getStreamRoute)
	protected.HEAD("/stream/:messageID", getStreamRoute)
	protected.GET("/hls/:sessionID/*filename", getHLSFile)
	protected.HEAD("/hls/:sessionID/*filename", getHLSFile)
}

func getStreamRoute(ctx *gin.Context) {
	w := ctx.Writer
	r := ctx.Request

	messageID, _ := strconv.Atoi(ctx.Param("messageID"))
	authHash := ctx.Query("hash")
	meta, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	worker := bot.GetNextWorker()
	file, err := utils.TimeFuncWithResult(log, "FileFromMessage", func() (*types.File, error) {
		return utils.FileFromMessage(meta, worker.Client, messageID)
	})
	if err != nil {
		ctx.Status(404)
		return
	}

	expectedHash := utils.PackFile(file.FileName, file.FileSize, file.MimeType, file.ID)
	if !utils.CheckHash(authHash, expectedHash) {
		ctx.Status(404)
		return
	}

	if r.Method == http.MethodGet && strings.HasPrefix(strings.ToLower(file.MimeType), "video/") && config.ValueOf.TranscodeEnabled {
		requested := ctx.Query("transcode")
		if requested != "off" && ctx.Query("d") != "true" {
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
				log.Error("Failed to start transcoder")
				http.Error(w, "failed to start transcoder", http.StatusServiceUnavailable)
				return
			}
			ctx.Redirect(http.StatusFound, "/hls/"+sessionID+"/index.m3u8")
			return
		}
	}

	disposition := "inline"
	if ctx.Query("d") == "true" {
		disposition = "attachment"
	}
	ctx.Header("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": file.FileName}))
	mimeType, _, err := mime.ParseMediaType(file.MimeType)
	if err != nil || mimeType == "" {
		mimeType = "application/octet-stream"
	}
	ctx.Header("Content-Type", mimeType)
	if file.FileSize == 0 {
		res, err := worker.Client.API().UploadGetFile(meta, &tg.UploadGetFileRequest{Location: file.Location, Limit: 1024 * 1024})
		result, ok := res.(*tg.UploadFile)
		if err != nil || !ok {
			ctx.Status(502)
			return
		}
		http.ServeContent(w, r, "photo", time.Time{}, bytes.NewReader(result.GetBytes()))
		return
	}
	ctx.Header("Accept-Ranges", "bytes")
	start, end, ok := parseRange(r.Header.Get("Range"), file.FileSize)
	if !ok {
		ctx.Header("Content-Range", fmt.Sprintf("bytes */%d", file.FileSize))
		ctx.Status(416)
		return
	}
	length := end - start + 1
	ctx.Header("Content-Length", strconv.FormatInt(length, 10))
	if r.Header.Get("Range") != "" {
		ctx.Header("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, file.FileSize))
		ctx.Status(http.StatusPartialContent)
	}
	if r.Method == "HEAD" {
		return
	}
	path := filepath.Join(cacheDirectory(), cacheKeyHash(messageID, authHash, file)+".bin")
	if f := openCached(path, file.FileSize); f != nil {
		defer f.Close()
		_, err = io.Copy(w, io.NewSectionReader(f, start, length))
	} else {
		pipe, pipeErr := stream.NewStreamPipe(r.Context(), worker.Client, file.Location, start, end, log)
		if pipeErr != nil {
			ctx.Header("Content-Length", "")
			ctx.Status(502)
			return
		}
		defer pipe.Close()
		err = copyMedia(w, pipe, path, start, length, file.FileSize)
	}
	if err != nil && r.Context().Err() == nil {
		log.Warn("stream_interrupted")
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
	} else {
		ctx.Header("Content-Type", "video/mp2t")
	}
	http.ServeFile(ctx.Writer, ctx.Request, path)
}
