# Android 客户端可访问性验收

自动化入口（在仓库根目录，先构建 debug APK）：

```bash
(cd clients/android && ./gradlew assembleDebug)
./scripts/android-accessibility-audit.sh
```

脚本面向 stock Android emulator（默认 `emulator-5554`，多设备时用 `--serial` 指定），不会清空应用数据；它只安装/启动 debug APK、临时调整字体缩放和深浅色模式，并在退出时恢复原值。每项输出 `PASS/FAIL`，机器可读结果与截图写入 `artifacts/android-accessibility/`。 脚本不强制依赖第三方 Python 包；如果环境里有 Pillow，只把它作为截图解码加速器，缺失时自动退回标准库 PNG 解码。

## 已自动化的验收

`android-accessibility-audit.sh` 自动验证：

1. **可访问名称**：主界面、连接对话框、保活详情页里的 Button/Switch/EditText/可点击控件都必须有稳定文本或显式 `contentDescription`。EditText 不能只依赖 hint，因为部分 Android/TalkBack 组合不会稳定朗读 hint。
2. **状态变化播报接线**：源码级断言主状态结论行使用 `ACCESSIBILITY_LIVE_REGION_POLITE`，采集开关有显式标签。只给结论行设 live region，避免队列细节变化反复播报。
3. **触控目标**：滚动遍历主界面与保活页，按设备 density 把 uiautomator 边界换算成 dp；完全可见的 Button/Switch/EditText 必须至少 `48dp × 48dp`。同一控件在滚动中会被多次看到，脚本取最大边界，避免把 viewport 边缘的系统裁剪误当成真实尺寸。
4. **200% 字体**：临时设置 `font_scale=2.0`，确认「采集 / 连接 / 保活 / 诊断」四组标题仍能滚动到达，并逐屏检查 7 个滚动位置的可见叶子文本，任何超过 20% 面积的矩形重叠都会失败；截图证据保存为 `accessibility-font-200.png`。
5. **WCAG AA 对比度**：静态解析 `values/colors.xml` 与 `values-night/colors.xml`，按 DesignSystem 的真实用法计算正文、次文本、强调色、状态色在卡片/页面/控件/状态条背景上的对比度，全部必须 `>= 4.5:1`；主按钮文字与强调色也必须 `>= 4.5:1`。
6. **深色模式真实渲染**：分别强制 `cmd uimode night no/yes`，截取 `accessibility-light.png` 与 `accessibility-dark.png`，断言应用内容区平均亮度在浅色下足够亮、深色下足够暗。这个检查防止「资源文件存在但界面实际没切换」。
7. **朗读顺序的结构性前提**：TalkBack 滑动遍历按 accessibility tree 文档顺序进行，uiautomator dump 暴露同一棵树的顺序。脚本断言状态结论内容在最前，随后「采集 < 连接 < 保活 < 诊断」分组标题按滚动中首次出现的位置严格有序。这验证的是顺序正确的结构性前提，不是真实语音。

## 自动检查覆盖不到的语义

自动化使用的是 uiautomator 暴露的 accessibility tree。它能回答「有没有名字、边界多大、有没有重叠」，不能完整回答「TalkBack 用户听起来是否自然」。以下项目必须人工验收。

### 1. TalkBack 实际语音、手势与播报

> 朗读顺序的结构性前提（accessibility tree 文档顺序）已自动化断言，见上；本节剩下的只有机器听不到的语音链路本身。

步骤：

1. 在设备上启用 TalkBack（设置 → 无障碍 → TalkBack）。
2. 打开主界面，用滑动手势按顺序浏览：状态结论、采集开关、连接、保活、诊断。
3. 每个控件应读出用途和状态，例如「采集活动，开关，关闭」「修改，按钮」「网关地址，编辑框」，而不是只读「按钮」「编辑框」或无名称。
4. 打开采集开关，确认「采集运行中 / 已停止」的状态结论会被自动播报；连续细节（待传条数、最近上报）不应造成高频打断。
5. 打开连接对话框，确认两个输入框在为空和已填时都能读出用途；「显示/隐藏凭证」按钮状态变化应能理解。
6. 进入保活详情页，确认每项能读出「正常 / 需要处理」，而不是只依赖绿色/橙色。

为什么不能自动化：TalkBack 的具体朗读文本、停顿、发音和手势模型取决于系统 TalkBack 版本、中文语音包和厂商 ROM。uiautomator 没有「实际听到了什么」的接口；adb 坐标点击也不是无障碍用户操作路径。

### 2. 字体缩放后的最终人眼抽查

脚本已经断言 200% 字体下分组可达且叶子文本不重叠。仍建议人工查看 `accessibility-font-200.png` 或在设备上滚动一遍，重点看：

- 长英文说明是否按词换行，而不是被横向裁掉；
- 右侧按钮移到下一行后是否仍有足够间距；
- 对话框中的两个输入框和「显示凭证」按钮是否完整可见；
- 状态条固定时是否遮挡第一组内容。

为什么不能自动化：Android accessibility tree 的边界能发现明显重叠，但不能可靠表达「文字虽然没重叠却难读」「换行位置别扭」「视觉上太挤」。这些属于最终视觉质量判断。

### 3. 厂商系统设置页

保活页会跳转到系统的通知、使用情况访问、电池优化和厂商自启动页面。那些页面归 ROM 所有，不是本应用 UI；本仓库只能保证入口按钮和说明可达，不能对小米/华为/OPPO/vivo 系统设置页的 TalkBack、字体或对比度做质量承诺。

为什么列为人工/外部项：stock emulator 没有这些厂商页面，adb 也不能稳定遍历所有 ROM 的设置树。真机验收时按 `KEEP_ALIVE.md` 路径逐项打开，同时确认系统页面本身可以被 TalkBack 操作。

### 4. 键盘/方向键导航

Android 手机主要输入是触摸和 TalkBack 手势；TV/Chromebook/外接键盘场景下的方向键导航目前不是产品承诺。脚本不把它作为 PASS/FAIL 门槛。若以后要支持桌面形态，需要单独审计 focus order、focus highlight 和对话框焦点圈闭。

## 当前自动化判断的边界

- 「每个控件有可访问名称」是语义前提，不等价于 TalkBack 朗读体验已完成。
- 「48dp」按 fully visible control 的最大边界计算，避免误报系统裁剪；如果某个控件只在极端滚动位置出现，仍应以人工抽查为补充。
- 对比度检查按 DesignSystem 的真实用途配对，不假设所有颜色会出现在所有背景上；新增颜色或新增用途时应同步扩展 `scripts/android_accessibility_audit.py`。

全部平台的人工/真机项（含本文件这些）的权威汇总与最后验证记录在 [`docs/MANUAL_VERIFICATION.md`](../../docs/MANUAL_VERIFICATION.md)。
