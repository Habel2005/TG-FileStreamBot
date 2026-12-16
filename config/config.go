package config

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
	"github.com/kelseyhightower/envconfig"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

var ValueOf = &config{}

type allowedUsers []int64

func (au *allowedUsers) Decode(value string) error {
	var ids allowedUsers
	for _, raw := range strings.Split(value, ",") {
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || id <= 0 || id >= 1<<52 || strings.Contains(raw, "+") {
			return errors.New("invalid Telegram user ID")
		}
		ids = append(ids, id)
	}
	*au = ids
	return nil
}

func (c *config) Allows(id int64) bool {
	if c.Lockdown || id <= 0 {
		return false
	}
	for _, allowed := range c.AllowedUsers {
		if id == allowed {
			return true
		}
	}
	return false
}

var secretPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (c *config) ValidGateway() bool { return secretPattern.MatchString(c.GatewaySecret) }

func (c *config) valid() bool {
	u, err := url.Parse(c.Host)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil &&
		u.Path == "" && u.RawQuery == "" && u.Fragment == "" && !u.ForceQuery &&
		c.ValidGateway() && len(c.AllowedUsers) > 0 && c.ApiID > 0 &&
		c.ApiHash != "" && c.BotToken != "" && c.LogChannelID != 0 &&
		(!c.EnableUserbot || c.UserSession != "")
}

type config struct {
	ApiID          int32        `envconfig:"API_ID" required:"true"`
	ApiHash        string       `envconfig:"API_HASH" required:"true"`
	BotToken       string       `envconfig:"BOT_TOKEN" required:"true"`
	LogChannelID   int64        `envconfig:"LOG_CHANNEL" required:"true"`
	Dev            bool         `envconfig:"DEV" default:"false"`
	Port           int          `envconfig:"PORT" default:"8080"`
	Host           string       `envconfig:"HOST" default:""`
	HashLength     int          `envconfig:"HASH_LENGTH" default:"6"`
	UseSessionFile bool         `envconfig:"USE_SESSION_FILE" default:"true"`
	UserSession    string       `envconfig:"USER_SESSION"`
	EnableUserbot  bool         `envconfig:"ENABLE_USERBOT" default:"false"`
	Lockdown       bool         `envconfig:"LOCKDOWN_MODE" default:"false"`
	GatewaySecret  string       `envconfig:"MEDIA_GATEWAY_SECRET" required:"true"`
	TLSProxy       bool         `envconfig:"TLS_TERMINATED_BY_PROXY" default:"false"`
	AllowedUsers   allowedUsers `envconfig:"ALLOWED_USERS" required:"true"`
	MultiTokens    []string

	StreamConcurrency int `envconfig:"STREAM_CONCURRENCY" default:"4"`
	StreamBufferCount int `envconfig:"STREAM_BUFFER_COUNT" default:"8"`
	StreamTimeoutSec  int `envconfig:"STREAM_TIMEOUT_SEC" default:"30"`
	StreamMaxRetries  int `envconfig:"STREAM_MAX_RETRIES" default:"3"`

	TranscodeEnabled bool `envconfig:"TRANSCODE_ENABLED" default:"false"`
	TranscodeHeight  int  `envconfig:"TRANSCODE_HEIGHT" default:"480"`
}

var botTokenRegex = regexp.MustCompile(`^MULTI_TOKEN\d+=(.*)`)

func (c *config) loadFromEnvFile(log *zap.Logger) {
	envPath := filepath.Clean("fsb.env")
	if err := godotenv.Load(envPath); err != nil && !os.IsNotExist(err) {
		log.Fatal("invalid environment file")
	}
}

func SetFlagsFromConfig(cmd *cobra.Command) {
	cmd.Flags().Int32("api-id", ValueOf.ApiID, "Telegram API ID")
	cmd.Flags().String("api-hash", ValueOf.ApiHash, "Telegram API Hash")
	cmd.Flags().String("bot-token", ValueOf.BotToken, "Telegram Bot Token")
	cmd.Flags().Int64("log-channel", ValueOf.LogChannelID, "Telegram Log Channel ID")
	cmd.Flags().Bool("dev", ValueOf.Dev, "Enable development mode")
	cmd.Flags().IntP("port", "p", ValueOf.Port, "Server port")
	cmd.Flags().String("host", ValueOf.Host, "Server host that will be included in links")
	cmd.Flags().Int("hash-length", ValueOf.HashLength, "Hash length in links")
	cmd.Flags().Bool("use-session-file", ValueOf.UseSessionFile, "Use session files")
	cmd.Flags().String("user-session", ValueOf.UserSession, "Pyrogram user session")
	cmd.Flags().String("multi-token-txt-file", "", "Multi token txt file (Not implemented)")
	cmd.Flags().Int("stream-concurrency", ValueOf.StreamConcurrency, "Number of parallel block fetches")
	cmd.Flags().Int("stream-buffer-count", ValueOf.StreamBufferCount, "Number of blocks to prefetch")
	cmd.Flags().Int("stream-timeout-sec", ValueOf.StreamTimeoutSec, "Maximum time to wait for a single block (in seconds)")
	cmd.Flags().Int("stream-max-retries", ValueOf.StreamMaxRetries, "Number of retry attempts for failed fetches")
	cmd.Flags().Bool("transcode-enabled", ValueOf.TranscodeEnabled, "Enable on-demand video transcoding")
	cmd.Flags().Int("transcode-height", ValueOf.TranscodeHeight, "Default video transcode height")
}

func (c *config) loadConfigFromArgs(log *zap.Logger, cmd *cobra.Command) {
	apiID, _ := cmd.Flags().GetInt32("api-id")
	if apiID != 0 {
		os.Setenv("API_ID", strconv.Itoa(int(apiID)))
	}
	apiHash, _ := cmd.Flags().GetString("api-hash")
	if apiHash != "" {
		os.Setenv("API_HASH", apiHash)
	}
	botToken, _ := cmd.Flags().GetString("bot-token")
	if botToken != "" {
		os.Setenv("BOT_TOKEN", botToken)
	}
	logChannelID, _ := cmd.Flags().GetString("log-channel")
	if logChannelID != "" {
		os.Setenv("LOG_CHANNEL", logChannelID)
	}
	dev, _ := cmd.Flags().GetBool("dev")
	if dev {
		os.Setenv("DEV", strconv.FormatBool(dev))
	}
	port, _ := cmd.Flags().GetInt("port")
	if port != 0 {
		os.Setenv("PORT", strconv.Itoa(port))
	}
	host, _ := cmd.Flags().GetString("host")
	if host != "" {
		os.Setenv("HOST", host)
	}
	hashLength, _ := cmd.Flags().GetInt("hash-length")
	if hashLength != 0 {
		os.Setenv("HASH_LENGTH", strconv.Itoa(hashLength))
	}
	useSessionFile, _ := cmd.Flags().GetBool("use-session-file")
	if useSessionFile {
		os.Setenv("USE_SESSION_FILE", strconv.FormatBool(useSessionFile))
	}
	userSession, _ := cmd.Flags().GetString("user-session")
	if userSession != "" {
		os.Setenv("USER_SESSION", userSession)
	}
	multiTokens, _ := cmd.Flags().GetString("multi-token-txt-file")
	if multiTokens != "" {
		os.Setenv("MULTI_TOKEN_TXT_FILE", multiTokens)
	}
	streamConcurrency, _ := cmd.Flags().GetInt("stream-concurrency")
	if streamConcurrency != 0 {
		os.Setenv("STREAM_CONCURRENCY", strconv.Itoa(streamConcurrency))
	}
	streamBufferCount, _ := cmd.Flags().GetInt("stream-buffer-count")
	if streamBufferCount != 0 {
		os.Setenv("STREAM_BUFFER_COUNT", strconv.Itoa(streamBufferCount))
	}
	streamTimeoutSec, _ := cmd.Flags().GetInt("stream-timeout-sec")
	if streamTimeoutSec != 0 {
		os.Setenv("STREAM_TIMEOUT_SEC", strconv.Itoa(streamTimeoutSec))
	}
	streamMaxRetries, _ := cmd.Flags().GetInt("stream-max-retries")
	if streamMaxRetries != 0 {
		os.Setenv("STREAM_MAX_RETRIES", strconv.Itoa(streamMaxRetries))
	}
	if cmd.Flags().Changed("transcode-enabled") {
		transcodeEnabled, _ := cmd.Flags().GetBool("transcode-enabled")
		os.Setenv("TRANSCODE_ENABLED", strconv.FormatBool(transcodeEnabled))
	}
	if cmd.Flags().Changed("transcode-height") {
		transcodeHeight, _ := cmd.Flags().GetInt("transcode-height")
		os.Setenv("TRANSCODE_HEIGHT", strconv.Itoa(transcodeHeight))
	}
}

func (c *config) setupEnvVars(log *zap.Logger, cmd *cobra.Command) {
	c.loadFromEnvFile(log)
	c.loadConfigFromArgs(log, cmd)
	// Never print envconfig errors: they can contain raw values.
	if err := envconfig.Process("", c); err != nil {
		log.Fatal("invalid or missing environment configuration")
	}
	c.Host = strings.TrimSuffix(c.Host, "/")
	if !c.valid() {
		log.Fatal("invalid authentication, allowlist or HTTPS host configuration")
	}
	for _, env := range os.Environ() {
		if match := botTokenRegex.FindStringSubmatch(env); len(match) == 2 && match[1] != "" {
			c.MultiTokens = append(c.MultiTokens, match[1])
		}
	}
}

func Load(log *zap.Logger, cmd *cobra.Command) {
	log = log.Named("Config")
	defer log.Info("Loaded config")
	ValueOf.setupEnvVars(log, cmd)
	ValueOf.LogChannelID = int64(stripInt(log, int(ValueOf.LogChannelID)))
	if ValueOf.HashLength == 0 {
		ValueOf.HashLength = 6
	}
	if ValueOf.HashLength > 32 {
		ValueOf.HashLength = 32
	}
	if ValueOf.HashLength < 5 {
		ValueOf.HashLength = 6
	}
	if ValueOf.StreamConcurrency <= 0 {
		ValueOf.StreamConcurrency = 4
	}
	if ValueOf.StreamBufferCount <= 0 {
		ValueOf.StreamBufferCount = 8
	}
	if ValueOf.StreamTimeoutSec <= 0 {
		ValueOf.StreamTimeoutSec = 30
	}
	if ValueOf.StreamMaxRetries <= 0 {
		ValueOf.StreamMaxRetries = 3
	}
	ValueOf.StreamConcurrency = min(ValueOf.StreamConcurrency, 12)
	ValueOf.StreamBufferCount = min(ValueOf.StreamBufferCount, 16)
	ValueOf.StreamTimeoutSec = min(ValueOf.StreamTimeoutSec, 120)
	ValueOf.StreamMaxRetries = min(ValueOf.StreamMaxRetries, 5)
	if ValueOf.TranscodeHeight < 144 {
		ValueOf.TranscodeHeight = 144
	}
	if ValueOf.TranscodeHeight > 1080 {
		ValueOf.TranscodeHeight = 1080
	}
}

func stripInt(log *zap.Logger, a int) int {
	raw := strings.TrimPrefix(strconv.Itoa(a), "-")
	if a < 0 {
		raw = strings.TrimPrefix(raw, "100")
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id <= 0 {
		log.Fatal("invalid storage channel")
	}
	return id
}
