# JadeView Go v3

JadeView WebView 桌面库的 Go 封装。当前源码对接 JadeView 3.3，共用原生 ABI `0x00030004`，需要 Go 1.23+。

| 平台 | 架构 | 原生运行库 | 构建与运行 |
| --- | --- | --- | --- |
| Windows | amd64 | **3.3.0.26L01** | 上游尚未提供 3.3.1 x64 包；内嵌 ABI 和公开导出一致的 3.3.0 DLL，需要 WebView2 Runtime。 |
| Windows | 386 / arm64 | **3.3.1.26L01** | 无需 cgo；DLL 内嵌 exe，需要 WebView2 Runtime。 |
| Linux | amd64 / arm64 | **3.3.1.26L01** | 默认纯 Go；运行时加载对应架构的 libJadeView.so，需要兼容的 glibc、GTK 3 和 WebKitGTK 4.1。 |

## 安装

在你的项目目录（包含 `go.mod`）执行，安装或升级到最新版本：

```sh
go get github.com/luoxueyousheng/JadeViewGo/v3@latest
```

如需固定在本版：

```sh
go get github.com/luoxueyousheng/JadeViewGo/v3@v3.3.1
```

Go 会把解析出的具体版本写入 `go.mod`，编译时不会自动追踪最新版。代码里的导入路径保留 `/v3`，不加版本后缀：

```go
import jadeview "github.com/luoxueyousheng/JadeViewGo/v3"
```

`v3.3.1` 的各架构原生版本见上表。旧 Go 模块 `v3.0.1` 使用上一代 ABI；手工替换 DLL/SO 时必须使用与所编译 SDK 匹配的 ABI。

## SDK 与示例

| 内容 | 位置 |
| --- | --- |
| Go SDK、C 头文件、各平台原生运行库 | 仓库根模块、`include/` 与 `lib/` |
| 基础示例 | [examples/](examples/README.md)，独立 Go 模块，不随 SDK 模块下载 |
| 完整交互示例 | [JadeView Playground](https://github.com/luoxueyousheng/jadeview-playground)，独立仓库 |

SDK 导入路径不变。在根目录执行 `go test ./...` 测试 SDK；从根目录运行基础示例用 `go -C examples run ./basic`，各平台的构建和运行参数见 [示例 README](examples/README.md)。

基础示例和已发布 Playground 仍使用 `v3.0.1`，未随本次 SDK 绑定升级。使用 3.3 构建自己的宿主时，原来依赖 `window.jade` 的前端也须迁移到 [JadeView Web SDK](https://jade.run/sdks/web-sdk/quickstart)。

Windows 的 SDK 内嵌当前架构 DLL；可执行文件同目录的 `JadeView.dll` 优先。没有 Common Controls v6 声明的宿主在加载时会使用兼容激活上下文；需要分层子窗口时仍建议在宿主清单声明 Windows 8 或更新版本的兼容性。

Linux 默认通过 purego 加载 `libJadeView.so`，顺序为 `JADEVIEW_LIBRARY`、可执行文件同目录、系统动态库搜索路径。目标机需要完整 WebKitGTK 运行包（含辅助进程）及 GIO TLS 后端；只有使用系统 JAPK 挂载时还需要 WinFsp 2.x 或 FUSE3。仅 Linux amd64 支持通过构建标签 `jadeview_cgo` 选择旧 cgo 后端。

## 快速开始

```go
package main

import (
    "encoding/json"
    "log"
    "runtime"

    jadeview "github.com/luoxueyousheng/JadeViewGo/v3"
)

func main() {
    runtime.LockOSThread()
    if err := jadeview.Preload(); err != nil {
        log.Fatal(err)
    }
    if sub := jadeview.OnAppEvent(jadeview.EventTypeAll, func(event jadeview.TypedEvent) {
        if event.Name != jadeview.EventAppReady {
            return
        }
        var result struct { OK bool `json:"ok"` }
        if err := json.Unmarshal(event.Data, &result); err != nil || !result.OK {
            log.Print(string(event.Data))
            jadeview.Exit()
            return
        }
        if jadeview.CreateWindow("about:blank", 0, nil, nil) == 0 {
            jadeview.Exit()
        }
    }); sub == 0 {
        log.Fatal("无法订阅 app-ready")
    }
    jadeview.On(jadeview.EventWindowAllClosed, func(uint32, string) string {
        jadeview.Exit()
        return ""
    })
    if !jadeview.Init(false, "", "", "my-app", "com.example.myapp", false) {
        log.Fatal("JadeView 初始化未受理")
    }
    jadeview.RunMessageLoop()
}
```

## 从 v2 迁移

- `app-ready` 的来源 ID 是 `0`；解析 JSON 的 `ok:true`，不再判断来源 ID 是否为 `1`。建窗返回非零只代表已受理，操作页面前要等加载完成。
- `CreateWindow` 返回 **Window ID**，用于尺寸、标题、窗口关闭与对话框；`DefaultWebView(windowID)` 返回 **WebView ID**，用于导航、历史、缩放、脚本、IPC、页面打印、DevTools 与视图资源。IPC 回调参数为 WebView ID，调用窗口 API 前用 `WebViewParentWindow` 转换。
- `FrameStyle` 拆成创建期的 `NoFrame` 和 `TitleBarStyle`（`default`、`hidden`、`BarOverlay`）；运行中可用 `SetWindowFrame` 切换标题栏，不改变边框。标题栏配色迁移至 `SetTitlebarStyle`。
- JadeView 3.3 用 `IPCAllowedOrigins` 替换 `CORSAllowedOrigins`；外部来源应显式列出。移除了旧的 PostMessage 转发事件和 `PostMessageAllowedOrigins`，宿主 IPC 改由前端 Web SDK 的 `jade.invoke()` 发起。创建接口传 `nil` 时使用原生默认值。
- 3.3 新增 Windows `SetWindowBorderColor`、创建期 `WindowOptions.CornerRadius`、`TitleBarStyle.OverlayRounded`、`Backdrop.JadeMica` 和菜单项 `Dangerous` 标记。消息框 `Buttons` 使用 `确定|取消` 分隔格式；`SetTitle` 传空字符串恢复跟随页面标题。
- `ExecuteJavaScript` 返回 64 位 `RequestID`，不再发出 `javascript-result`。用 `GetRequestResult` 查询，完成后调用 `ReleaseRequest`。
- 托盘右键监听 `EventTrayEvent` 后用 `PopupMenu` 弹出菜单，在 `EventMenuCommand` 中读取字符串 `item_id`；网页右键模板用 `SetContextMenu`。
- 网页权限使用 `SetWebviewPermissionDecisionHandler` 返回 `PermissionDefault`、`PermissionAllow` 或 `PermissionDeny`；旧的 Go 二态回调接口已移除，清除仍用 `ClearWebviewPermissionHandler`。
- 普通命名事件仍用 `On` / `Off`；已进入的回调可在 `Off` 返回后继续执行，Go 在原生确认回调结束后才复用槽位。

## v3 API 覆盖

本节描述当前源码的覆盖范围；已发布的 `v3.0.0-beta.4` 标签不含以下新增封装。Go 封装会在边界上复制原生数据并释放原生内存，不需要宿主手动释放原生指针。

| 功能 | Go 接口 |
| --- | --- |
| ABI 查询 | `GetABIInfo` |
| 结构化事件 | `OnAppEvent`、`OnWindowEvent`、`OnWebViewEvent`、`UnsubscribeEvent` |
| 事件快照 | 回调收到 Go 拥有的 `TypedEvent`；可保留或调用 `Clone`，无需 `event_clone/event_free` |
| JAPK 注册与挂载 | `RegisterJAPK`、`RegisterLoadedJAPK`、`MountJAPK`、`GetJAPKMountCapabilities`、`GetJAPKMountRoot`、`GetJAPKMountState`、`UnmountJAPK`、`UnregisterJAPK` |
| 资源交付 | `RegisterResourceEx`、`GetResourceCapabilities`、`GetResourceDeliveryMode`、`GetResourceDeliveryInfo` |
| 错误详情 | `LastError`、`LastErrorCode`、`LastErrorMessage`；原生错误按 OS 线程保存，失败调用和读取错误应在同一个 `runtime.LockOSThread` 区域 |
| 菜单与存储 | `ClearContextMenu`、`YAMLGetStr`。Linux 的 `YAMLGetStr` 使用等价缓冲区接口，避免依赖 Windows COM 分配器 |

结构化订阅的注销返回 `RequestID`，调用者用 `GetRequestResult` 查询并用 `ReleaseRequest` 释放；不要在回调内部等待自身注销。命名事件优先用 `Off`；`OffImmediate` 无完成请求，为免迟到的原生回调误投，隔离原槽位直到进程退出。

原生接口有平台限制：原生文件交付模式仅 Windows 提供；真正的 JAPK 系统挂载仍需 WinFsp 或 FUSE3。完整原生声明见 [JadeView.h](include/JadeView.h)，版本变更见 [CHANGELOG](CHANGELOG.md)。
