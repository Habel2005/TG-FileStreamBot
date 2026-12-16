package main

import (
	"EverythingSuckz/fsb/config"
	"go.uber.org/zap"
	"net/http/httptest"
	"testing"
)

func TestLockdown(t *testing.T) {
	config.ValueOf.Lockdown = true
	r := getRouter(zap.NewNop())
	for path, status := range map[string]int{"/": 200, "/stream/1?hash=abcdef": 503, "/hls/abc/index.m3u8": 503, "/hls-source/abc": 404} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != status {
			t.Fatal(w.Code)
		}
	}
}
