# Steam Buff 扩展安装器

在 Windows 上为 Steam 客户端、Google Chrome 和 Microsoft Edge 安装、更新或修复 Steam Buff。安装器从发布服务读取版本信息，下载对应的 CRX 并校验后再登记安装。

## 使用方法

在 [GitHub Releases](https://github.com/SuCaiJun/extension-installer/releases) 选择所需版本。Windows x64 用户可以直接下载 EXE，或下载包含相同 EXE、使用说明和许可证的 ZIP。运行安装器，选择 Steam 客户端或浏览器扩展。

当前安装器未进行代码签名。在下载目录打开 PowerShell，执行 `Get-FileHash -Algorithm SHA256 .\steam-buff-extension-installer-*.exe, .\steam-buff-extension-installer-*.zip`，与同一版本 `SHA256SUMS.txt` 中对应文件名的值核对。校验和用于检查文件是否一致，不能证明发布者身份。

- **Steam 客户端**。已装扩展且能连接当前客户端时，点击「前往启用」或「确认启用状态」。在 Steam 的扩展管理页打开开关，向导会自动复核。安装、更新和修复登记需要重启 Steam，请先退出游戏。若安装中途失败并且客户端仍未启动，可以点击「恢复启动 Steam」。
- **Chrome 和 Edge**。勾选需要安装的浏览器。安装器登记完成后，启动或重启对应浏览器，在 `chrome://extensions` 或 `edge://extensions` 中查看 Steam Buff。状态为「待启用」时打开扩展开关，Edge 弹出权限提示时点击「打开扩展」。

浏览器里完成操作后，可以回到结果页点「重新检查」，查看对应配置保存的版本和启用状态。「已注册」表示登记已存在，「未载入」表示当前配置还没有该扩展。修复登记会核验包和注册信息，同版本文件是否重新解包由宿主决定。若记录已损坏，重启后仍无变化，请在扩展管理页查看修复选项。

只有需要清理当前配置的卸载记录时才会请求关闭浏览器。请先保存所有窗口的内容。正常关闭超时后，可手动退出并重试，或另行确认强制退出。安装器不会覆盖机器级登记或其他更新地址。

## 从源码构建

构建环境为 Windows x64 和 PowerShell，需安装 Go 1.25 或更高版本，以及带 npm 的 Node.js 20.19+（20.x）或 22.12+。运行安装器需要 Microsoft Edge WebView2 Runtime。

```powershell
git clone https://github.com/SuCaiJun/extension-installer.git
cd extension-installer
.\build-windows.ps1
.\build-windows.ps1 -VerifyOnly
.\package-windows.ps1
```

默认输出为 `build\steam-buff-extension-installer.exe` 和旁边的 `.exe.build.json` 构建回执。首次构建需要联网获取依赖。调整安装器版本只改 `version.go`。脚本重新生成 Wails 绑定、前端和 Windows 资源，验证 EXE 后同步本地 `server/data/installer.json`。`-VerifyOnly` 检查源码、EXE 和前端资源是否匹配。若指定了 `-OutputPath`，验证时也要指定相同路径。

`package-windows.ps1` 对默认输出再次执行 `-VerifyOnly`，在 `build\releases\v<版本号>\` 中生成带版本的 EXE、ZIP 和 `SHA256SUMS.txt`。例如 `.\package-windows.ps1 -ReleaseTag v1.2.2` 可以预检标签是否与构建版本一致。此命令只在本地打包。

## 云编译和发布

[Windows EXE 工作流](.github/workflows/build-windows.yml) 使用 GitHub 托管的 Windows x64、Go 1.27.x 和 Node.js 22.x。推送 `main` 后会自动构建。也可以打开 [Actions → Windows EXE](https://github.com/SuCaiJun/extension-installer/actions/workflows/build-windows.yml)，点击 **Run workflow**。成功后从该次运行的 **Artifacts** 下载附件。以上两种操作均不创建 Release。

正式发布时，先确认目标提交的构建结果，再向仓库推送与 `version.go` 完全一致的新标签。例如在已同步的 1.2.2 提交上执行以下命令会公开发布该版本。

```powershell
git tag v1.2.2
git push origin refs/tags/v1.2.2
```

标签构建将重新打包，复核附件校验和及远端标签指向的提交，然后创建 GitHub Release。仅发布任务通过 GitHub 自动提供的 `GITHUB_TOKEN` 获取 `contents: write` 权限，无需个人令牌。

GitHub 会先创建草稿、上传附件，再公开版本。**发布完成前请勿移动或删除标签。** 若上传中断，请先核对同名草稿和已上传的附件。流程不会覆盖已有公开版本。

GitHub Release 不会同步网站或更新服务。请先确认新版可以下载，再单独部署更新信息。

## 目录结构

- [`frontend/`](frontend/) 包含向导界面和 Wails 绑定。
- [`internal/`](internal/) 包含发布清单、CRX 校验、浏览器登记和 Steam 安装流程。
- [`server/`](server/) 包含 PHP 发布接口，以及同步版本、取包和上传的脚本。

桌面安装器的 [默认发布地址](internal/release/client.go) 指向 Steam Buff 发布服务。部署自己的发布服务时，以 [本地配置示例](server/config.local.php.example) 为模板创建 `server/config.local.php`，并使用 [发布清单示例](server/data/manifest.example.json) 核对清单格式。

## 许可证

本项目采用 GNU General Public License v3.0。完整条款见 [LICENSE](LICENSE)。
