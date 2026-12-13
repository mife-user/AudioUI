package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync/atomic"

	"audio-ui/internal/handler"
	"audio-ui/internal/infra/environment"
	"audio-ui/internal/infra/ffmpeg"
	"audio-ui/internal/infra/logging"
	"audio-ui/internal/infra/media/aligner"
	"audio-ui/internal/infra/paths"
	"audio-ui/internal/infra/renderer"
	"audio-ui/internal/infra/secrets"
	"audio-ui/internal/infra/winmsg"
	"audio-ui/internal/service/mediagen"
	"audio-ui/internal/service/project"
	"audio-ui/internal/service/system"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"go.uber.org/zap"
)

const (
	appName        = "AudioUI"
	singleInstance = "com.audioui.desktop"
	webView2URL    = "https://developer.microsoft.com/microsoft-edge/webview2/"
)

// Config is supplied by the thin root entry point.
type Config struct {
	Assets  fs.FS
	Version string
}

// Run starts the GUI or one of the headless diagnostic modes.
func Run(cfg Config) int {
	if err := disableSDKVersionProbe(); err != nil {
		fmt.Fprintf(os.Stderr, "AudioUI 无法配置 Agent SDK: %v\n", err)
		return 1
	}
	mode := parseMode(os.Args[1:])
	switch mode {
	case modeVersion:
		fmt.Printf("AudioUI v%s\n", cfg.Version)
		return 0
	case modeHelp:
		printHelp()
		return 0
	}

	layout, err := paths.NewResolver().Resolve()
	if err != nil {
		fatal(mode, "AudioUI 启动失败", err.Error())
		return 1
	}
	if err := paths.Ensure(layout); err != nil {
		fatal(mode, "AudioUI 启动失败", err.Error())
		return 1
	}

	logger, err := logging.New(layout.LogFile)
	if err != nil {
		fatal(mode, "AudioUI 启动失败", "无法初始化日志: "+err.Error())
		return 1
	}
	defer logger.Close()

	logger.Zap.Info("audio-ui starting",
		zap.String("version", cfg.Version),
		zap.String("root", layout.Root),
		zap.String("root_source", layout.RootSource),
	)

	cliProbe := environment.NewClaudeProbe()
	webviewProbe := environment.NewWebView2Probe()
	ffmpegProbe := ffmpeg.NewProbe(layout.FFmpegDir)
	whisperProbe := aligner.NewWhisperProbe(layout.WhisperDir)

	if mode == modeSelfCheck {
		return runSelfCheckWithTools(context.Background(), layout, cfg.Version, cliProbe, webviewProbe, ffmpegProbe, whisperProbe, logger)
	}
	if mode == modeProbeRenderer {
		return runRendererProbe(context.Background(), layout, cfg.Version, webviewProbe, logger)
	}

	webviewStatus := webviewProbe.Detect(context.Background())
	if !webviewStatus.Installed {
		message := "未找到 WebView2 运行时。\n\n请安装 Microsoft Edge WebView2 Runtime 后重试：\n" + webView2URL
		logger.Zap.Error("webview2 runtime missing", zap.String("detail", webviewStatus.Error))
		winmsg.Error("AudioUI 无法启动", message)
		return 1
	}

	systemService := system.New(layout, cfg.Version, cliProbe, webviewProbe, logger.Tailer, ffmpegProbe).WithWhisperProbe(whisperProbe)
	systemHandler := handler.NewSystemService(systemService)

	bus := newWailsEventBus()
	workspaceCoordinator := newWorkspaceCoordinator(bus)
	var mainWindow atomic.Pointer[application.WebviewWindow]
	var pendingFocus atomic.Bool
	var agentComponents *agentSetup
	var runComponents *runSetup
	var mediaGenComponents *mediaGenSetup
	var mediaComponents *mediaSetup
	var mediaGenRef atomic.Pointer[mediagen.Service]
	rendererRegistry := renderer.NewSessionRegistry()

	// Acquire the single-instance lock before project initialization or recovery
	// can mutate run data. SDK CLI version probes may launch this executable too.
	app := application.New(application.Options{
		Name:        appName,
		Description: "本地运行的节点化内容生产工作台",
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(cfg.Assets),
			Middleware: renderer.ComposeMiddleware(
				renderer.NewSandboxMiddleware(rendererRegistry),
				handler.NewNodeMediaMiddleware(mediaGenRef.Load),
			),
		},
		Windows: application.WindowsOptions{
			WebviewUserDataPath: layout.WebView2Dir,
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: singleInstance,
			OnSecondInstanceLaunch: func(_ application.SecondInstanceData) {
				if window := mainWindow.Load(); window != nil {
					window.Restore()
					window.Show()
					window.Focus()
					return
				}
				pendingFocus.Store(true)
			},
		},
		ErrorHandler: func(err error) {
			logger.Zap.Error("wails error", zap.Error(err))
			winmsg.Error("AudioUI 运行错误", err.Error())
		},
		OnShutdown: func() {
			if mediaComponents != nil && mediaComponents.service != nil {
				mediaComponents.service.Close()
			}
			if mediaGenComponents != nil && mediaGenComponents.service != nil {
				mediaGenComponents.service.Close()
			}
			if runComponents != nil {
				if runComponents.manager != nil {
					runComponents.manager.Close()
				}
				if runComponents.audit != nil {
					_ = runComponents.audit.Close()
				}
			}
			if agentComponents != nil && agentComponents.session != nil {
				agentComponents.session.Close()
			}
		},
	})

	projectSetup := newProjectSetup(layout, logger.Zap, func(projectID string, revision int64) {
		workspaceCoordinator.ProjectChanged(projectID, revision)
		if svc := mediaGenRef.Load(); svc != nil {
			svc.TriggerResumeProjectAsync(projectID)
		}
	})
	workflowSetup := newWorkflowSetup(layout, projectSetup.service, workspaceCoordinator.WorkflowChanged)
	if activeProject, err := projectSetup.service.Current(context.Background()); err == nil {
		workspaceCoordinator.Initialize(activeProject.ID, activeProject.Revision)
	} else {
		workspaceCoordinator.Initialize("", 0)
		if !errors.Is(err, project.ErrNoActiveProject) {
			logger.Zap.Warn("workspace initial project unavailable", zap.Error(err))
		}
	}
	agentComponents = newAgentSetup(layout)
	runComponents, err = newRunSetup(layout, cfg.Version, logger.Zap, bus, projectSetup.service, workflowSetup.service)
	if err != nil {
		logger.Zap.Error("run setup failed", zap.Error(err))
		winmsg.Error("AudioUI 启动失败", "运行管理初始化失败: "+err.Error())
		return 1
	}
	secretStore := secrets.NewDPAPISecretStore(layout.SecretsFile)
	inspector := ffmpeg.NewInspector(layout.FFmpegDir, layout.DataDir)
	mediaGenComponents, err = newMediaGenSetup(layout, logger.Zap, bus, secretStore, inspector, projectSetup.service, workflowSetup.service)
	if err != nil {
		logger.Zap.Error("mediagen setup failed", zap.Error(err))
		winmsg.Error("AudioUI 启动失败", "媒体生成初始化失败: "+err.Error())
		return 1
	}
	mediaComponents = newMediaSetup(layout, logger.Zap, secretStore, inspector, inspector, workflowSetup.service)
	mediaGenRef.Store(mediaGenComponents.service)
	projectSetup.service.SetRunActiveCheck(func() bool {
		return runComponents.manager.IsBusy() || mediaGenComponents.service.HasActiveTasks() || mediaComponents.service.HasActiveTasks()
	})
	workspaceHandler := handler.NewWorkspaceService(workflowSetup.service, runComponents.manager, workspaceCoordinator)

	for _, service := range []application.Service{
		application.NewService(systemHandler),
		application.NewService(projectSetup.handler),
		application.NewService(workflowSetup.handler),
		application.NewService(agentComponents.handler),
		application.NewService(runComponents.handler),
		application.NewService(workspaceHandler),
		application.NewService(mediaGenComponents.handler),
		application.NewService(mediaComponents.handler),
	} {
		app.RegisterService(service)
	}

	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            appName,
		Width:            1440,
		Height:           900,
		MinWidth:         1024,
		MinHeight:        700,
		InitialPosition:  application.WindowCentered,
		BackgroundColour: application.NewRGB(10, 14, 17),
		URL:              "/",
	})
	var closeApproved atomic.Bool
	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if closeApproved.Swap(false) {
			return
		}
		event.Cancel()
		app.Event.Emit("app:close-requested")
	})
	app.Event.On("app:close-approved", func(*application.CustomEvent) {
		closeApproved.Store(true)
		window.Close()
	})
	mainWindow.Store(window)
	bus.SetApp(app)
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		bus.Start()
		if pendingFocus.Swap(false) {
			window.Restore()
			window.Show()
			window.Focus()
		}
	})

	logger.Zap.Info("main window created", zap.Int("width", 1440), zap.Int("height", 900))
	if err := app.Run(); err != nil {
		logger.Zap.Error("application exited", zap.Error(err))
		return 1
	}
	return 0
}

func fatal(mode runMode, title, message string) {
	if mode == modeSelfCheck || mode == modeProbeRenderer {
		fmt.Fprintf(os.Stderr, "%s: %s\n", title, message)
		return
	}
	winmsg.Error(title, message)
}
