package app

import (
	"fmt"
	"os"
)

const sdkSkipVersionCheckEnv = "CLAUDE_AGENT_SDK_SKIP_VERSION_CHECK"

// disableSDKVersionProbe prevents the SDK from treating AudioUI's host
// executable as the Claude CLI. The native Claude CLI is version-checked by
// claudecli.ResolveNative before every run.
func disableSDKVersionProbe() error {
	return os.Setenv(sdkSkipVersionCheckEnv, "1")
}

type runMode int

const (
	modeGUI runMode = iota
	modeVersion
	modeHelp
	modeSelfCheck
	modeProbeRenderer
)

func parseMode(args []string) runMode {
	for _, arg := range args {
		switch arg {
		case "--version", "-version", "-v":
			return modeVersion
		case "--help", "-h", "-help":
			return modeHelp
		case "--self-check":
			return modeSelfCheck
		case "--probe-renderer":
			return modeProbeRenderer
		}
	}
	return modeGUI
}

func printHelp() {
	fmt.Println("AudioUI")
	fmt.Println()
	fmt.Println("用法:")
	fmt.Println("  audio-ui.exe                  启动工作台")
	fmt.Println("  audio-ui.exe --version, -v    输出版本")
	fmt.Println("  audio-ui.exe --self-check     无界面环境自检并写入 logs/self-check.json")
	fmt.Println("  audio-ui.exe --probe-renderer 离屏 WebView2 隔离与逐帧确定性探针")
	fmt.Println()
	fmt.Println("环境变量:")
	fmt.Println("  AUDIOUI_HOME          覆盖便携根目录（开发/诊断）")
	fmt.Println("  AUDIOUI_LOG_STDERR=1  同时把日志写到 stderr")
}
