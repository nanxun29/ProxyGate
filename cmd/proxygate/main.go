package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"proxygate/internal/api"
	"proxygate/internal/auth"
	"proxygate/internal/certificate"
	"proxygate/internal/config"
	"proxygate/internal/dnsprovider"
	"proxygate/internal/domain"
	"proxygate/internal/engine"
	"proxygate/internal/oplog"
	"proxygate/internal/proxy"
	"proxygate/internal/settings"
	"proxygate/internal/storage"
	"proxygate/internal/version"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "启动失败:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		if errors.Is(err, config.ErrShowVersion) {
			info := version.Info()
			fmt.Printf("proxygate %s (commit %s, build %s, %s)\n", info["version"], info["commit"], info["buildTime"], info["goVersion"])
			return nil
		}
		return err
	}
	paths := cfg.Paths()
	setupLogger(cfg.LogLevel)

	slog.Info("ProxyGate 启动中",
		"version", version.Version,
		"dataDir", cfg.DataDir,
		"http", cfg.HTTPAddr,
		"https", cfg.HTTPSAddr,
		"admin", cfg.AdminAddr,
	)
	if !cfg.ACMEPortsUsable() {
		slog.Warn("HTTP/HTTPS 端口不是 80/443，真实 ACME 证书签发将无法完成（仅建议本地调试）")
	}
	if cfg.AdminExposed() {
		slog.Warn("管理面板已对外监听，请用安全组/防火墙限制访问来源 IP，或在前置 HTTPS 反向代理后使用",
			"admin", cfg.AdminAddr)
	}

	db, err := storage.Open(paths.DatabasePath)
	if err != nil {
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()

	settingsSvc := settings.New(db)
	logsSvc := oplog.New(db)
	defer logsSvc.Close()
	authSvc := auth.New(db)

	dnsSvc, err := dnsprovider.New(db, cfg.MasterKey)
	if err != nil {
		return err
	}

	engineSvc := engine.New(engine.Options{
		DB:          db,
		Settings:    settingsSvc,
		Decrypt:     credentialDecryptor(dnsSvc),
		HTTPListen:  []string{cfg.HTTPAddr},
		HTTPSListen: []string{cfg.HTTPSAddr},
		HTTPPort:    cfg.HTTPPort(),
		HTTPSPort:   cfg.HTTPSPort(),
		CertRoot:    paths.CertDir,
		LogPath:     paths.LogsDir + string(os.PathSeparator) + "caddy.log",
		LastGood:    paths.LastGoodFile,
	})

	certSvc := certificate.New(certificate.Options{
		DB:        db,
		Settings:  settingsSvc,
		Applier:   engineSvc,
		CertRoot:   paths.CertDir,
		ImportDir:  paths.ImportedDir,
		SecretsDir: paths.SecretsDir,
		ProviderReady: func(id int64) bool {
			_, err := dnsSvc.Credentials(id)
			return err == nil
		},
	})
	engine.SetCertEventSink(func(e engine.CertEvent) {
		certSvc.OnEvent(certificate.Event{
			Event:      e.Event,
			Identifier: e.Identifier,
			Issuer:     e.Issuer,
			Error:      e.Error,
			Renewal:    e.Renewal,
		})
	})

	domainSvc := domain.New(db, settingsSvc)
	proxySvc := proxy.New(db, settingsSvc, domainSvc)
	proxySvc.SetSelfPorts([]int{cfg.HTTPPort(), cfg.HTTPSPort(), cfg.AdminPort()})
	proxySvc.SetCertSync(func(ctx context.Context, p *storage.ProxyService) error {
		return certSvc.EnsureForProxy(ctx, p)
	})
	domainSvc.SetApplier(engineSvc)
	proxySvc.SetApplier(engineSvc)

	// 先补齐证书元数据，再从数据库恢复代理规则。
	certSvc.EnsureAll(context.Background())
	if err := engineSvc.Start(context.Background()); err != nil {
		slog.Error("代理引擎启动失败，管理面板仍可访问以便修复配置", "error", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go backgroundJobs(ctx, certSvc, proxySvc, settingsSvc, logsSvc, authSvc)

	srv := api.New(api.Deps{
		DB:        db,
		Config:    cfg,
		Paths:     paths,
		Auth:      authSvc,
		Domains:   domainSvc,
		Proxies:   proxySvc,
		Certs:     certSvc,
		DNS:       dnsSvc,
		Settings:  settingsSvc,
		Logs:      logsSvc,
		Engine:    engineSvc,
		Version:   version.Info(),
		StartedAt: time.Now().UTC(),
	})

	httpServer := &http.Server{
		Addr:              cfg.AdminAddr,
		Handler:           srv.Router(),
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("管理面板已启动", "addr", cfg.AdminAddr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errCh:
		return fmt.Errorf("管理面板监听失败: %w", err)
	case sig := <-stop:
		slog.Info("收到退出信号，开始优雅关闭", "signal", sig.String())
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer shutdownCancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		slog.Warn("管理面板关闭异常", "error", err)
	}
	cancel()
	if err := engineSvc.Stop(); err != nil {
		slog.Warn("代理引擎关闭异常", "error", err)
	}
	logsSvc.Close()
	slog.Info("已退出")
	return nil
}

// credentialDecryptor 把 DNS Provider 服务适配为引擎需要的解密函数。
func credentialDecryptor(svc *dnsprovider.Service) engine.CredentialDecryptor {
	return func(id int64) (engine.ProviderCredentials, error) {
		cred, err := svc.Credentials(id)
		if err != nil {
			return engine.ProviderCredentials{}, err
		}
		return engine.ProviderCredentials{SecretID: cred.SecretID, SecretKey: cred.SecretKey}, nil
	}
}

// backgroundJobs 周期性任务：证书对账、健康检查、日志清理。
func backgroundJobs(
	ctx context.Context,
	certs *certificate.Service,
	proxies *proxy.Service,
	set *settings.Service,
	logs *oplog.Service,
	authSvc *auth.Service,
) {
	certTicker := time.NewTicker(30 * time.Second)
	defer certTicker.Stop()
	healthTicker := time.NewTicker(30 * time.Second)
	defer healthTicker.Stop()
	houseKeeping := time.NewTicker(time.Hour)
	defer houseKeeping.Stop()

	lastHealth := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-certTicker.C:
			certs.Reconcile(ctx)
		case <-healthTicker.C:
			s, err := set.Get()
			if err != nil {
				continue
			}
			interval := time.Duration(s.HealthCheckInterval) * time.Second
			if interval <= 0 {
				interval = time.Minute
			}
			if time.Since(lastHealth) >= interval {
				lastHealth = time.Now()
				proxies.HealthCheckAll(ctx)
			}
		case <-houseKeeping.C:
			s, err := set.Get()
			if err == nil {
				if n, err := logs.Purge(s.LogRetentionDays); err == nil && n > 0 {
					slog.Info("清理过期操作日志", "count", n)
				}
			}
			if n, err := authSvc.PurgeExpired(); err == nil && n > 0 {
				slog.Debug("清理过期会话", "count", n)
			}
		}
	}
}

func setupLogger(level string) {
	var lv slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	h := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lv})
	slog.SetDefault(slog.New(h))
}
