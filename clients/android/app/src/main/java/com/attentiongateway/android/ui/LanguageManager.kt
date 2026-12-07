package com.attentiongateway.android.ui

import android.app.Activity
import android.content.Context
import android.os.Build
import androidx.appcompat.app.AppCompatDelegate
import androidx.core.os.LocaleListCompat
import com.attentiongateway.android.data.Settings

/**
 * 应用内语言切换。
 *
 * 用 AndroidX 的 **per-app language**（`AppCompatDelegate.setApplicationLocales`）：
 * 它会把语言选择写进系统、只影响本应用，用户改完整个应用（含通知通道名、
 * 系统设置里的应用名）都会跟着变，而且 Android 13+ 会出现在系统的「应用语言」列表里。
 *
 * 支持的语言：英文（`en`）和简体中文（`zh`）。空串 = 跟随系统。
 *
 * 为什么不用「重建 Activity + attachBaseContext 包一层」的老办法：
 * 那套在通知、服务、系统设置里拿到的仍然是旧语言，而且 Android 13 之后系统本身就有
 * 官方入口，自己造反而会和系统设置打架。
 *
 * **真机验证点**：per-app locale 在 Android 12 及以下由 AndroidX 用
 * `LocaleManagerCompat` 兼容实现（需要 appcompat 1.6+，本项目 1.7.0 满足）。
 */
object LanguageManager {

    /** 可选语言 tag。空串表示跟随系统。 */
    val SUPPORTED_TAGS = listOf("", "en", "zh")

    /**
     * 把保存的偏好同步到系统。
     *
     * 必须在 Activity 创建**之前**调用（放在 Application.onCreate 最稳），
     * 否则首帧会是旧语言、之后才跳变。
     */
    fun applySaved(context: Context) {
        val settings = (context.applicationContext as? com.attentiongateway.android.AgwApp)?.container?.settings
            ?: return
        applyTag(settings.languageTag)
    }

    fun applyTag(tag: String) {
        val current = AppCompatDelegate.getApplicationLocales().toLanguageTags()
        if (normalize(current) == normalize(tag)) return
        val locales = if (tag.isBlank()) LocaleListCompat.getEmptyLocaleList()
        else LocaleListCompat.forLanguageTags(tag)
        AppCompatDelegate.setApplicationLocales(locales)
    }

    /**
     * 用户选了一个语言：持久化 + 立即生效。
     *
     * `setApplicationLocales` 在 Android 13+ 会触发系统重建 Activity（AndroidX 兼容层
     * 在低版本上自己 recreate），所以这里不需要手动 recreate。
     */
    fun select(activity: Activity, settings: Settings, tag: String) {
        settings.languageTag = tag
        applyTag(tag)
        // 部分 ROM 的兼容层不触发重建，兜底手动重建一次，保证界面立刻变
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) {
            activity.recreate()
        }
    }

    /** 系统/兼容层给回来的可能是 `en-US`，比较时只看主语言。 */
    private fun normalize(tag: String): String =
        tag.trim().lowercase().substringBefore('-').substringBefore('_')

    /** 当前生效语言（用于在对话框里打勾）。空串表示跟随系统。 */
    fun currentTag(): String {
        val tags = AppCompatDelegate.getApplicationLocales().toLanguageTags()
        return if (tags.isBlank()) "" else normalize(tags)
    }
}