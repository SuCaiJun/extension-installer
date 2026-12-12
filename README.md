# Steam Buff 扩展安装器

在 Windows 上为 Steam 客户端、Google Chrome 和 Microsoft Edge 安装、更新或修复 [Steam Buff](https://github.com/SuCaiJun/Steam_Buff)。安装器下载扩展包（CRX），核对大小、SHA-256、签名、扩展 ID 和版本，再登记到当前 Windows 用户。能否载入由宿主决定，启用和授权由你确认。

[下载 Windows x64 版](https://github.com/SuCaiJun/extension-installer/releases) · [卸载与清理](#卸载与清理) · [Privacy policy](#privacy-policy) · [Code signing policy](#code-signing-policy)

Steam Buff Extension Installer is an open-source Windows wizard for installing and repairing Steam Buff in Steam, Chrome and Edge. It verifies the extension package and guides you through activation in the host application.

## 使用方法

在 [GitHub Releases](https://github.com/SuCaiJun/extension-installer/releases) 选择所需版本。Windows x64 用户可以直接下载 EXE，或下载包含相同 EXE、使用说明和许可证的 ZIP。运行安装器，选择 Steam 客户端或浏览器扩展。

**v1.2.2 的 EXE 未签名。** 在下载目录打开 PowerShell，用 `Get-FileHash -Algorithm SHA256 .\steam-buff-extension-installer-*.exe` 核对 EXE。下载 ZIP 时把命令末尾改为 `*.zip`。请与同一版本 `SHA256SUMS.txt` 中对应文件名的值比较，不一致时不要运行。校验和用于检查文件是否一致，不能证明发布者身份。

- **Steam 客户端**。已装扩展且能连接当前客户端时，点击「前往启用」或「确认启用状态」。在 Steam 的扩展管理页打开开关，向导会自动复核。安装、更新和修复登记需要重启 Steam，请先退出游戏。若安装中途失败并且客户端仍未启动，可以点击「恢复启动 Steam」。
- **Chrome 和 Edge**。勾选需要安装的浏览器。安装器登记完成后，启动或重启对应浏览器，在 `chrome://extensions` 或 `edge://extensions` 中查看 Steam Buff。状态为「待启用」时打开扩展开关，Edge 弹出权限提示时点击「打开扩展」。

浏览器里完成操作后，可以回到结果页点「重新检查」，查看对应配置保存的版本和启用状态。「已注册」表示登记已存在，「未载入」表示当前配置还没有该扩展。修复登记会核验包和注册信息，同版本文件是否重新解包由宿主决定。若记录已损坏，重启后仍无变化，请在扩展管理页查看修复选项。

只有需要清理当前配置的卸载记录时才会请求关闭浏览器。请先保存所有窗口的内容。正常关闭超时后，可手动退出并重试，或另行确认强制退出。安装器不会覆盖机器级登记或其他更新地址。

## 卸载与清理

1. **仅移除某个宿主中的扩展**。在对应配置的扩展管理页找到 Steam Buff，选择「移除」并确认。Chrome 使用 `chrome://extensions/`，Edge 使用 `edge://extensions/`。Steam 可在商店按住 Ctrl 并用鼠标左键点击链接，在弹窗地址栏输入 `chrome://extensions/`。如需保留扩展数据，先备份或只关闭开关。
2. **撤销安装器登记**。Steam 和 Chrome 共用一条登记，任意一方仍在用时请保留。确认相关宿主及其所有配置都已移除扩展并退出后，在注册表编辑器中先导出下表对应项。仅当 `path` 指向本安装器的 `%LOCALAPPDATA%\SteamBuff\ExtensionInstaller\packages\` 下对应的 `<版本>\extension.crx`、`version` 与目录版本相同且没有 `update_url` 时，移除这两个值。只可删除清空后的该扩展 ID 项。来源不明时保留原项，不要删除上级目录、其他扩展或机器级登记。
3. **清理本地文件**。退出安装器即可删除下载的 EXE 和 ZIP。所有相关登记都已撤销后，才可删除 `%LOCALAPPDATA%\SteamBuff\ExtensionInstaller\`，其中包含扩展包、WebView2 数据和启动诊断。无需删除浏览器配置、Steam 缓存或系统 WebView2 运行时。
4. **清理备用日志**。如果启动失败时错误窗口提示了临时目录或 `LocalLow` 下的日志，可按窗口显示的完整路径单独删除对应的 `steam-buff-installer-startup-*.log`。请勿清空这些目录。

| 宿主 | 当前用户登记项 | 包目录 |
| --- | --- | --- |
| Steam、Chrome | `HKEY_CURRENT_USER\Software\Google\Chrome\Extensions\ekaicaobihplkkhhkcpommlnijmkinjm` | `packages\chrome` |
| Edge | `HKEY_CURRENT_USER\Software\Microsoft\Edge\Extensions\pimeldjpjjcnbdkljfimlbandbahpgjn` | `packages\edge` |

## Privacy policy

**联网请求**。启动时安装器自动向 `steam-buff.sucaijun.com/extension-installer/api.php` 发送 HTTPS GET 请求，查询扩展清单（`action=manifest`）和安装器版本（`action=installer`）。刷新或安装会再次查询相关信息。下载时会访问清单中的 HTTPS 包地址（当前为 `img.sucaijun.com`）。服务端可以看到请求 IP、时间、路径、固定的 User-Agent 和所请求包的类型及版本。安装器没有离线安装模式，关闭程序可停止后续检查。

**本机操作**。安装器按需读取进程、注册表、浏览器最近使用的配置、偏好文件和本地扩展清单。重装时可能清除当前配置中 Steam Buff 的卸载记录。Steam 流程可用 `-dev -cef-enable-debugging` 启动客户端，通过本机 `127.0.0.1:8080` 查找并打开扩展管理页、确认状态。完成后可退出 Steam 并从原快捷方式正常启动。请勿向其他设备开放调试端口。

**诊断和数据**。安装器的上述请求不上传本机配置文件、浏览记录、Steam 密码或诊断日志。启动失败时可能生成 `startup-error.log` 或错误窗口所示的备用日志。点击「复制诊断信息」会将内容写入剪贴板，分享前请检查用户名和本地路径。清理方式见[卸载与清理](#卸载与清理)。

扩展启用后的数据处理见 [Steam Buff 隐私与安全](https://github.com/SuCaiJun/Steam_Buff#隐私与安全)。下载分发、运行环境和宿主服务另有各自的隐私政策，包括 [GitHub](https://docs.github.com/en/site-policy/privacy-policies/github-general-privacy-statement)、[阿里云 OSS](https://terms.aliyun.com/legal-agreement/terms/suit_bu1_ali_cloud/suit_bu1_ali_cloud201902141711_54837.html)、[Microsoft Edge 和 WebView2](https://privacy.microsoft.com/privacystatement)、[Google Chrome](https://policies.google.com/privacy) 和 [Steam](https://store.steampowered.com/privacy_agreement/)。

## Code signing policy

**签名状态以每个 Release 为准。** v1.2.2 尚未签名。我们计划申请 SignPath Foundation 的开源签名服务。仅对获批后经验证、明确标记为已签名的安装器 EXE，适用以下署名。

> Free code signing provided by [SignPath.io](https://about.signpath.io), certificate by [SignPath Foundation](https://signpath.org/).

- **Authors and reviewers** — [@sys1em](https://github.com/sys1em) 维护源码和构建脚本，审核外部贡献。
- **Approvers** — [@sys1em](https://github.com/sys1em) 核对发布标签、提交和 GitHub Actions 构建后，逐次人工批准签名。参与签名的成员须在 GitHub 和 SignPath 上启用多因素认证。
- 签名范围仅含本仓库从源码构建的安装器 EXE。扩展 CRX 保留原有签名。数据处理见 [Privacy policy](#privacy-policy)。

对于标注为已签名的版本，右键 EXE，依次查看「属性 → 数字签名 → 详细信息」。请核对签名者为 `SignPath Foundation`，且 Windows 确认签名有效。也可执行 `Get-AuthenticodeSignature .\steam-buff-extension-installer-*.exe | Format-List Status,SignerCertificate,TimeStamperCertificate`。若签名缺失、无效或发布者不符，请停止运行并核对下载来源。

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

正式发布时，先确认目标提交的构建结果，再向仓库推送与 `version.go` 完全一致的新标签。在已同步的目标提交上用 `git tag v<版本号>` 创建本地标签，核对成功后用 `git push origin refs/tags/v<版本号>` 推送。请将 `<版本号>` 替换为尚未发布的实际版本。不要复用已发布的标签。

标签构建将重新打包，复核附件校验和及远端标签指向的提交，然后创建 GitHub Release。仅发布任务通过 GitHub 自动提供的 `GITHUB_TOKEN` 获取 `contents: write` 权限，无需个人令牌。

GitHub 会先创建草稿、上传附件，再公开版本。**发布完成前请勿移动或删除标签。** 若上传中断，请先核对同名草稿和已上传的附件。流程不会覆盖已有公开版本。

GitHub Release 不会同步网站或更新服务。请先确认新版可以下载，再单独部署更新信息。

### 维护者配置云签名

仅推送新的发布标签会进入签名流程。获批后按 [SignPath 的 GitHub 集成说明](https://docs.signpath.io/trusted-build-systems/github) 关联本仓库，使用 GitHub.com 可信构建及人工审批的签名策略。将 [windows/signpath.xml](windows/signpath.xml) 导入项目的 Artifact Configuration。输入是 ZIP，根目录中只有 `steam-buff-extension-installer.exe`。配置只签署这个文件，限定产品名为 `Steam Buff 扩展安装器`，要求文件版本和产品版本都匹配工作流提交的 `version`。

在 GitHub 仓库 **Settings → Secrets and variables → Actions** 中配置以下值。令牌仅授予提交签名申请的权限，不要写入仓库。

| 位置 | 名称 | 内容 |
| --- | --- | --- |
| Secrets | `SIGNPATH_API_TOKEN` | SignPath 提交令牌 |
| Variables | `SIGNPATH_ORGANIZATION_ID` | 组织 ID |
| Variables | `SIGNPATH_PROJECT_SLUG` | 项目标识 |
| Variables | `SIGNPATH_SIGNING_POLICY` | 签名策略标识 |
| Variables | `SIGNPATH_ARTIFACT_CONFIGURATION_SLUG` | 可选，使用非默认文件配置时填写 |

全部留空时会按未签名版本发布。开始配置后，缺少任何必填项都会阻止发布。配置完成后，独立任务只提交已核对摘要的 EXE。请在 SignPath 中及时核对并批准请求。签名失败、审批超时或验签失败都会停止发布。验证通过后，工作流使用签名件重新生成 ZIP 和 SHA-256，再将这三份附件放入 Release。Actions 中 `unsigned-` 和 `signpath-input-` 开头的是未签名构建产物。

## 目录结构

- [`frontend/`](frontend/) 包含向导界面和 Wails 绑定。
- [`internal/`](internal/) 包含发布清单、CRX 校验、浏览器登记和 Steam 安装流程。
- [`server/`](server/) 包含 PHP 发布接口，以及同步版本、取包和上传的脚本。

桌面安装器的 [默认发布地址](internal/release/client.go) 指向 Steam Buff 发布服务。部署自己的发布服务时，以 [本地配置示例](server/config.local.php.example) 为模板创建 `server/config.local.php`，并使用 [发布清单示例](server/data/manifest.example.json) 核对清单格式。

## 许可证

本项目采用 GNU General Public License v3.0。完整条款见 [LICENSE](LICENSE)。
