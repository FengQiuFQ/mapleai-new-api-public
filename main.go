package main

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/pkg/wsmanager"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/router"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	_ "github.com/QuantumNous/new-api/setting/performance_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"

	_ "net/http/pprof"
)

//go:embed web/dist
var buildFS embed.FS

//go:embed web/dist/index.html
var indexPage []byte

func main() {
	if handled, err := service.DispatchAdminRecovery(os.Args[1:], func(userID int, clearPasskeys bool) error {
		return service.RunAdminRecovery(userID, clearPasskeys, os.Stdout)
	}); handled {
		if err != nil {
			_, _ = os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "plugin" {
		os.Exit(jsplugin.RunCLI(os.Args[2:], os.Stdout, os.Stderr))
	}
	applicationCtx, stopApplication := context.WithCancel(context.Background())
	defer stopApplication()
	startTime := time.Now()
	kitutil.SetLogging(common.SysLog, func(message string) {
		logger.LogError(nil, message)
	})
	kitutil.SetSystemErrorLogging(common.SysError)

	var background sync.WaitGroup
	startBackground := func(run func()) { background.Go(run) }
	var releaseWriters func()
	defer func() {
		stopApplication()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Duration(common.GetEnvOrDefault("SHUTDOWN_TIMEOUT_SECONDS", 120))*time.Second)
		defer cancel()
		if err := stopRuntimeWriters(shutdownCtx, &background); err != nil {
			common.SysError(common.LogText("database writers did not finish: %v", err))
			return
		}
		_, finish, err := common.BeginMaintenance(shutdownCtx)
		if err != nil {
			common.SysError(common.LogText("database drain did not finish: %v", err))
			return
		}
		defer finish(false)
		if common.DataExportEnabled {
			model.SaveQuotaDataCache()
		}
		if model.DB != nil {
			if err := model.CloseDB(); err != nil {
				common.SysError(common.LogText("failed to close database: %s", err.Error()))
				return
			}
		}
		if releaseWriters != nil {
			releaseWriters()
		}
	}()
	err := InitResources(&releaseWriters)
	if err != nil {
		common.SysError(common.LogText("failed to initialize resources: %s", err.Error()))
		return
	}

	common.SysLog(common.LogText("New API %s started", common.Version))
	if os.Getenv("GIN_MODE") != "debug" {
		gin.SetMode(gin.ReleaseMode)
	}
	if common.DebugEnabled {
		common.SysLog(common.LogText("running in debug mode"))
	}

	kitutil.Debug.Store(common.DebugEnabled)

	if common.RedisEnabled {
		// for compatibility with old versions
		common.MemoryCacheEnabled = true
	}
	if common.MemoryCacheEnabled {
		common.SysLog(common.LogText("memory cache enabled"))
		common.SysLog(common.LogText("sync frequency: %d seconds", common.SyncFrequency))

		// Add panic recovery and retry for InitChannelCache
		func() {
			defer func() {
				if r := recover(); r != nil {
					common.SysLog(common.LogText("InitChannelCache panic: %v, retrying once", r))
					// Retry once
					_, _, fixErr := model.FixAbility()
					if fixErr != nil {
						common.FatalLog(common.LogText("InitChannelCache failed: %s", fixErr.Error()))
					}
				}
			}()
			model.InitChannelCache()
		}()

		startBackground(func() { model.SyncChannelCacheContext(applicationCtx, common.SyncFrequency) })
	}
	wsmanager.StartSubscriber(applicationCtx)

	// Warm pricing after channel cache initialization so Advanced Custom
	// endpoint inference can read cached route settings on first request.
	model.GetPricing()

	// The first plugin sync finishes before the server accepts requests, so no
	// request runs without the uploaded plugins.
	controller.SyncTaskPluginsOnce()

	// Every node reloads a topic within seconds of a write to it on any node.
	// The periodic reloads below stay for writes that do not bump a topic.
	service.RegisterSyncTopic(model.SyncTopicOptions, func(context.Context) error { return model.LoadOptionsFromDatabase() })
	if common.MemoryCacheEnabled || common.IsMasterNode {
		service.RegisterSyncTopic(model.SyncTopicChannels, func(ctx context.Context) error {
			if common.MemoryCacheEnabled {
				model.InitChannelCache()
			}
			return service.ScanScheduledPlugins(ctx)
		})
	}
	service.RegisterSyncTopic(model.SyncTopicAuthz, func(context.Context) error { return authz.ReloadPolicy() })
	service.RegisterSyncTopic(model.SyncTopicPlugins, controller.SyncTaskPluginsOnceContext)
	service.RegisterSyncTopic(model.SyncTopicOAuthProviders, func(context.Context) error { return oauth.LoadCustomProviders() })
	service.RegisterSyncTopic(model.SyncTopicModels, func(context.Context) error {
		model.RefreshPricing()
		return nil
	})
	if !common.RedisEnabled {
		// With Redis every node shares the plan cache.
		service.RegisterSyncTopic(model.SyncTopicSubscriptionPlans, func(context.Context) error { return model.PurgeSubscriptionPlanCache() })
	}
	service.StartNodeSyncContext(applicationCtx)

	// 热更新配置
	startBackground(func() { model.SyncOptionsContext(applicationCtx, common.SyncFrequency) })
	startBackground(func() { controller.SyncTaskPluginsContext(applicationCtx) })

	// 周期性重载授权策略，保证多节点/多 master 部署下权限变更能传播到每个实例
	startBackground(func() { authz.StartPolicySyncContext(applicationCtx, common.SyncFrequency) })

	// 数据看板
	startBackground(func() { model.UpdateQuotaDataContext(applicationCtx) })

	// CHANNEL_UPDATE_FREQUENCY schedules the update of all balances, a system
	// task registered below.
	if os.Getenv("CHANNEL_UPDATE_FREQUENCY") != "" {
		if _, err := strconv.Atoi(os.Getenv("CHANNEL_UPDATE_FREQUENCY")); err != nil {
			common.FatalLog(common.LogText("failed to parse CHANNEL_UPDATE_FREQUENCY: %s", err.Error()))
		}
	}

	// Codex credential auto-refresh check every 10 minutes, refresh when expires within 1 day
	service.StartCodexCredentialAutoRefreshTaskContext(applicationCtx)

	// Plugin credential refresh before expiry, on the master node every minute
	service.StartPluginCredentialRefreshTaskContext(applicationCtx)

	// Subscription quota reset task (daily/weekly/monthly/custom)
	service.StartSubscriptionQuotaResetTaskContext(applicationCtx)

	// Report this process as a system instance so the System Info page can show
	// all currently alive nodes in multi-instance deployments.
	service.StartSystemInstanceReporterContext(applicationCtx)

	// Wire task polling adaptor factory (breaks service -> relay import cycle).
	// Must run before the system task runner starts: the async_task_poll handler
	// calls service.RunTaskPollingOnce, which needs this factory set.
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor {
		a := relay.GetTaskAdaptor(platform)
		if a == nil {
			return nil
		}
		return a
	}
	service.ReportTaskFunc = requestplugin.ReportTask

	// Register the periodic channel test, balance update, upstream model update,
	// and async task polling (Midjourney / Suno / video) jobs as scheduled system tasks
	// (DB-lease dedup across masters + run history), then start the runner that
	// schedules and executes them. Master-only execution and the UpdateTask
	// switch are enforced inside the runner and each handler's Enabled().
	controller.RegisterScheduledSystemTasks()
	service.StartSystemTaskRunnerContext(applicationCtx)

	if os.Getenv("BATCH_UPDATE_ENABLED") == "true" {
		common.BatchUpdateEnabled = true
		common.SysLog(common.LogText("batch update enabled with interval %ss", strconv.Itoa(common.BatchUpdateInterval)))
		model.InitBatchUpdater(applicationCtx)
	}

	host := os.Getenv("HOST")
	if os.Getenv("ENABLE_PPROF") == "true" {
		gopool.Go(func() {
			log.Println(http.ListenAndServe(net.JoinHostPort(common.MaplePprofHost(), "8005"), nil))
		})
		go common.Monitor()
		common.SysLog(common.LogText("pprof enabled"))
	}

	err = common.StartPyroScope()
	if err != nil {
		common.SysError(common.LogText("start pyroscope error : %v", err))
	}

	service.StartAuthArtifactCleanupContext(applicationCtx)
	service.StartMapleLeakDetector(applicationCtx)
	service.StartCryptoChain(applicationCtx)
	if err := service.StartRequestCapture(applicationCtx); err != nil {
		common.SysError(err.Error())
		return
	}
	if err := service.StartSmallRequestCapture(applicationCtx); err != nil {
		common.SysError(err.Error())
		return
	}
	if err := service.StartBackupWorker(applicationCtx); err != nil {
		common.SysError(err.Error())
		return
	}

	// Initialize HTTP server
	server := gin.New()
	if err := middleware.ConfigureTrustedProxies(server); err != nil {
		common.FatalLog(common.LogText("failed to configure trusted proxies: %s", err.Error()))
		return
	}
	server.Use(middleware.PanicRecover())
	// This will cause SSE not to work!!!
	//server.Use(gzip.Gzip(gzip.DefaultCompression))
	server.Use(middleware.RequestId())
	server.Use(middleware.Version())
	server.Use(middleware.I18n())
	middleware.SetUpLogger(server)
	InjectUmamiAnalytics()
	InjectGoogleAnalytics()
	server.Use(middleware.MapleSecurityHeaders(indexPage), middleware.MapleFirewall())

	// 设置路由
	router.SetRouter(server, router.WebAssets{
		BuildFS:   buildFS,
		IndexPage: indexPage,
	})
	var port = os.Getenv("PORT")
	if port == "" {
		port = strconv.Itoa(*common.Port)
	}

	srv := &http.Server{
		Addr:    net.JoinHostPort(host, port),
		Handler: server,
	}
	common.MapleHardenHTTPServer(srv)

	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			common.FatalLog(common.LogText("failed to start HTTP server: %s", err.Error()))
		}
	}()

	time.Sleep(100 * time.Millisecond)

	common.LogStartupSuccess(startTime, host, port)

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	sig := <-quit
	common.SysLog(common.LogText("received signal: %v, shutting down...", sig))

	// SSE streams may run for minutes; give them time to finish before forced exit
	shutdownTimeout := time.Duration(common.GetEnvOrDefault("SHUTDOWN_TIMEOUT_SECONDS", 120)) * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		common.SysError(common.LogText("server forced to shutdown: %v", err))
		_ = srv.Close()
	}
	wsmanager.CloseAll("server shutting down")
	stopApplication()
	common.SysLog(common.LogText("server exited"))
}

func InjectUmamiAnalytics() {
	analyticsInjectBuilder := &strings.Builder{}
	if os.Getenv("UMAMI_WEBSITE_ID") != "" {
		umamiSiteID := os.Getenv("UMAMI_WEBSITE_ID")
		umamiScriptURL := os.Getenv("UMAMI_SCRIPT_URL")
		if umamiScriptURL == "" {
			umamiScriptURL = "https://analytics.umami.is/script.js"
		}
		analyticsInjectBuilder.WriteString("<script defer src=\"")
		analyticsInjectBuilder.WriteString(umamiScriptURL)
		analyticsInjectBuilder.WriteString("\" data-website-id=\"")
		analyticsInjectBuilder.WriteString(umamiSiteID)
		analyticsInjectBuilder.WriteString("\"></script>")
	}
	analyticsInjectBuilder.WriteString("<!--Umami QuantumNous-->\n")
	analyticsInject := []byte(analyticsInjectBuilder.String())
	placeholder := []byte("<!--umami-->\n")
	indexPage = bytes.ReplaceAll(indexPage, placeholder, analyticsInject)
}

func InjectGoogleAnalytics() {
	analyticsInjectBuilder := &strings.Builder{}
	if os.Getenv("GOOGLE_ANALYTICS_ID") != "" {
		gaID := os.Getenv("GOOGLE_ANALYTICS_ID")
		// Google Analytics 4 (gtag.js)
		analyticsInjectBuilder.WriteString("<script async src=\"https://www.googletagmanager.com/gtag/js?id=")
		analyticsInjectBuilder.WriteString(gaID)
		analyticsInjectBuilder.WriteString("\"></script>")
		analyticsInjectBuilder.WriteString("<script>")
		analyticsInjectBuilder.WriteString("window.dataLayer = window.dataLayer || [];")
		analyticsInjectBuilder.WriteString("function gtag(){dataLayer.push(arguments);}")
		analyticsInjectBuilder.WriteString("gtag('js', new Date());")
		analyticsInjectBuilder.WriteString("gtag('config', '")
		analyticsInjectBuilder.WriteString(gaID)
		analyticsInjectBuilder.WriteString("');")
		analyticsInjectBuilder.WriteString("</script>")
	}
	analyticsInjectBuilder.WriteString("<!--Google Analytics QuantumNous-->\n")
	analyticsInject := []byte(analyticsInjectBuilder.String())
	placeholder := []byte("<!--Google Analytics-->\n")
	indexPage = bytes.ReplaceAll(indexPage, placeholder, analyticsInject)
}

func InitResources(releaseWriters *func()) error {
	// Initialize resources here if needed
	// This is a placeholder function for future resource initialization
	err := godotenv.Load(".env")
	if err != nil {
		if common.DebugEnabled {
			common.SysLog(common.LogText("No .env file found, using default environment variables. If needed, please create a .env file and set the relevant variables."))
		}
	}

	// 加载环境变量

	common.InitEnv()
	release, err := service.InitializeBackupMaintenance()
	if err != nil {
		return err
	}
	*releaseWriters = release

	logger.SetupLogger()

	// Initialize model settings
	ratio_setting.InitRatioSettings()

	service.InitHttpClient()

	// Initialize SQL Database
	err = model.InitDB()
	if err != nil {
		common.SysError(common.LogText("failed to initialize database: %s", err.Error()))
		return err
	}
	// Before the loads below: a write made while they run is reloaded later.
	service.ReadStartupSyncRevisions()
	if err = authz.Init(model.DB); err != nil {
		common.SysError(common.LogText("failed to initialize authorization: %s", err.Error()))
		return err
	}
	if common.IsMasterNode {
		// The master rewrote the built-in role policies.
		model.BumpSyncTopic(model.SyncTopicAuthz)
	}
	if common.PasswordLoginEncryptionEnabled {
		if err = model.InitPasswordEncryption(); err != nil {
			common.SysError(common.LogText("failed to initialize password encryption: %s", err.Error()))
			return err
		}
	}

	model.CheckSetup()

	// Initialize options, should after model.InitDB()
	if common.IsMasterNode {
		if err := model.MigrateRetiredFrontendOptions(); err != nil {
			common.SysError(common.LogText("failed to migrate retired frontend options: %s", err.Error()))
		}
		if err := model.MigrateSensitiveWords(); err != nil {
			common.SysError(common.LogText("failed to migrate sensitive words: %s", err.Error()))
		}
	}
	model.InitOptionMap()

	// 清理旧的磁盘缓存文件
	common.CleanupOldCacheFiles()

	// Initialize SQL Database
	err = model.InitLogDB()
	if err != nil {
		return err
	}

	// Initialize Redis
	err = common.InitRedisClient()
	if err != nil {
		return err
	}

	perfmetrics.Init()

	// 启动系统监控
	common.StartSystemMonitor()

	// Initialize i18n
	err = i18n.Init()
	if err != nil {
		common.SysError(common.LogText("failed to initialize i18n: %s", err.Error()))
		// Don't return error, i18n is not critical
	} else {
		common.SysLog(common.LogText("i18n initialized with languages: %s", strings.Join(i18n.SupportedLanguages(), ", ")))
	}
	// Register user language loader for lazy loading
	i18n.SetUserLangLoader(model.GetUserLanguage)

	// Load custom OAuth providers from database
	err = oauth.LoadCustomProviders()
	if err != nil {
		common.SysError(common.LogText("failed to load custom OAuth providers: %s", err.Error()))
		// Don't return error, custom OAuth is not critical
		// The node sync loads them again on its first tick.
		service.SyncTopicLoadFailed(model.SyncTopicOAuthProviders, err)
	}

	return nil
}

func stopRuntimeWriters(ctx context.Context, background *sync.WaitGroup) error {
	perfmetrics.Stop()
	stoppers := []func(context.Context) error{
		service.StopSystemTaskRunner, service.StopNodeSync, service.StopSystemInstanceReporter,
		service.StopCodexCredentialAutoRefreshTask, service.StopPluginCredentialRefreshTask,
		service.StopScheduledPlugins, service.StopSubscriptionQuotaResetTask,
		service.StopAuthArtifactCleanup, service.StopMapleLeakDetector, service.StopCryptoChain,
		service.StopRequestCapture, service.StopSmallRequestCapture, service.StopBackupWorker, model.StopBatchUpdater,
	}
	var failures error
	for _, stop := range stoppers {
		failures = errors.Join(failures, stop(ctx))
	}
	done := make(chan struct{})
	go func() {
		background.Wait()
		perfmetrics.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		failures = errors.Join(failures, ctx.Err())
	}
	return failures
}
