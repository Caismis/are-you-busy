# Windows 设置窗口可访问性验收

自动化入口（在仓库根目录）：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts\windows-accessibility-audit.ps1
```

脚本会启动真实的 `agw-agent.exe` 和 MyGo 设置窗口，临时移走再恢复用户的 `config.json`，并输出每项 `PASS/FAIL`。

## 已自动化的验收

`windows-accessibility-audit.ps1` 自动验证：

1. **UIA 语义树**：17 个交互控件都存在，并且有能说明用途的 UI Automation `Name` 和正确 `ControlType`：语言、测试连接、保存、网关地址、访问凭证、显示凭证、设备标识、四个滑杆、日志级别、恢复默认设置。
2. **键盘可达性**：这些控件的 `IsKeyboardFocusable` 都为 true。
3. **Tab 顺序**：真实发送 Tab，确认焦点按视觉顺序循环：语言 → 测试连接 → 保存 → 网关地址 → 访问凭证 → 显示凭证 → 设备标识 → 活动时 → 空闲时 → 离开后 → 通知拉取间隔 → 日志级别 → 恢复默认设置。单选/分段组遵循平台惯例：只有当前选中项是 Tab stop，组内用方向键移动。
4. **单选组方向键**：真实发送 Right/Left，确认语言能从中文切到 English 并切回中文。
5. **焦点环（浅色/深色）**：脚本分别切换应用浅色/深色主题，对按钮、输入框、滑杆、单选控件截取聚焦前后边框像素，要求聚焦后新增强调色边框像素。这不是人工看截图，而是像素级负例/正例断言； PNG 证据会写到脚本输出的临时目录。

## AutomationId 限制

当前所有控件的 UIA `Name`/`ControlType` 都可读，但 `AutomationId` 为空。根因在 MyGo v1.0.0-beta.6：它的 `platform.AccessNode` 只有 `ID`（内部数值）、`Role`、`Label` 等字段，没有面向 UIA 的 AutomationId 字符串字段，Windows UIA provider 也没有实现 `AutomationIdProperty`（30011）。这不是应用层少写 `.Label` 能修的问题；要稳定暴露 AutomationId 需要 MyGo 上游新增对应 API/provider 属性。

屏幕阅读器的主要语义入口是 `Name`、`ControlType`、状态和 pattern；因此本仓库的自动化验收把「每个控件有可理解 Name 和正确 ControlType」作为必须通过的应用层契约，把 AutomationId 记录为框架限制，而不是伪造一个不稳定的 ID。

## 不能可靠自动化的人工验收

### 1. 100% / 125% / 150% / 200% DPI 中文字形

步骤：

1. Windows 设置 → 系统 → 显示 → 缩放，分别设为 100%、125%、150%、200%。
2. 如果 Windows 提示注销，注销并重新登录；不要跳过这一步。
3. 启动 `agw-agent.exe -show-settings`。
4. 检查中文标题、分组说明、输入框 placeholder、滑杆读数和按钮文字：笔画应清楚，不应发虚、重叠、截断；窗口内容应能滚动，控件不应互相覆盖。
5. 深色和浅色至少各抽查一档 DPI。

为什么不能自动化：系统缩放是整机/会话级设置，部分应用需要注销重登才完全生效；没有受支持的 per-process 设置能等价复现每一档系统 DPI。UIA 只暴露语义树，不暴露字体光栅化质量；「清晰不糊」是像素渲染和字体 hinting 结果，不能用 UIA 属性判断。强行自动切缩放会干扰同一台机器上的其他窗口和测试。

### 2. Narrator/NVDA 实际朗读

步骤：

1. 打开 Narrator（Ctrl+Win+Enter）或 NVDA。
2. 用 Tab 遍历设置窗口。
3. 每个控件应读出用途，例如「网关地址 编辑」「活动时 滑杆」「测试连接 按钮」，而不是只读「按钮」「编辑」或无名称。
4. 在语言单选组上用方向键切换，确认能读出 English/中文选项。

为什么不能自动化：UIA 可以断言屏幕阅读器消费的属性和 pattern，但不能可靠断言真实语音链路的朗读文本、语速、发音和中文语音包是否安装；这些依赖具体屏幕阅读器和系统语音配置。

### 3. 焦点环最终人眼抽查

自动化已经验证焦点环像素存在；仍建议人工抽查一次 150% DPI 下的深色主题，因为「是否足够显眼」还受显示器、缩放插值和对比度感知影响。自动像素断言回答「有没有画出来」，不能完整回答「人是否觉得清楚」。
