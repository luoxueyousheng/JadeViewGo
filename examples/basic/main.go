//go:build windows || (linux && (amd64 || arm64) && !jadeview_cgo) || (linux && amd64 && cgo)

// JadeView Go 封装 · 跨平台可交互示例（Windows / Linux 通用，单一代码库）。
//
// 演示内容：窗口、事件桥、IPC 双向通信、异步对话框、系统通知、托盘菜单、
// 文件拖放（drag-drop 事件 + 同步拦截）、窗口拖动区（jade-region-drag）、
// YAML 持久化、剪贴板、NTP 网络时间、HWND/窗口ID 互查、显示器/系统信息。
// 平台差异统一用 runtime.GOOS 分支处理，两端均可直接构建运行。
//
// 运行（从仓库根目录，见 examples/README.md）：
//
//	Windows: go -C examples run ./basic            （纯 Go，无需 C 编译器，单 exe 自包含 DLL）
//	Linux  : go -C examples run ./basic            （默认纯 Go，运行时需 JadeView 动态库）
//
// 关键时序（官方要求）：
//  1. app-ready 必须在 Init 之前注册；
//  2. 建窗、协议服务、托盘等都放在 app-ready 回调里；
//  3. app-ready 的来源 ID 为 0，JSON 的 ok:true 表示成功。
package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	jadeview "github.com/luoxueyousheng/JadeViewGo/v3"
)

// 前端站点（HTML/CSS/JS，含子目录）。加载方式三选一，见 onAppReady 里的 plan：
//
//	0 JAPK 资源包（app.japk 内存加载 + 协议服务 JAPK 模式，加密/混淆分发）
//	1 协议服务挂 basic/site 源码目录（hotReload 即时刷新，开发调试）
//	2 进程内回环 HTTP 直出 embed.FS（零落盘，单 exe 分发）——siteFS 即为此保留
//
// `all:` 前缀确保以 . 和 _ 开头的文件也被包含。
//
//go:embed all:site
var siteFS embed.FS

//go:embed icon.ico
var iconICO []byte

//go:embed app.japk
var appJAPK []byte

// titlebarHeight 标题栏覆盖层高度（像素），须与前端 fluent.css 里
// #app 的网格行高（.title-bar 所在行）保持一致，否则内置控制按钮与自绘内容错位。
const titlebarHeight = 40

var (
	mainWindowID atomic.Uint32
	trayID       uint32
	alwaysOnTop  atomic.Bool
	rejectDrops  atomic.Bool // 拖拽页开关：开启后在 drag-drop 的 enter 子事件里同步拒绝拖入
	dataDir      string      // JadeView 数据目录（库运行时数据，WebView 内核要求必须在磁盘上）
)

func main() {
	runtime.LockOSThread()
	if err := jadeview.Preload(); err != nil {
		fmt.Println(err)
		return
	}

	fmt.Printf("平台: %s/%s\n", runtime.GOOS, runtime.GOARCH)

	// dataDir 是库自身的运行时数据目录（WebView2 用户数据、YAML 存储），无法免除。
	// 注意与协议服务挂的站点目录分开：库会持续往 dataDir 写数据，
	// 若协议服务根目录与之相同/嵌套，热载监视会陷入「写→刷新」死循环。
	dataDir = filepath.Join(os.TempDir(), "jadeview-demo", "data")
	_ = os.MkdirAll(dataDir, 0o755)
	// 开发模式下把库日志落盘，崩溃时（如 RUNTIME_PANIC）可直接查 panic 详情
	logPath := filepath.Join(os.TempDir(), "jadeview-demo", "jadeview.log")
	fmt.Println("库日志:", logPath)

	// 启动使用 v3 结构化事件。保留需要同步返回值的命名事件（如 drag-drop）。
	if sub := jadeview.OnAppEvent(jadeview.EventTypeAll, func(event jadeview.TypedEvent) {
		if event.Name == jadeview.EventAppReady {
			onAppReady(event.Data)
		}
	}); sub == 0 {
		fmt.Println("注册 app-ready 失败")
		return
	}
	jadeview.On(jadeview.EventWindowClosed, func(id uint32, _ string) string {
		fmt.Printf("[事件] window-closed id=%d\n", id)
		return ""
	})
	jadeview.On(jadeview.EventWindowAllClosed, func(_ uint32, _ string) string {
		fmt.Println("[事件] 所有窗口已关闭，退出")
		jadeview.Exit()
		return ""
	})
	jadeview.On(jadeview.EventThemeChanged, func(_ uint32, data string) string {
		fmt.Printf("[事件] 系统主题变化: %s\n", data)
		// 转发给前端，System 模式下页面据此重算明暗
		if view := jadeview.GetDefaultWebView(mainWindowID.Load()); view != 0 {
			jadeview.SendIPCMessage(view, "theme-changed", data)
		}
		return ""
	})
	jadeview.On(jadeview.EventWindowStateChanged, func(id uint32, data string) string {
		// 转发给前端：Linux 自绘窗口据此切换 最大化/还原 图标、去掉圆角阴影贴边显示
		if view := jadeview.GetDefaultWebView(id); id == mainWindowID.Load() && view != 0 {
			jadeview.SendIPCMessage(view, "window-state-changed", data)
		}
		return ""
	})
	jadeview.On(jadeview.EventDragDrop, onDragDrop)
	jadeview.On(jadeview.EventMenuCommand, onMenuCommand)
	jadeview.On(jadeview.EventTrayEvent, func(_ uint32, data string) string {
		if jsonStr(data, "event") == "right-click" {
			jadeview.PopupMenu(0, []jadeview.MenuItem{
				{ID: "show", Label: "显示窗口"}, {ID: "hide", Label: "隐藏窗口"},
				{ID: "sep1", Kind: jadeview.MenuSeparator}, {ID: "quit", Label: "退出"},
			}, nil)
		}
		return ""
	})
	jadeview.On(jadeview.EventCrash, func(_ uint32, data string) string {
		fmt.Printf("[事件] 崩溃报告: %s\n", data) // data 为 Crash* 错误代码
		return ""
	})
	jadeview.On(jadeview.EventJapkLoadFailed, func(_ uint32, data string) string {
		fmt.Printf("[事件] JAPK 加载失败: %s\n", data) // LoadFromBytes 的错误详情异步回报
		return ""
	})

	// 2) IPC 处理器（前端 jade.invoke 的目标）
	registerIPCHandlers()

	// 3) 初始化（版本号在 Init 之后才可取）。
	// app_signature 建议用反域名格式（如 com.jadeviewgo.demo）：它会成为 JAPK 模式下
	// JADE:// URL 的主机名，且须与 JAPK 打包时的签名一致。
	if !jadeview.Init(true, logPath, dataDir, "jadeview-go-demo", "com.jadeviewgo.demo", true) {
		fmt.Println("Init 失败")
		return
	}
	fmt.Println("JadeView 版本:", jadeview.Version())

	// 4) 阻塞运行消息循环
	jadeview.RunMessageLoop()
	fmt.Println("消息循环结束")
}

func onAppReady(data []byte) {
	var result struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal(data, &result); err != nil || !result.OK {
		fmt.Println("[app-ready] 初始化失败:", string(data))
		jadeview.Exit()
		return
	}
	fmt.Println("[app-ready] 初始化成功")

	// 前端加载方式（三选一）：
	//   0 = JAPK 资源包：go:embed 的 app.japk 内存加载（请使用与 Init 配置一致、可通过原生验证的签名包），
	//       再以空路径调 SetProtocolServicePath——协议服务转为内存 JAPK 模式；
	//   1 = 协议服务挂 basic/site 源码目录（hotReload：改页面文件即时刷新，适合开发调试）；
	//   2 = 进程内 127.0.0.1 HTTP 直出 embed.FS（零落盘，适合分发单 exe）。
	// 三种方式返回的 URL 都直接用于建窗导航（JAPK 模式形如 JADE://<app_signature>）。
	plan := 2
	var url string
	switch plan {
	case 0:
		// app_name/app_signature 须与 Init 一致；错误详情经 japk-load-failed 事件异步回报
		if rc := jadeview.LoadFromBytes(appJAPK); rc != 0 {
			fmt.Println("[app-ready] JAPK 加载失败, 错误码:", rc)
			jadeview.Exit()
			return
		}
		u, ok := jadeview.SetProtocolServicePath("", false) // 空路径=服务 LoadFromBytes 加载的内存资源包
		if !ok {
			fmt.Println("协议服务(JAPK 模式)设置失败")
			jadeview.Exit()
			return
		}
		url = u
	case 1:
		siteDir, err := resolveSiteDir()
		if err != nil {
			fmt.Println("找不到前端站点目录:", err)
			jadeview.Exit()
			return
		}
		u, ok := jadeview.SetProtocolServicePath(siteDir, true)
		if !ok {
			fmt.Println("协议服务设置失败")
			jadeview.Exit()
			return
		}
		url = u
	case 2:
		u, err := serveSite()
		if err != nil {
			fmt.Println("启动内置站点服务失败:", err)
			jadeview.Exit()
			return
		}
		url = u
	}

	fmt.Println("[app-ready] 站点 URL:", url)

	// 按平台建窗（前端经 PreloadJS 注入的 __JV_ENV 同步做界面适配，见 app.js applyPlatform）：
	//   Windows 11 : BarOverlay（库内置右上角控制按钮）+ 透明窗口 + Mica 材质（Fluent 2 推荐组合）
	//   Windows 10 : BarOverlay 可用，但无 DWM 材质——不开透明，用纯色背景
	//   Linux      : hidden + 透明窗口，圆角/阴影/控制按钮全部由前端自绘
	//                （title-overlay 也可用，但覆盖层样式上游暂不支持运行时定制、
	//                深色主题下固定深灰图标不可见，故整体改为自绘方案，随主题换色）
	win11 := runtime.GOOS == "windows" && jadeview.IsWindows11()
	opts := jadeview.DefaultWindowOptions()
	opts.Title = "JadeView Go Demo (" + runtime.GOOS + "/" + runtime.GOARCH + ")"
	opts.Width = 1000
	opts.Height = 720
	opts.MinWidth = 640
	opts.MinHeight = 480
	if runtime.GOOS == "windows" {
		opts.TitleBarStyle = jadeview.TitleBarStyle.Overlay // 保留边框 + 无标题栏 + 内置控制按钮（可随主题定制）
	} else {
		opts.TitleBarStyle = jadeview.TitleBarStyle.Hidden // 保留边框 + 无标题栏，控制按钮由前端自绘
	}
	if win11 {
		opts.Transparent = true // 配合 Mica 材质
	} else if runtime.GOOS == "windows" {
		opts.BackgroundColor = "#F3F3F3FF" // Win10：无 DWM 材质，先给初始纯色，前端随明暗主题再覆盖
	} else {
		opts.Transparent = true // Linux：透明窗口，圆角/阴影/纯色底由前端自绘（fluent.css）
	}
	opts.Theme = jadeview.Theme.System
	opts.AutoSaveState = true

	// WebView 设置从常用默认值出发（允许自动播放/右键/全屏/自动填充），只改需要的项。
	// PreloadJS 在页面任何脚本运行前注入：把平台信息挂到 window.__JV_ENV，
	// 前端启动即可同步读取、无需异步等 "env" IPC（该通道仍保留作兜底）。
	settings := jadeview.DefaultWebViewSettings()
	if plan == 2 {
		settings.IPCAllowedOrigins = strings.TrimSuffix(url, "/index.html")
	}
	settings.PreloadJS = fmt.Sprintf("window.__JV_ENV={os:%q,arch:%q,win11:%v};",
		runtime.GOOS, runtime.GOARCH, win11)
	windowID := jadeview.CreateWindow(url, 0, &opts, &settings)
	if windowID == 0 {
		fmt.Println("创建窗口失败")
		jadeview.Exit()
		return
	}
	mainWindowID.Store(windowID)
	fmt.Printf("[app-ready] 窗口创建已受理 id=%d\n", windowID)

	// Mica 材质仅 Win11；标题栏覆盖层仅 Windows（高 40，与页面 .title-bar / #app 网格行高一致）。
	// 图标色初始按浅色主题给，前端探测到实际明暗后经 apply-titlebar 通道再同步。
	// 非 Win11 平台的纯色背景由前端启动时经 set-backdrop(none) 随明暗主题设置。
	if win11 {
		jadeview.SetWindowBackdrop(windowID, jadeview.Backdrop.Mica)
	}
	if runtime.GOOS == "windows" {
		applyTitlebar(windowID, "#1A1A1A", "#E5E5E5")
	}

	setupTray()
}

// resolveSiteDir 从仓库根目录、示例模块或 basic 目录定位站点源码。
func resolveSiteDir() (string, error) {
	for _, dir := range []string{"site", "basic/site", "examples/basic/site"} {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return filepath.Abs(dir)
		}
	}
	return "", fmt.Errorf("未找到示例站点，请检查 examples/basic/site")
}

// serveSite 在 127.0.0.1 随机端口上起 HTTP 服务，直接以
// go:embed 的 site/ 为根，返回入口 URL。前端文件全程只存在于 exe 内，磁盘零副本。
// 仅监听回环地址；生产环境若担心本机其它进程访问，可在 Handler 外再校验随机 token。
func serveSite() (string, error) {
	sub, err := fs.Sub(siteFS, "site")
	if err != nil {
		return "", err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0") // 随机空闲端口
	if err != nil {
		return "", err
	}
	go func() {
		srv := &http.Server{Handler: http.FileServer(http.FS(sub))}
		_ = srv.Serve(ln) // 进程退出即销毁，无需优雅关闭
	}()
	return "http://" + ln.Addr().String() + "/index.html", nil
}

// jsonStr / jsonNum 从 invoke 的 payload JSON 里取字段（容错：非 JSON/缺字段返回零值）。
func jsonStr(data, key string) string {
	var m map[string]any
	_ = json.Unmarshal([]byte(data), &m)
	v, _ := m[key].(string)
	return v
}

func jsonNum(data, key string) float64 {
	var m map[string]any
	_ = json.Unmarshal([]byte(data), &m)
	v, _ := m[key].(float64)
	return v
}

// setupTray 创建托盘图标与右键菜单。
// Windows 直接用 .ico；Linux 托盘走 StatusNotifier 协议（KDE 原生支持，
// GNOME 需 AppIndicator 扩展），先经 D-Bus 探测，无协议实现时跳过。
func setupTray() {
	if runtime.GOOS == "linux" && !hasStatusNotifierWatcher() {
		fmt.Println("[托盘] 跳过：桌面无 StatusNotifier 托盘协议（GNOME 需安装 AppIndicator 扩展）")
		return
	}
	trayID = jadeview.TrayCreate()
	if trayID == 0 {
		fmt.Println("[托盘] 创建失败（当前桌面环境可能不支持，跳过）")
		return
	}
	if runtime.GOOS == "windows" {
		jadeview.TraySetIconFromData(trayID, iconICO) // 内存图标，不落盘（.ico 是 Windows 格式）
	}
	jadeview.TraySetTooltip(trayID, "JadeView Go Demo")
	jadeview.TraySetVisible(trayID, true)
	fmt.Printf("[托盘] 已创建 id=%d\n", trayID)
}

// hasStatusNotifierWatcher 检查会话 D-Bus 上是否有托盘协议实现
// （org.kde.StatusNotifierWatcher：KDE 原生、GNOME 装 AppIndicator 扩展后有）。
// beta.10 的 tray_create 在无托盘协议的桌面上会让库 GUI 线程 panic 而非返回 0
// （已反馈上游），故必须先行探测；探测失败按不支持处理，宁可无托盘也不崩。
func hasStatusNotifierWatcher() bool {
	out, err := exec.Command("dbus-send", "--session", "--dest=org.freedesktop.DBus",
		"--type=method_call", "--print-reply", "/org/freedesktop/DBus",
		"org.freedesktop.DBus.NameHasOwner", "string:org.kde.StatusNotifierWatcher").Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), "true")
}

// onDragDrop 处理拖拽生命周期事件（v2.2 替代 file-drop）。event_data 为 JSON，
// type 字段区分子事件：enter/drop 带 paths+坐标，over 只带坐标，leave 无附加字段。
// 宿主注册本事件后会接管拖拽，页面收不到原生 DOM drop——故全程转发给前端拖拽页展示。
//
// enter/drop 由库在 GUI 线程内联同步调用并即时读取返回值（v2.3 同步拦截）：
// 返回空串（→NULL）= 放行/走默认逻辑；返回非空 = 拒绝拖入（enter）/宿主已消费（drop）。
// 必须尽快返回，转发一律丢给 goroutine，不在回调里做重活。
func onDragDrop(_ uint32, data string) string {
	typ := jsonStr(data, "type")
	if typ != "over" { // over 随鼠标移动高频触发，不刷控制台
		fmt.Printf("[事件] drag-drop: %s\n", data)
	}
	if view := jadeview.GetDefaultWebView(mainWindowID.Load()); view != 0 {
		go jadeview.SendIPCMessage(view, "drag-drop", data)
	}
	switch typ {
	case "enter":
		if rejectDrops.Load() {
			return "1" // 非空经 jade_text_create 回传非 NULL → 拒绝本次拖拽（不会再有 drop）
		}
	case "drop":
		return "1" // 文件路径已由宿主消费（转发前端展示），不交给默认逻辑
	}
	return ""
}

func onMenuCommand(_ uint32, data string) string {
	windowID := mainWindowID.Load()
	switch jsonStr(data, "item_id") {
	case "show":
		jadeview.SetWindowVisible(windowID, true)
		jadeview.SetWindowFocus(windowID)
	case "hide":
		jadeview.SetWindowVisible(windowID, false)
	case "quit":
		jadeview.Exit()
	}
	return ""
}

func applyTitlebar(windowID uint32, foreground, hover string) {
	jadeview.SetWindowTitleBarStyle(windowID, jadeview.TitlebarStyleOptions{Height: titlebarHeight, ForegroundColor: foreground, ButtonHoverBackgroundColor: hover})
}

func registerIPCHandlers() {
	// --- 运行环境：前端启动时先取平台，据此适配标题栏/材质（见 app.js applyPlatform） ---
	jadeview.RegisterIPCHandler("env", func(_ uint32, _ string) string {
		win11 := runtime.GOOS == "windows" && jadeview.IsWindows11()
		b, _ := json.Marshal(map[string]any{"os": runtime.GOOS, "arch": runtime.GOARCH, "win11": win11})
		return string(b)
	})

	// --- 外观：主题 / 标题栏 / 材质 / 缩放 ---

	// 设置窗口主题：payload {"mode":"Light"|"Dark"|"System"}
	jadeview.RegisterIPCHandler("set-theme", func(wid uint32, data string) string {
		mode := jsonStr(data, "mode")
		if mode == "" {
			return "缺少 mode"
		}
		ok := jadeview.SetWindowTheme(jadeview.GetWebViewParentWindow(wid), mode)
		return fmt.Sprintf("set_window_theme(%s): %v", mode, ok)
	})

	// 同步标题栏覆盖层图标色：payload {"dark":true|false}（仅样式，按钮功能库内置）。
	// 覆盖层运行时定制为 Windows 专属（上游限制）；非 Windows 无覆盖层，
	// 控制按钮由前端自绘（用 CSS 变量随主题换色，无需宿主参与）。
	jadeview.RegisterIPCHandler("apply-titlebar", func(wid uint32, data string) string {
		if runtime.GOOS != "windows" {
			return "标题栏: 前端自绘控制按钮（随主题自动换色，无需覆盖层）"
		}
		if strings.Contains(data, "true") {
			applyTitlebar(jadeview.GetWebViewParentWindow(wid), "#FFFFFF", "#3A3A3A")
			return "标题栏: 深色图标方案"
		}
		applyTitlebar(jadeview.GetWebViewParentWindow(wid), "#1A1A1A", "#E5E5E5")
		return "标题栏: 浅色图标方案"
	})

	// 切换窗口材质：payload {"type":"mica"|"micaAlt"|"acrylic"|"none","color":"#RRGGBBAA"}
	// 纯色（none→set_window_background_color）全平台可用；DWM 材质仅 Windows 11。
	jadeview.RegisterIPCHandler("set-backdrop", func(wid uint32, data string) string {
		t := jsonStr(data, "type")
		if t == "none" {
			color := jsonStr(data, "color")
			if color == "" {
				color = "#F3F3F3FF"
			}
			ok := jadeview.SetWindowBackgroundColor(jadeview.GetWebViewParentWindow(wid), color)
			return fmt.Sprintf("纯色背景 %s: %v", color, ok)
		}
		if runtime.GOOS != "windows" {
			return "系统材质（Mica/Acrylic）仅 Windows 11 支持，请使用纯色背景"
		}
		ok := jadeview.SetWindowBackdrop(jadeview.GetWebViewParentWindow(wid), t)
		return fmt.Sprintf("set_window_backdrop(%s): %v", t, ok)
	})

	// WebView 缩放：payload {"level":1.25}
	jadeview.RegisterIPCHandler("zoom", func(wid uint32, data string) string {
		level := jsonNum(data, "level")
		if level <= 0 {
			level = 1.0
		}
		ok := jadeview.SetWebViewZoom(wid, level)
		return fmt.Sprintf("set_webview_zoom(%.2f): %v", level, ok)
	})

	// --- IPC 测试 ---

	// 回声：原样返回 payload + 服务端时间戳
	jadeview.RegisterIPCHandler("ipc-echo", func(_ uint32, data string) string {
		return fmt.Sprintf(`{"echo":%s,"serverTime":%q}`, data, time.Now().Format("15:04:05.000"))
	})

	// 后端主动推送：异步连发 3 条 push-demo 消息（验证宿主→前端方向）
	jadeview.RegisterIPCHandler("ipc-push", func(wid uint32, _ string) string {
		go func() {
			for i := 1; i <= 3; i++ {
				time.Sleep(400 * time.Millisecond)
				jadeview.SendIPCMessage(wid, "push-demo",
					fmt.Sprintf(`{"seq":%d,"time":%q}`, i, time.Now().Format("15:04:05.000")))
			}
		}()
		return "已排队 3 条推送（间隔 400ms）"
	})

	// Toast 契约演示：按 DESIGN.md §12 的 payload 规范经 "toast" 事件推送
	jadeview.RegisterIPCHandler("demo-toast", func(wid uint32, data string) string {
		level := jsonStr(data, "level")
		if level == "" {
			level = "info"
		}
		payload := map[string]any{
			"level":   level,
			"title":   map[string]string{"info": "提示", "success": "已完成", "warning": "请注意", "error": "出错了"}[level],
			"message": fmt.Sprintf("这是一条来自 Go 宿主的 %s 通知（%s）。", level, time.Now().Format("15:04:05")),
		}
		if level == "error" {
			payload["duration"] = 0 // 错误不自动消失
		}
		b, _ := json.Marshal(payload)
		ok := jadeview.SendIPCMessage(wid, "toast", string(b))
		return fmt.Sprintf("toast 已推送: %v", ok)
	})

	// --- 拖拽 ---

	// 切换 enter 同步拦截：payload {"on":true|false}。开启后文件一拖进窗口即被拒绝，
	// 系统光标变为禁止样式，也不会再收到 drop（见 onDragDrop）。
	jadeview.RegisterIPCHandler("drag-reject", func(_ uint32, data string) string {
		on := strings.Contains(data, "true")
		rejectDrops.Store(on)
		return fmt.Sprintf("拒绝拖入: %v", on)
	})

	// --- 系统信息 ---
	jadeview.RegisterIPCHandler("sysinfo", func(_ uint32, _ string) string {
		locale, _ := jadeview.GetLocale()
		wv, _ := jadeview.GetWebViewVersion()
		info := fmt.Sprintf("平台 %s/%s | JadeView %s | WebView %s | 语言 %s",
			runtime.GOOS, runtime.GOARCH, jadeview.Version(), wv, locale)
		if runtime.GOOS == "windows" {
			info += fmt.Sprintf(" | Win11: %v", jadeview.IsWindows11())
		}
		return info
	})
	jadeview.RegisterIPCHandler("displays", func(_ uint32, _ string) string {
		v, _ := jadeview.GetDisplaysInfo()
		if len(v) > 160 {
			v = v[:160] + "..."
		}
		return v
	})

	// --- 异步对话框：弹框后立即返回，结果经 SendIPCMessage 推回页面 ---
	jadeview.RegisterIPCHandler("open-file", func(wid uint32, _ string) string {
		jadeview.ShowOpenDialogAsync(jadeview.FileDialogParams{WindowID: jadeview.GetWebViewParentWindow(wid), Title: "选择文件"},
			func(result string) { jadeview.SendIPCMessage(wid, "dialog-result", result) })
		return "打开对话框已弹出"
	})
	jadeview.RegisterIPCHandler("save-file", func(wid uint32, _ string) string {
		jadeview.ShowSaveDialogAsync(jadeview.FileDialogParams{WindowID: jadeview.GetWebViewParentWindow(wid), Title: "保存为"},
			func(result string) { jadeview.SendIPCMessage(wid, "dialog-result", result) })
		return "保存对话框已弹出"
	})
	jadeview.RegisterIPCHandler("msgbox", func(wid uint32, _ string) string {
		jadeview.ShowMessageBoxAsync(jadeview.MessageBoxParams{
			WindowID: jadeview.GetWebViewParentWindow(wid), Title: "提示", Message: "这是一个来自 Go 的消息框",
			Type: jadeview.MsgBoxType.Info, Buttons: "确定|取消",
		}, func(result string) { jadeview.SendIPCMessage(wid, "dialog-result", result) })
		return "消息框已弹出"
	})
	jadeview.RegisterIPCHandler("notify", func(_ uint32, _ string) string {
		ok := jadeview.ShowNotification(jadeview.NotificationParams{
			Summary: "JadeView Go", Body: "这是一条系统通知", Timeout: -1,
		})
		return fmt.Sprintf("通知发送: %v", ok)
	})

	// --- YAML 持久化（存于 Init 设置的 data_directory，须在 app-ready 后调用） ---
	jadeview.RegisterIPCHandler("yaml-set", func(_ uint32, _ string) string {
		rc := jadeview.YAMLSet("demo", "app.name", "JadeView-Go")
		rc2 := jadeview.YAMLSet("demo", "app.updated", time.Now().Format("2006-01-02 15:04:05"))
		return fmt.Sprintf("写入 rc=%d,%d", rc, rc2)
	})
	jadeview.RegisterIPCHandler("yaml-get", func(_ uint32, _ string) string {
		v, _ := jadeview.YAMLGet("demo", "app.name")
		return "app.name = " + v
	})
	jadeview.RegisterIPCHandler("yaml-all", func(_ uint32, _ string) string {
		v, _ := jadeview.YAMLGetAll("demo")
		return v
	})

	// --- 剪贴板 / NTP 网络时间 ---
	jadeview.RegisterIPCHandler("clip-write", func(_ uint32, _ string) string {
		text := "JadeView " + time.Now().Format("15:04:05")
		ok := jadeview.ClipboardWriteText(text)
		return fmt.Sprintf("写入剪贴板 %q: %v", text, ok)
	})
	jadeview.RegisterIPCHandler("clip-read", func(_ uint32, _ string) string {
		v, ok := jadeview.ClipboardReadText()
		if !ok {
			return "剪贴板读取失败"
		}
		return "剪贴板: " + v
	})
	jadeview.RegisterIPCHandler("ntp", func(_ uint32, _ string) string {
		// 空字符串 = 使用内置服务器列表逐个尝试；返回 UTC 毫秒，-1 失败
		ms := jadeview.NTPNow("")
		if ms < 0 {
			return "NTP 获取失败（检查 UDP/123 出站网络）"
		}
		utc := time.UnixMilli(ms).UTC()
		return fmt.Sprintf("NTP UTC: %s（北京时间 %s）",
			utc.Format("15:04:05"), utc.Add(8*time.Hour).Format("15:04:05"))
	})

	// --- 窗口操作 ---
	jadeview.RegisterIPCHandler("toggle-top", func(wid uint32, _ string) string {
		top := !alwaysOnTop.Load()
		alwaysOnTop.Store(top)
		jadeview.SetWindowAlwaysOnTop(jadeview.GetWebViewParentWindow(wid), top)
		return fmt.Sprintf("置顶: %v", top)
	})
	jadeview.RegisterIPCHandler("minimize", func(wid uint32, _ string) string {
		jadeview.MinimizeWindow(jadeview.GetWebViewParentWindow(wid))
		return "已最小化"
	})
	// maximize / close 供前端自绘控制按钮调用（非 Windows 的 no-titlebar 窗口）
	jadeview.RegisterIPCHandler("maximize", func(wid uint32, _ string) string {
		jadeview.ToggleWindowMaximize(jadeview.GetWebViewParentWindow(wid))
		return fmt.Sprintf("最大化切换，当前: %v", jadeview.IsWindowMaximized(jadeview.GetWebViewParentWindow(wid)))
	})
	jadeview.RegisterIPCHandler("close", func(wid uint32, _ string) string {
		jadeview.CloseWindow(jadeview.GetWebViewParentWindow(wid))
		return "关闭请求已发出"
	})
	jadeview.RegisterIPCHandler("bounds", func(wid uint32, _ string) string {
		v, _ := jadeview.GetWindowBounds(jadeview.GetWebViewParentWindow(wid))
		return "窗口边界: " + v
	})
	jadeview.RegisterIPCHandler("hwnd", func(wid uint32, _ string) string {
		// Linux 下句柄语义由库决定（可能为 0），此处仅作演示。
		h := jadeview.GetWindowHWND(jadeview.GetWebViewParentWindow(wid))
		back := jadeview.GetWindowID(h)
		return fmt.Sprintf("HWND=0x%X → 反查窗口ID=%d（当前=%d）", h, back, jadeview.GetWebViewParentWindow(wid))
	})
	jadeview.RegisterIPCHandler("fullscreen", func(wid uint32, _ string) string {
		to := !jadeview.IsWindowFullscreen(jadeview.GetWebViewParentWindow(wid))
		jadeview.SetWindowFullscreen(jadeview.GetWebViewParentWindow(wid), to)
		return fmt.Sprintf("全屏: %v", to)
	})
	jadeview.RegisterIPCHandler("devtools", func(wid uint32, _ string) string {
		if jadeview.IsWebViewDevToolsOpen(wid) {
			jadeview.CloseWebViewDevTools(wid)
			return "DevTools 已关闭"
		}
		jadeview.OpenWebViewDevTools(wid)
		return "DevTools 已打开"
	})
	jadeview.RegisterIPCHandler("flash", func(wid uint32, _ string) string {
		// Windows 闪烁任务栏；Linux 对应 urgency 提示，依桌面环境而定
		return fmt.Sprintf("闪烁窗口: %v", jadeview.FlashWindow(jadeview.GetWebViewParentWindow(wid), 5))
	})
}
