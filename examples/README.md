# JadeViewGo 基础示例

此目录是独立的 Go 模块，面向 v3.3.2。源码检出通过 `replace => ..` 使用同一次检出的 SDK，检出对应标签即可使用该版本 SDK。示例源码和资源不会随 SDK 模块下载。

`basic/` 使用内置网页演示窗口、IPC、异步对话框、通知、YAML、剪贴板和托盘菜单。默认使用进程内回环服务，不需要签名 JAPK 即可启动。

## 下载 v3 Playground

发行版附件是完整的 [JadeView v3 Playground](https://github.com/tuyangJs/jadeview-playground)，不是本目录的基础示例。到 [GitHub Releases](https://github.com/luoxueyousheng/JadeViewGo/releases) 下载对应平台的 `jadeview-playground-go-*` 并解压。Windows 运行 `playground-go.exe`；Linux 运行 `./playground-go`，保留同目录的 `libJadeView.so`。两个平台都需要保留包内的 `web/` 和 `assets/`。

发布 GitHub Release 后，Actions 会用该标签的 SDK 和锁定的 Playground 源码构建并上传。JadeView 3.3 及以上使用基于 Web SDK 的新版 Playground；旧标签仍用旧前端。补传已有发行版时，从 `main` 手动运行：

```sh
gh workflow run release-examples.yml --ref main -f tag=v3.3.0
```

## 从源码构建本目录的基础示例

以下命令均在 **JadeViewGo 仓库根目录** 执行。

## Windows

目标机需要 WebView2 Runtime。对应架构的原生 DLL 由 SDK 内嵌。

```powershell
go -C examples run ./basic
go -C examples build -trimpath -ldflags '-s -w -H=windowsgui' -o ./jadeview-example.exe ./basic
.\examples\jadeview-example.exe
```

去掉 `-H=windowsgui` 可以查看运行日志。

## Linux amd64 / arm64

Go 1.23+ 即可无 cgo 构建。运行时需要配套 JadeView SO、GTK 3、WebKitGTK 4.1 和 GIO TLS 后端。

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go -C examples build -trimpath -ldflags '-s -w' -o ./demo ./basic
JADEVIEW_LIBRARY=./lib/linux_amd64/libJadeView.so ./examples/demo
```

arm64 构建时设 `GOARCH=arm64`，运行时改用 `./lib/linux_arm64/libJadeView.so`。

如果在 amd64 上使用旧 cgo 后端，在有 C 工具链和链接依赖的环境下执行 `CGO_ENABLED=1 go -C examples build -tags jadeview_cgo -o ./demo ./basic`。分发时也可以把 `libJadeView.so` 放到可执行文件同目录。

## 综合 Playground

完整交互示例和前端放在独立的 [JadeView Playground 仓库](https://github.com/luoxueyousheng/jadeview-playground)，不属于此基础示例模块。
