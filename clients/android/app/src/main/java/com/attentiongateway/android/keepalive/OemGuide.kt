package com.attentiongateway.android.keepalive

import android.content.Context
import com.attentiongateway.android.R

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
 * @param nameRes 厂商名（资源 id，随语言切换）
 * @param stepRes 纯文字步骤（资源 id）。**永远要展示**，因为：
 *              - 厂商页面随时可能改名，硬编码的 ComponentName 也会失效；
 *              - 部分 ROM 把入口藏得很深，意图直接跳不过去。
 * @param noteRes 该厂商特有的坑
 *
 * 文案全部走资源 id，所以这个对象可以被安全地跨语言复用——
 * 切语言后重新取一次 `getString` 即可，不需要重建 profile。
 */
data class OemProfile(
    val key: String,
    val nameRes: Int,
    val autostartComponents: List<ComponentSpec>,
    val stepRes: Int,
    val noteRes: Int? = null,
) {
    fun displayName(context: Context): String = context.getString(nameRes)

    fun steps(context: Context): List<String> =
        context.resources.getStringArray(stepRes).toList()

    fun notes(context: Context): List<String> =
        noteRes?.let { context.resources.getStringArray(it).toList() } ?: emptyList()
}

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
        nameRes = R.string.oem_xiaomi,
        autostartComponents = listOf(
            ComponentSpec("com.miui.securitycenter", "com.miui.permcenter.autostart.AutoStartManagementActivity"),
            ComponentSpec("com.miui.securitycenter", "com.miui.powercenter.PowerSettings"),
        ),
        stepRes = R.array.oem_xiaomi_steps,
        noteRes = R.array.oem_xiaomi_notes,
    )

    private val HUAWEI = OemProfile(
        key = "huawei",
        nameRes = R.string.oem_huawei,
        autostartComponents = listOf(
            // 荣耀独立后的 MagicOS/Magic UI 把 systemmanager 包名换成了 hihonor；
            // 共用同一套文字指引，但直接跳转必须先试这个包。
            ComponentSpec("com.hihonor.systemmanager", "com.hihonor.systemmanager.startupmgr.ui.StartupNormalAppListActivity"),
            ComponentSpec("com.huawei.systemmanager", "com.huawei.systemmanager.startupmgr.ui.StartupNormalAppListActivity"),
            ComponentSpec("com.huawei.systemmanager", "com.huawei.systemmanager.appcontrol.activity.StartupAppControlActivity"),
            ComponentSpec("com.huawei.systemmanager", "com.huawei.systemmanager.optimize.process.ProtectActivity"),
        ),
        stepRes = R.array.oem_huawei_steps,
        noteRes = R.array.oem_huawei_notes,
    )

    private val OPPO = OemProfile(
        key = "oppo",
        nameRes = R.string.oem_oppo,
        autostartComponents = listOf(
            ComponentSpec("com.coloros.safecenter", "com.coloros.safecenter.permission.startup.StartupAppListActivity"),
            ComponentSpec("com.coloros.safecenter", "com.coloros.safecenter.startupapp.StartupAppListActivity"),
            ComponentSpec("com.oppo.safe", "com.oppo.safe.permission.startup.StartupAppListActivity"),
            // 公开适配列表里 ColorOS/realme 新版常见 oplus 包名；两个类名都出现过。
            ComponentSpec("com.oplus.safe", "com.oplus.safe.permission.startup.StartupAppListActivity"),
            ComponentSpec("com.oplus.safecenter", "com.oplus.safecenter.startupapp.view.StartupAppListActivity"),
            ComponentSpec("com.oplus.safecenter", "com.oplus.safecenter.permission.startup.StartupAppListActivity"),
            ComponentSpec("com.realme.security", "com.realme.security.permission.startup.StartupAppListActivity"),
            // 旧 OxygenOS 的自启动页；新 OPlus/ColorOS 会由上面的 oplus 候选覆盖。
            ComponentSpec("com.oneplus.security", "com.oneplus.security.chainlaunch.view.ChainLaunchAppListActivity"),
        ),
        stepRes = R.array.oem_oppo_steps,
        noteRes = R.array.oem_oppo_notes,
    )

    private val VIVO = OemProfile(
        key = "vivo",
        nameRes = R.string.oem_vivo,
        autostartComponents = listOf(
            ComponentSpec("com.vivo.permissionmanager", "com.vivo.permissionmanager.activity.BgStartUpManagerActivity"),
            ComponentSpec("com.iqoo.secure", "com.iqoo.secure.ui.phoneoptimize.AddWhiteListActivity"),
            ComponentSpec("com.iqoo.secure", "com.iqoo.secure.ui.phoneoptimize.BgStartUpManager"),
        ),
        stepRes = R.array.oem_vivo_steps,
        noteRes = R.array.oem_vivo_notes,
    )

    private val SAMSUNG = OemProfile(
        key = "samsung",
        nameRes = R.string.oem_samsung,
        autostartComponents = listOf(
            ComponentSpec("com.samsung.android.lool", "com.samsung.android.sm.ui.battery.BatteryActivity"),
            ComponentSpec("com.samsung.android.lool", "com.samsung.android.sm.ui.ram.AutoRunActivity"),
        ),
        stepRes = R.array.oem_samsung_steps,
        noteRes = R.array.oem_samsung_notes,
    )

    private val GENERIC = OemProfile(
        key = "generic",
        nameRes = R.string.oem_generic,
        autostartComponents = emptyList(),
        stepRes = R.array.oem_generic_steps,
        noteRes = R.array.oem_generic_notes,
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
