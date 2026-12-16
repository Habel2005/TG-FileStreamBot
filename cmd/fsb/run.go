package main

import (
	"EverythingSuckz/fsb/config"
	"EverythingSuckz/fsb/internal/bot"
	"EverythingSuckz/fsb/internal/cache"
	"EverythingSuckz/fsb/internal/routes"
	"EverythingSuckz/fsb/internal/types"
	"EverythingSuckz/fsb/internal/utils"
	"fmt"
	"net/http"
	"time"

	"github.com/spf13/cobra"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

var runCmd = &cobra.Command{
	Use:                "run",
	Short:              "Run the bot with the given configuration.",
	DisableSuggestions: false,
	Run:                runApp,
}

var startTime time.Time = time.Now()

func runApp(cmd *cobra.Command, args []string) {
	// initialize logger early so config loading is sanitized
	utils.InitLogger(false)
	config.Load(utils.Logger, cmd)
	// reinitialize with correct dev mode
	utils.InitLogger(config.ValueOf.Dev)
	log := utils.Logger
	mainLogger := log.Named("Main")
	mainLogger.Info("security_configured", zap.Bool("lockdown", config.ValueOf.Lockdown), zap.Bool("tls_proxy", config.ValueOf.TLSProxy), zap.Bool("userbot", config.ValueOf.EnableUserbot))
	if !config.ValueOf.TLSProxy && !config.ValueOf.Lockdown {
		mainLogger.Fatal("require a private TLS-terminating ingress and TLS_TERMINATED_BY_PROXY=true")
	}
	router := getRouter(log)

	if !config.ValueOf.Lockdown {
		mainBot, err := bot.StartClient(log)
		if err != nil {
			log.Fatal("Failed to start main bot")
		}
		cache.InitCache(log)
		workers, err := bot.StartWorkers(log)
		if err != nil {
			log.Fatal("Failed to start workers")
		}
		workers.AddDefaultClient(mainBot, mainBot.Self)
		bot.StartUserBot(log)
	}
	mainLogger.Info("Server started", zap.Int("port", config.ValueOf.Port))
	mainLogger.Info("File Stream Bot", zap.String("version", versionString))
	server := &http.Server{Addr: fmt.Sprintf(":%d", config.ValueOf.Port), Handler: router,
		ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 16384}
	if err := server.ListenAndServe(); err != nil {
		mainLogger.Fatal("server failed")
	}
}

func getRouter(log *zap.Logger) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.RedirectTrailingSlash = false
	_ = router.SetTrustedProxies(nil)
	router.Use(func(c *gin.Context) {
		defer func() {
			if recover() != nil {
				log.Error("request_failed")
				c.AbortWithStatus(500)
			}
		}()
		c.Next()
	})
	router.GET("/", func(ctx *gin.Context) {
		ctx.JSON(http.StatusOK, types.RootResponse{
			Message: "Server is running.",
			Ok:      true,
			Uptime:  utils.TimeFormat(uint64(time.Since(startTime).Seconds())),
			Version: versionString,
		})
	})
	routes.Load(log, router)
	return router
}
