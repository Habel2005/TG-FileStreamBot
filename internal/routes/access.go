package routes

import (
	"EverythingSuckz/fsb/config"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"golang.org/x/time/rate"
)

var (
	requestID  = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
	streamID   = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)
	sessionID  = regexp.MustCompile(`^[a-f0-9]{36}$`)
	segment    = regexp.MustCompile(`^/(index\.m3u8|segment-[0-9]{6}\.ts)$`)
	hashParam  = regexp.MustCompile(`^[a-f0-9]{5,32}$`)
	startParam = regexp.MustCompile(`^[0-9]{1,7}(\.[0-9]{1,9})?$`)
	rangeSpec  = regexp.MustCompile(`^bytes=([0-9]{0,16})-([0-9]{0,16})$`)
)

func parseRange(value string, size int64) (int64, int64, bool) {
	if value == "" {
		return 0, size - 1, true
	}
	parts := rangeSpec.FindStringSubmatch(value)
	if parts == nil || size <= 0 {
		return 0, 0, false
	}
	start, _ := strconv.ParseInt(parts[1], 10, 64)
	end, _ := strconv.ParseInt(parts[2], 10, 64)
	if parts[1] == "" {
		return max(0, size-end), size - 1, end > 0
	}
	if parts[2] == "" {
		end = size - 1
	}
	return start, min(end, size-1), start < size && start <= end
}

func validPath(c *gin.Context) bool {
	u := c.Request.URL
	if u.RawPath != "" || u.ForceQuery || len(u.RawQuery) > 150 {
		return false
	}
	if c.Param("sessionID") != "" {
		return sessionID.MatchString(c.Param("sessionID")) && segment.MatchString(c.Param("filename")) && u.RawQuery == ""
	}
	id := c.Param("messageID")
	if !streamID.MatchString(id) {
		return false
	}
	if _, err := strconv.ParseInt(id, 10, 32); err != nil {
		return false
	}
	seen := map[string]bool{}
	for _, part := range strings.Split(u.RawQuery, "&") {
		k, v, ok := strings.Cut(part, "=")
		if !ok || seen[k] {
			return false
		}
		seen[k] = true
		switch k {
		case "hash":
			if !hashParam.MatchString(v) || len(v) != config.ValueOf.HashLength {
				return false
			}
		case "d":
			if v != "true" && v != "false" {
				return false
			}
		case "transcode":
			n, err := strconv.Atoi(v)
			if v != "off" && (err != nil || n < 144 || n > 1080 || strconv.Itoa(n) != v) {
				return false
			}
		case "start":
			if !startParam.MatchString(v) {
				return false
			}
		default:
			return false
		}
	}
	return seen["hash"]
}

func gatewayOnly(logger *zap.Logger) gin.HandlerFunc {
	slots := make(chan struct{}, 32)
	failures := rate.NewLimiter(2, 30)
	requests := rate.NewLimiter(60, 120)
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Security-Policy", "sandbox; default-src 'none'")
		cfg := config.ValueOf
		r := c.Request
		if cfg.Lockdown || !cfg.ValidGateway() || (!cfg.TLSProxy && r.TLS == nil) {
			c.AbortWithStatus(503)
			return
		}
		expected := sha256.Sum256([]byte(cfg.GatewaySecret))
		actual := sha256.Sum256([]byte(r.Header.Get("X-Media-Gateway")))
		if subtle.ConstantTimeCompare(actual[:], expected[:]) != 1 || len(r.Header.Values("X-Media-Gateway")) != 1 {
			if failures.Allow() {
				logger.Warn("unauthorized_stream")
				c.AbortWithStatus(401)
			} else {
				logger.Warn("authentication_rate_limit")
				c.AbortWithStatus(429)
			}
			return
		}
		if id := r.Header.Get("X-Request-ID"); requestID.MatchString(id) {
			c.Set("request", id)
		}
		if !requests.Allow() {
			logger.Warn("request_rate_limit")
			c.AbortWithStatus(429)
			return
		}
		if !validPath(c) || r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
			c.AbortWithStatus(400)
			return
		}
		if _, _, ok := parseRange(r.Header.Get("Range"), 1<<60); !ok || len(r.Header.Values("Range")) > 1 {
			c.AbortWithStatus(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			logger.Warn("stream_limit")
			c.AbortWithStatus(429)
			return
		}
		c.Next()
		logger.Info("media", zap.String("request", c.GetString("request")), zap.Int("status", c.Writer.Status()))
	}
}
