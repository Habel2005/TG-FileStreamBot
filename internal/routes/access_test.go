package routes

import (
	"EverythingSuckz/fsb/config"
	"EverythingSuckz/fsb/internal/bot"
	"EverythingSuckz/fsb/internal/cache"
	"EverythingSuckz/fsb/internal/types"
	"EverythingSuckz/fsb/internal/utils"
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/celestix/gotgproto"
	"github.com/gin-gonic/gin"
	"github.com/gotd/td/tg"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func TestAccess(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	var logs bytes.Buffer
	logger := zap.New(zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(&logs), zap.InfoLevel))
	cfg := config.ValueOf
	secret := strings.Repeat("b", 64)
	cfg.GatewaySecret = secret
	cfg.HashLength = 6
	cfg.TLSProxy = true
	router := gin.New()
	Load(logger, router)
	get := func(path, key, rng string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if key != "" {
			r.Header.Set("X-Media-Gateway", key)
		}
		if rng != "" {
			r.Header.Set("Range", rng)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("status %d, want %d", w.Code, status)
		}
		return w
	}
	// Simulated Telegram metadata and completed disk entry. No Telegram connection.
	t.Setenv("CACHE_DIR", t.TempDir())
	cache.InitCache(logger)
	bot.Workers.Init(logger)
	self := &tg.User{ID: 42}
	bot.Workers.AddDefaultClient(&gotgproto.Client{Self: self}, self)
	f := &types.File{FileName: "test.mp4", ID: 100, FileSize: 10, MimeType: "video/mp4"}
	if err := cache.GetCache().Set("file:123:42", f, 100); err != nil {
		t.Fatal(err)
	}
	hash := utils.GetShortHash(utils.PackFile(f.FileName, f.FileSize, f.MimeType, f.ID))
	path := "/stream/123?hash=" + hash
	data := "0123456789"
	file := filepath.Join(cacheDirectory(), cacheKeyHash(123, hash, f)+".bin")
	if err := copyMedia(&bytes.Buffer{}, strings.NewReader(data), file, 0, 10, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
	get(path, "", "", 401)
	get(path, "bad", "", 401)
	get(path+"&hash="+hash, secret, "", 400)
	get(path+"&start=NaN", secret, "", 400)
	get(path, secret, "bytes=2-1", 416)
	get(path, secret, "bytes=1-2,5-6", 416)
	get(path, secret, "bytes=10-", 416)
	get("/stream/123?hash=aaaaaa", secret, "", 404)
	w := get(path, secret, "bytes=3-5", 206)
	if w.Body.String() != "345" || w.Header().Get("Content-Range") != "bytes 3-5/10" || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("seek")
	}
	if get(path, secret, "bytes=-2", 206).Body.String() != "89" {
		t.Fatal("suffix")
	}
	if get(path+"&d=true", secret, "", 200).Body.String() != data {
		t.Fatal("download")
	}
	id := strings.Repeat("a", 36)
	get("/hls/"+id+"/index.m3u8", "", "", 401)
	get("/hls/"+id+"/segment-000001.ts", "wrong", "", 401)
	get("/hls/"+id+"/index.m3u8", secret, "", 404)
	get("/hls/"+id+"/../index.m3u8", secret, "", 400)
	get("/hls-source/"+id, secret, "", 404)
	cfg.TLSProxy = false
	get(path, secret, "", 503)
	cfg.TLSProxy = true
	cfg.Lockdown = true
	get(path, secret, "", 503)
	cfg.Lockdown = false
	cfg.GatewaySecret = ""
	get(path, "", "", 503)
	if strings.Contains(logs.String(), secret) || strings.Contains(logs.String(), hash) || strings.Contains(logs.String(), f.FileName) {
		t.Fatal("sensitive logs")
	}
}
