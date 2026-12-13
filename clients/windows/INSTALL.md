# Windows 安装、升级与卸载说明

这份说明写给普通使用者：按步骤复制粘贴即可完成，不需要安装额外工具。中文在前，English instructions follow below.

## 中文说明

### 1. 解压到哪里

1. 在下载的 zip 文件上右键，选择「全部解压缩」。
2. 建议解压到「文档」或桌面下的一个普通文件夹，例如 `文档\attention-gateway`。
3. 不需要解压到 `C:\Program Files`，也不需要管理员权限。程序会安装在当前用户自己的目录里。

zip 里有两个程序文件：

- `agw-agent-windows-amd64.exe`：绝大多数 Intel/AMD 电脑用这个；
- `agw-agent-windows-arm64.exe`：Windows on ARM 设备用这个。

不确定选哪个也没关系：直接使用 `install.ps1`，它会自动选择。

### 2. SmartScreen 警告怎么处理

这个发布包**没有做代码签名**，所以 Windows 可能显示「Windows 已保护你的电脑」或提示发布者未知。这是未签名软件的正常警告，不代表你的网关地址或凭证填错了。

只在确认 zip 来源可信时继续：

1. 在 SmartScreen 窗口点「更多信息」；
2. 点「仍要运行」。

如果公司或学校的电脑策略禁止运行未签名程序，请不要绕过管理策略；联系提供这个 zip 的人或设备管理员。

### 3. 安装

1. 打开解压后的文件夹。
2. 在文件夹上方的地址栏输入 `powershell`，按 Enter。
3. 在打开的窗口里粘贴下面这行，然后按 Enter：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\install.ps1
```

如果你希望登录 Windows 后自动运行，改用这行：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\install.ps1 -Startup
```

安装不需要管理员权限。它会把合适的程序复制到：

```text
%APPDATA%\attention-gateway\bin
```

如果旧版本正在运行，安装脚本会先停止旧版本再覆盖程序文件；你的设置不会被删除。

### 4. 第一次配置

1. 按 `Win + R`。
2. 粘贴下面这行，按 Enter：

```text
%APPDATA%\attention-gateway\bin\agw-agent.exe -show-settings
```

3. 设置窗口打开后，**先看最上面的状态卡片**。它会直接说明当前状态和下一步。
4. 在「必填：连接」里最少确认这几项：
   - **网关地址**：向部署网关的人索取，例如 `http://服务器地址:8787`；
   - **访问凭证**：向部署网关的人索取；
   - **设备标识**：通常已经自动填好，不用改。
5. 点「保存」。如果不确定地址和凭证是否正确，可以先点「测试」。
6. 「可选：采集节奏」都有默认值，第一次使用不用改。
7. 关闭设置窗口不会退出程序；程序会继续留在右下角托盘里运行。

如果状态卡片说「连不上网关」，它下面的「下一步」会告诉你是先检查**访问凭证**，还是先检查**网关地址/网络**。按提示改对应那一项即可。

### 5. 开机自动启动

安装时使用了 `-Startup`，登录 Windows 后程序会自动启动。这个设置只对当前 Windows 用户生效，不需要管理员权限。

想关闭自动启动，优先尝试：

1. 打开 Windows「设置」；
2. 进入「应用」→「启动」；
3. 找到 `AttentionGatewayAgent` 并关闭。

如果你的 Windows 版本没有在列表里显示它，可以在 PowerShell 里运行：

```powershell
powershell -NoProfile -Command "Remove-ItemProperty -Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run' -Name 'AttentionGatewayAgent' -ErrorAction SilentlyContinue"
```

### 6. 升级并保留设置

1. 解压新版 zip 到一个新文件夹。
2. 按第 3 节再运行一次 `install.ps1`。原来的开机自启设置会保留；也可以加上 `-Startup` 再确认一次。
3. 安装脚本会覆盖旧程序，但**不会删除**配置文件、待发数据或开机自启设置。
4. 升级后按 `Win + R`，运行：

```text
%APPDATA%\attention-gateway\bin\agw-agent.exe -show-settings
```

看到最上面的状态卡片恢复正常后，就可以关闭窗口。

### 7. 完全卸载

完全卸载会停止程序、删除开机自启、删除程序文件、配置文件、本地待发数据和通知投递记录。

1. 按 `Win + R`，输入下面这行打开安装目录：

```text
%APPDATA%\attention-gateway\bin
```

2. 在文件夹地址栏输入 `powershell`，按 Enter。
3. 粘贴下面这行，按 Enter：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\uninstall.ps1 -RemoveData
```

4. 删除当初解压 zip 的文件夹；zip 文件本身也可以删除。

如果你只是想暂时移除程序、以后重装时保留设置，改为运行：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\uninstall.ps1
```

托盘残留说明：正常退出（托盘菜单「退出」、卸载、升级）会先隐藏托盘图标再结束进程，图标会立即消失。唯一的例外是进程被强制结束的情况——例如在任务管理器里「结束任务」、断电或程序崩溃——这时程序没有机会执行清理，Windows 会留下一个失效图标。这是 Windows 平台的限制，任何程序都无法避免；把鼠标移到图标上，或注销再登录，它就会消失。失效图标可能藏在托盘面板的展开区（点任务栏右下角的小箭头才能看到）。这不是后台程序残留。

其他说明：

- 卸载脚本只删除程序默认使用的 `%APPDATA%\attention-gateway` 和 `%LOCALAPPDATA%\attention-gateway` 文件夹。
- 如果你曾经手动把日志写到其他位置，卸载后请手动删除那个日志文件。
- 卸载不会影响网关服务器，也不会删除服务器上已经收到的历史信号。

## English instructions

These instructions are for end users. You do not need extra tools; the steps below can be copied and pasted.

### 1. Extract the zip

Right-click the zip, choose **Extract All**, and extract it to a normal folder such as `Documents\attention-gateway`. Do not use `C:\Program Files`; administrator rights are not needed.

The zip contains `agw-agent-windows-amd64.exe` for most Intel/AMD PCs and `agw-agent-windows-arm64.exe` for Windows on ARM. If unsure, use `install.ps1`; it chooses automatically.

### 2. SmartScreen warning

This release is **not code-signed**. Windows may therefore show an unknown-publisher or SmartScreen warning. That is expected for an unsigned release and is not a configuration problem.

Only continue if you trust the source of the zip: choose **More info**, then **Run anyway**. If a managed work or school device blocks unsigned programs, do not bypass the policy; ask the device administrator or the person who supplied the zip.

### 3. Install

Open the extracted folder, type `powershell` in the folder address bar, press Enter, then run:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\install.ps1
```

To start automatically when you sign in, use:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\install.ps1 -Startup
```

No administrator rights are needed. The program is copied to `%APPDATA%\attention-gateway\bin`. If an old copy is running, the installer stops it before replacing the program; your settings are kept.

### 4. First setup

Press `Win + R`, paste this, and press Enter:

```text
%APPDATA%\attention-gateway\bin\agw-agent.exe -show-settings
```

Look at the status card at the top first. In **Required: connection**, confirm the gateway URL, enter the access token supplied by the gateway operator, and normally keep the pre-filled device ID. Click **Save**. **Test** is optional. The cadence settings below are optional and already have safe defaults.

Closing the window does not quit the agent; it keeps running in the notification area. If the status says the gateway is unreachable, the **Next** line tells you whether to check the access token first or the gateway URL/network first.

### 5. Sign-in startup

If you installed with `-Startup`, the agent starts when this Windows user signs in. To turn that off, try Windows **Settings → Apps → Startup** and disable `AttentionGatewayAgent`. If it is not listed, run:

```powershell
powershell -NoProfile -Command "Remove-ItemProperty -Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run' -Name 'AttentionGatewayAgent' -ErrorAction SilentlyContinue"
```

### 6. Upgrade while keeping settings

Extract the new zip and run `install.ps1` again. The installer replaces the program but keeps your configuration, queued data, and startup setting; adding `-Startup` is harmless confirmation. Afterwards press `Win + R` and run `%APPDATA%\attention-gateway\bin\agw-agent.exe -show-settings` to confirm the status is normal.

### 7. Complete uninstall

A complete uninstall stops the agent and removes the startup entry, program files, configuration, locally queued data, and notification delivery records.

1. Press `Win + R` and open `%APPDATA%\attention-gateway\bin`.
2. Type `powershell` in the folder address bar and press Enter.
3. Run:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\uninstall.ps1 -RemoveData
```

4. Delete the folder where you extracted the zip, and delete the zip itself if you no longer need it.

To remove only the program while keeping settings for a future reinstall, omit `-RemoveData`.

On a normal exit (tray menu "Quit", uninstall, or upgrade) the program hides its tray icon before the process ends, so the icon disappears immediately. The only exception is a force kill — ending the task in Task Manager, a power loss, or a crash — where the program has no chance to clean up and Windows keeps a dead icon. This is a Windows platform limitation that no application can avoid; hover over the icon, or sign out and back in, and it disappears. The dead icon may be hidden in the overflow panel (click the small arrow in the bottom-right of the taskbar to see it). It does not mean the program is still running.

The uninstaller removes only the default `%APPDATA%\attention-gateway` and `%LOCALAPPDATA%\attention-gateway` folders. If you chose a custom log location yourself, delete that file manually. It does not change the gateway server or delete history already received by the server.
