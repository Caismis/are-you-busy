package com.attentiongateway.android.keepalive

/**
 * 一个可以尝试打开的厂商设置页。
 *
 * 用「包名 / 类名」这种纯字符串表示，而不是 android.content.ComponentName，
 * 这样这个文件完全不依赖 Android，能被 JVM 单测覆盖（见 OemGuideTest）。
 */
data class ComponentSpec(val packageName: String, val className: String)

/**
 * 一个厂商的保活指引。
 *
 * @param autostartComponents 按优先级排列的「自启动管理」页面，逐个尝试，打不开就退回文字步骤
 * @param steps 纯文字步骤：**永远要展示**，因为：
 *              - 厂商页面随时可能改名，硬编码的 ComponentName 也会失效；
 *              - 部分 ROM 把入口藏得很深，意图直接跳不过去。
 * @param notes 该厂商特有的坑
 */
data class OemProfile(
    val key: String,
    val displayName: String,
    val autostartComponents: List<ComponentSpec>,
    val steps: List<String>,
    val notes: List<String> = emptyList(),
)

/**
 * 国产 ROM 保活指引表。
 *
 * 覆盖用户点名的四家（小米/华为/OPPO/vivo），额外补三星和通用兜底。
 * ComponentName 是「尽力而为」：系统升级会让它失效，所以 UI 上永远显示文字步骤，
 * 并且提供「应用详情页」作为最后的兜底入口。
 */
object OemGuide {

    private val XIAOMI = OemProfile(
        key = "xiaomi",
        displayName = "小米 / Redmi / POCO（MIUI / HyperOS）",
        autostartComponents = listOf(
            ComponentSpec("com.miui.securitycenter", "com.miui.permcenter.autostart.AutoStartManagementActivity"),
            ComponentSpec("com.miui.securitycenter", "com.miui.powercenter.PowerSettings"),
        ),
        steps = listOf(
            "设置 → 应用设置 → 应用管理 → 注意力网关 → 自启动：打开",
            "同一页 → 省电策略：选「无限制」（默认的「智能限制」会在夜里冻结后台）",
            "设置 → 应用设置 → 应用管理 → 注意力网关 → 通知管理：允许通知、允许横幅",
            "最近任务界面里，把注意力网关的卡片下拉「加锁」，防止一键清理带走",
        ),
        notes = listOf(
            "MIUI 的「后台弹出界面」权限也要开，否则通知点开可能被拦。",
            "关闭「设置 → 省电与电池 → 夜间省电 / 极致省电」。",
        ),
    )

    private val HUAWEI = OemProfile(
        key = "huawei",
        displayName = "华为 / 荣耀（EMUI / HarmonyOS / MagicOS）",
        autostartComponents = listOf(
            ComponentSpec("com.huawei.systemmanager", "com.huawei.systemmanager.startupmgr.ui.StartupNormalAppListActivity"),
            ComponentSpec("com.huawei.systemmanager", "com.huawei.systemmanager.appcontrol.activity.StartupAppControlActivity"),
            ComponentSpec("com.huawei.systemmanager", "com.huawei.systemmanager.optimize.process.ProtectActivity"),
        ),
        steps = listOf(
            "手机管家 → 应用启动管理 → 找到注意力网关 → 关闭「自动管理」→ 手动打开「自启动」「关联启动」「后台活动」",
            "设置 → 电池 → 更多电池设置 → 关闭「休眠时始终保持网络连接」之外的省电开关，并确保本应用不受「智能省电」限制",
            "设置 → 应用和服务 → 应用管理 → 注意力网关 → 耗电详情：允许后台活动",
            "最近任务界面下拉卡片的锁图标（部分版本没有）",
        ),
        notes = listOf(
            "华为的「应用启动管理」是全自动的，必须切到手动，否则后台被一刀切。",
            "荣耀新系统里这个页面叫「应用启动管理」，路径相同。",
        ),
    )

    private val OPPO = OemProfile(
        key = "oppo",
        displayName = "OPPO / realme / 一加（ColorOS / realme UI / OxygenOS）",
        autostartComponents = listOf(
            ComponentSpec("com.coloros.safecenter", "com.coloros.safecenter.permission.startup.StartupAppListActivity"),
            ComponentSpec("com.coloros.safecenter", "com.coloros.safecenter.startupapp.StartupAppListActivity"),
            ComponentSpec("com.oppo.safe", "com.oppo.safe.permission.startup.StartupAppListActivity"),
            ComponentSpec("com.oplus.safecenter", "com.oplus.safecenter.permission.startup.StartupAppListActivity"),
        ),
        steps = listOf(
            "设置 → 电池 → 应用耗电管理（或「更多设置」）→ 注意力网关 → 允许后台运行、允许自启动",
            "手机管家 → 权限隐私 → 自启动管理 → 允许注意力网关",
            "设置 → 应用管理 → 注意力网关 → 耗电管理：选「允许后台运行」",
            "realme / 一加：设置 → 电池 → 关闭「睡眠待机优化」",
        ),
        notes = listOf(
            "ColorOS 的「应用速冻」会把后台应用直接冻住，务必在本应用的耗电管理里关掉速冻。",
            "部分版本把自启动入口放在「手机管家 → 应用管理 → 自启动」。",
        ),
    )

    private val VIVO = OemProfile(
        key = "vivo",
        displayName = "vivo / iQOO（OriginOS / Funtouch OS）",
        autostartComponents = listOf(
            ComponentSpec("com.vivo.permissionmanager", "com.vivo.permissionmanager.activity.BgStartUpManagerActivity"),
            ComponentSpec("com.iqoo.secure", "com.iqoo.secure.ui.phoneoptimize.AddWhiteListActivity"),
            ComponentSpec("com.iqoo.secure", "com.iqoo.secure.ui.phoneoptimize.BgStartUpManager"),
        ),
        steps = listOf(
            "i管家 → 应用管理 → 权限管理 → 自启动：打开注意力网关",
            "i管家 → 省电管理 → 后台高耗电：允许注意力网关",
            "设置 → 电池 → 后台耗电管理 → 允许后台高耗电",
            "设置 → 应用管理 → 注意力网关 → 权限 → 自启动：打开",
        ),
        notes = listOf(
            "OriginOS 的「后台高耗电」开关藏在 i 管家里，不在系统设置里。",
            "vivo 的「应用冻结」在设置 → 电池 → 后台耗电管理中，一并关掉。",
        ),
    )

    private val SAMSUNG = OemProfile(
        key = "samsung",
        displayName = "三星（One UI）",
        autostartComponents = listOf(
            ComponentSpec("com.samsung.android.lool", "com.samsung.android.sm.ui.battery.BatteryActivity"),
            ComponentSpec("com.samsung.android.lool", "com.samsung.android.sm.ui.ram.AutoRunActivity"),
        ),
        steps = listOf(
            "设置 → 电池 → 后台使用限制 → 把注意力网关加入「从不休眠的应用」",
            "设置 → 应用 → 注意力网关 → 电池 → 不受限制",
        ),
        notes = listOf("三星的省电优化会休眠后台应用，必须显式加入白名单。"),
    )

    private val GENERIC = OemProfile(
        key = "generic",
        displayName = "通用（原生 Android / 其他厂商）",
        autostartComponents = emptyList(),
        steps = listOf(
            "在「忽略电池优化」里把注意力网关设为「不优化」（下面的按钮）",
            "如果系统有「自启动」或「后台限制」开关，允许本应用",
            "不要用「省电模式」长期运行，它会限制后台网络",
        ),
        notes = listOf("原生 Android 只需要电池优化豁免；国产 ROM 还需要厂商自启动白名单。"),
    )

    val all: List<OemProfile> = listOf(XIAOMI, HUAWEI, OPPO, VIVO, SAMSUNG, GENERIC)

    /** 按 `Build.MANUFACTURER` / `Build.BRAND` 选一个最匹配的指引，认不出就用通用指引。 */
    fun profileFor(manufacturer: String?, brand: String? = null): OemProfile {
        val haystack = "${manufacturer.orEmpty()} ${brand.orEmpty()}".lowercase()
        return when {
            haystack.contains("xiaomi") || haystack.contains("redmi") || haystack.contains("poco") -> XIAOMI
            haystack.contains("huawei") || haystack.contains("honor") -> HUAWEI
            haystack.contains("oppo") || haystack.contains("realme") || haystack.contains("oneplus") ||
                haystack.contains("oplus") -> OPPO
            haystack.contains("vivo") || haystack.contains("iqoo") -> VIVO
            haystack.contains("samsung") -> SAMSUNG
            else -> GENERIC
        }
    }

    fun byKey(key: String): OemProfile = all.firstOrNull { it.key == key } ?: GENERIC
}