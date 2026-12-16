package transcode

import (
	"bytes"
	"go.uber.org/zap"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestPrivateSource(t *testing.T) {
	handler := sourceHandler("missing", "private", zap.NewNop())
	for key, status := range map[string]int{"": 403, "wrong": 403, "private": 404} {
		r := httptest.NewRequest("GET", "/source", nil)
		r.Header.Set("X-Source-Key", key)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatal(w.Code)
		}
	}
}

func TestTranscodeDummyVideo(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires ffmpeg")
	}
	data, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=160x90:rate=12", "-t", "1", "-pix_fmt", "yuv420p", "-c:v", "libx264", "-movflags", "frag_keyframe+empty_moov", "-f", "mp4", "pipe:1").Output()
	if err != nil {
		t.Fatal(err)
	}
	const key = "dummy-only"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Source-Key") != key || r.URL.Path != "/source" {
			w.WriteHeader(403)
			return
		}
		http.ServeContent(w, r, "dummy.mp4", time.Time{}, bytes.NewReader(data))
	}))
	defer server.Close()
	dir := t.TempDir()
	if err := command(dir, server.URL+"/source", key, 144, 0).Run(); err != nil {
		t.Fatal(err)
	}
	playlist, err := os.ReadFile(filepath.Join(dir, "index.m3u8"))
	if err != nil || !bytes.Contains(playlist, []byte("segment-000000.ts")) || bytes.Contains(playlist, []byte(key)) || bytes.Contains(playlist, []byte("http:")) {
		t.Fatal("unexpected HLS output")
	}
}
