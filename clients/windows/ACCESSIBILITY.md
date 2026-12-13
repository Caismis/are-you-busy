# Windows 设置窗口可访问性验收

自动化入口（在仓库根目录）：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts\windows-accessibility-audit.ps1
```

脚本会启动真实的 `agw-agent.exe` 和 MyGo 设置窗口，临时移走再恢复用户的 `config.json`，并输出每项 `PASS/FAIL`。

托盘状态摘要另有真机脚本：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts\windows-tray-status-audit.ps1
```

它启动真实 server 和真实 `agw-agent.exe`，读取 Explorer 通知区 toolbar 的真实 tooltip，并验证未配置、首次上报成功、断网、恢复后的状态迁移。

托盘图标生命周期另有真机脚本：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts\windows-tray-lifecycle.ps1
```

它验证 GUI 模式下只有一个托盘图标（通知气泡挂在同一个图标上，不再有第二个静态图标）、`-quit` 正常退出后图标被完全移除、`-no-gui` 后备路径的图标同样能清理、以及 `uninstall.ps1` 卸载后无残留图标。该脚本需要交互式桌面会话，原因见脚本头部注释。

## 已自动化的验收

`windows-accessibility-audit.ps1` 自动验证：

1. **UIA 语义树**：17 个交互控件都存在，并且有能说明用途的 UI Automation `Name` 和正确 `ControlType`：语言、测试连接、保存、网关地址、访问凭证、显示凭证、设备标识、四个滑杆、日志级别、恢复默认设置。
2. **键盘可达性**：这些控件的 `IsKeyboardFocusable` 都为 true。
3. **Tab 顺序**：真实发送 Tab，确认焦点按视觉顺序循环：语言 → 测试连接 → 保存 → 网关地址 → 访问凭证 → 显示凭证 → 设备标识 → 活动时 → 空闲时 → 离开后 → 通知拉取间隔 → 日志级别 → 恢复默认设置。单选/分段组遵循平台惯例：只有当前选中项是 Tab stop，组内用方向键移动。
4. **单选组方向键**：真实发送 Right/Left，确认语言能从中文切到 English 并切回中文。
5. **焦点环（浅色/深色）**：脚本分别切换应用浅色/深色主题，对按钮、输入框、滑杆、单选控件截取聚焦前后边框像素，要求聚焦后新增强调色边框像素。这不是人工看截图，而是像素级负例/正例断言； PNG 证据会写到脚本输出的临时目录。

## 托盘状态如何被读屏读到

托盘图标的可读状态不依赖颜色。应用为每种状态使用不同形状，并把同一状态明确写进 tooltip 第一行：

- 方框：未配置
- 三角：配置了但连不上网关
- 菱形：已连接但最近没有上报
- 实心圆：已连接且上报正常
- 圆环：已配置，等待首次通信结果

完整 tooltip 包含状态、最近一次成功上报时间、本地缓存待发条数；新 server 返回 presence 贡献时还会有一行紧凑权重。示例：`注意力网关: 已连接，上报正常 / 最近上报: 8 秒前 / 权重：100% / 本地缓存 0 条`（实际 tooltip 用换行分隔；旧 server 不提供贡献时不会有权重行，而不会误写成未参与）。

GUI 模式下整个应用只有一个托盘图标：MyGo 的状态图标同时承载通知气泡（Windows Win32 气泡必须挂在某个图标上，挂在应用自己的状态图标上就不会多出第二个）。只有 `-no-gui` 或事件循环不可用时的后备通知器才会使用独立的静态图标——那种模式下没有 MyGo 托盘，它是唯一的图标。对屏幕阅读器用户这意味着通知区里不会出现两个难以区分的「注意力网关」条目。

Windows 通知区本身不是普通应用窗口控件树；Explorer 把通知图标放在 `ToolbarWindow32` 里，tooltip 是这个 toolbar item 的文本/名称来源，也是 Narrator/NVDA 读通知区图标时使用的主要文本。因此应用层必须保证 tooltip 永远包含明确文字状态，而不是只写应用名。`windows-tray-status-audit.ps1` 用 Win32 toolbar 消息读取真实 tooltip，覆盖这条链路中应用能控制的部分。

限制：UIA 树通常不把通知区 toolbar 里的每个图标暴露成独立子元素，所以不能用普通 UIA child 查询替代验证；脚本必须读 Explorer toolbar。脚本也不能证明真实语音一定朗读——发音、中文语音包和屏幕阅读器焦点遍历仍属于下面的 Narrator/NVDA 人工验收。

## AutomationId 限制

当前所有控件的 UIA `Name`/`ControlType` 都可读，但 `AutomationId` 为空。根因在 MyGo v1.0.0-beta.6：它的 `platform.AccessNode` 只有 `ID`（内部数值）、`Role`、`Label` 等字段，没有面向 UIA 的 AutomationId 字符串字段，Windows UIA provider 也没有实现 `AutomationIdProperty`（30011）。这不是应用层少写 `.Label` 能修的问题；要稳定暴露 AutomationId 需要 MyGo 上游新增对应 API/provider 属性。

屏幕阅读器的主要语义入口是 `Name`、`ControlType`、状态和 pattern；因此本仓库的自动化验收把「每个控件有可理解 Name 和正确 ControlType」作为必须通过的应用层契约，把 AutomationId 记录为框架限制，而不是伪造一个不稳定的 ID。

## 不能可靠自动化的人工验收

### 1. Narrator/NVDA 遍历通知区

步骤：

1. 启动真实 server 和 Windows agent，让托盘处于「已连接，上报正常」。
2. 打开 Narrator（Ctrl+Win+Enter）或 NVDA。
3. 用屏幕阅读器遍历通知区/溢出面板，焦点落到 attention-gateway 图标。
4. 应读出完整 tooltip 或至少读出第一行明确状态，例如「注意力网关：已连接，上报正常」，而不是只读「按钮」或只读应用名。
5. 停掉 server，等 tooltip 变为「连不上网关」后重新遍历；再恢复 server，确认读出的状态会更新。

为什么不能自动化：`windows-tray-status-audit.ps1` 已验证 Explorer toolbar 里的真实 tooltip 文本和状态迁移，但自动化不能可靠断言 Narrator/NVDA 实际朗读文本、发音、中文语音包和焦点遍历路径。

### 2. 100% / 125% / 150% / 200% DPI 中文字形

步骤：

1. Windows 设置 → 系统 → 显示 → 缩放，分别设为 100%、125%、150%、200%。
2. 如果 Windows 提示注销，注销并重新登录；不要跳过这一步。
3. 启动 `agw-agent.exe -show-settings`。
4. 检查中文标题、分组说明、输入框 placeholder、滑杆读数和按钮文字：笔画应清楚，不应发虚、重叠、截断；窗口内容应能滚动，控件不应互相覆盖。
5. 深色和浅色至少各抽查一档 DPI。

为什么不能自动化：系统缩放是整机/会话级设置，部分应用需要注销重登才完全生效；没有受支持的 per-process 设置能等价复现每一档系统 DPI。UIA 只暴露语义树，不暴露字体光栅化质量；「清晰不糊」是像素渲染和字体 hinting 结果，不能用 UIA 属性判断。强行自动切缩放会干扰同一台机器上的其他窗口和测试。

### 3. Narrator/NVDA 实际朗读设置窗口

步骤：

1. 打开 Narrator（Ctrl+Win+Enter）或 NVDA。
2. 用 Tab 遍历设置窗口。
3. 每个控件应读出用途，例如「网关地址 编辑」「活动时 滑杆」「测试连接 按钮」，而不是只读「按钮」「编辑」或无名称。
4. 在语言单选组上用方向键切换，确认能读出 English/中文选项。

为什么不能自动化：UIA 可以断言屏幕阅读器消费的属性和 pattern，但不能可靠断言真实语音链路的朗读文本、语速、发音和中文语音包是否安装；这些依赖具体屏幕阅读器和系统语音配置。

### 4. 焦点环最终人眼抽查

自动化已经验证焦点环像素存在；仍建议人工抽查一次 150% DPI 下的深色主题，因为「是否足够显眼」还受显示器、缩放插值和对比度感知影响。自动像素断言回答「有没有画出来」，不能完整回答「人是否觉得清楚」。

全部平台的人工/真机项（含本文件这些）的权威汇总与最后验证记录在 [`docs/MANUAL_VERIFICATION.md`](../../docs/MANUAL_VERIFICATION.md)。
