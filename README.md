# Steam Buff 扩展安装器

在 Windows 上为 Steam 客户端、Google Chrome 和 Microsoft Edge 安装、更新或修复 Steam Buff。安装器从发布服务读取版本信息，下载对应的 CRX 并校验后再登记安装。

## 使用方法

运行 `steam-buff-extension-installer.exe`，选择 Steam 客户端或浏览器扩展。

- **Steam 客户端**。按向导操作。遇到重启提示时，先退出正在运行的游戏。向导会检查扩展是否加载，并在需要时提示如何开启开发者模式或启用扩展。
- **Chrome 和 Edge**。勾选需要安装的浏览器。安装器登记完成后，启动或重启对应浏览器，在 `chrome://extensions` 或 `edge://extensions` 中查看 Steam Buff。状态为「待启用」时打开扩展开关，Edge 弹出权限提示时点击「打开扩展」。

浏览器里完成操作后，可以回到安装器的结果页点「重新检查」，查看对应配置实际加载的版本及启用状态。

## 从源码构建

构建环境为 Windows x64 和 PowerShell，需安装 Go 1.25 或更高版本，以及带 npm 的 Node.js 20.19+（20.x）或 22.12+。运行安装器需要 Microsoft Edge WebView2 Runtime。

```powershell
git clone https://github.com/SuCaiJun/extension-installer.git
cd extension-installer
.\build-windows.ps1
```

默认输出为 `build\steam-buff-extension-installer.exe`。首次构建需要联网获取依赖。

## 目录结构

- [`frontend/`](frontend/) 包含向导界面和 Wails 绑定。
- [`internal/`](internal/) 包含发布清单、CRX 校验、浏览器登记和 Steam 安装流程。
- [`server/`](server/) 包含 PHP 发布接口，以及同步版本、取包和上传的脚本。

桌面安装器的 [默认发布地址](internal/release/client.go) 指向 Steam Buff 发布服务。部署自己的发布服务时，以 [本地配置示例](server/config.local.php.example) 为模板创建 `server/config.local.php`，并使用 [发布清单示例](server/data/manifest.example.json) 核对清单格式。

## 许可证

本项目采用 GNU General Public License v3.0。完整条款见 [LICENSE](LICENSE)。
