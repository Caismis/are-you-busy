package com.attentiongateway.android.keepalive

import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.PowerManager
import android.provider.Settings
import android.util.Log
import androidx.core.app.NotificationManagerCompat
import com.attentiongateway.android.R
import com.attentiongateway.android.service.SignalService

/**
 * 保活的执行层：所有「要去系统设置里开点什么」的动作都收在这里。
 *
 * 三条主力手段，按有效性排序：
 * 1. **忽略电池优化**（官方 API，全 ROM 通用）：这是唯一有公开接口的豁免，必须引导用户打开；
 * 2. **厂商自启动白名单**（只有厂商私有页面）：决定开机/被清后台后能不能活，没有公开 API；
 * 3. **前台服务 + 常驻通知**：让系统把我们当「正在运行的可见应用」，降低被回收的概率。
 *
 * 代码能做的到此为止——剩下的必须用户手动点。所以 UI 上每一项都要显示「当前状态」，
 * 不能只给一句「请去设置里开启」，用户会以为已经开好了。
 */
object KeepAliveManager {

    private const val TAG = "AgwKeepAlive"

    fun isIgnoringBatteryOptimizations(context: Context): Boolean {
        val pm = context.getSystemService(Context.POWER_SERVICE) as? PowerManager ?: return false
        return try {
            pm.isIgnoringBatteryOptimizations(context.packageName)
        } catch (e: Exception) {
            Log.w(TAG, "查询电池优化豁免失败", e)
            false
        }
    }

    /**
     * 直接弹出系统「是否允许忽略电池优化」对话框。
     *
     * 需要 manifest 里声明 REQUEST_IGNORE_BATTERY_OPTIMIZATIONS。
     * lint 的 BatteryLife 警告针对的是「为了省电而滥用后台」的应用；
     * 本项目是用户主动安装的常驻采集工具，前台服务 + 常驻通知已经明确告知用户，
     * 豁免电池优化正是让「用户明知故选」的行为生效，因此就地抑制。
     *
     * 注意：Google Play 对这条权限有审核，自托管工具类应用没问题；
     * 如果哪天要上架，这里要改成跳到 `ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS` 让用户自己找。
     */
    @Suppress("BatteryLife")
    fun ignoreBatteryOptimizationsIntent(context: Context): Intent =
        Intent(
            Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
            Uri.parse("package:${context.packageName}"),
        ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)

    /** 电池优化列表页（当上面的对话框被 ROM 拦掉时用）。 */
    fun batteryOptimizationListIntent(): Intent =
        Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)

    /** 使用情况访问权限（前台应用采集的前提）。 */
    fun usageAccessIntent(): Intent =
        Intent(Settings.ACTION_USAGE_ACCESS_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)

    /** 本应用的通知设置页（Android 13+ 关掉通知后，投递会全部失败）。 */
    fun appNotificationSettingsIntent(context: Context): Intent =
        Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
            .putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)

    /** 应用详情页：厂商入口全部失效时的最后兜底。 */
    fun appDetailsIntent(context: Context): Intent =
        Intent(
            Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
            Uri.parse("package:${context.packageName}"),
        ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)

    fun notificationsEnabled(context: Context): Boolean =
        NotificationManagerCompat.from(context).areNotificationsEnabled()

    fun isServiceRunning(): Boolean = SignalService.isRunning

    fun currentOemProfile(): OemProfile = OemGuide.profileFor(Build.MANUFACTURER, Build.BRAND)

    /**
     * 依次尝试厂商的自启动页面，打开第一个能响应的。
     * 返回 false 表示所有候选都打不开（页面改名/被裁），UI 应退回文字步骤。
     */
    fun openAutostartSettings(context: Context, profile: OemProfile = currentOemProfile()): Boolean {
        if (profile.autostartComponents.isEmpty()) {
            return openIntent(context, appDetailsIntent(context))
        }
        for (spec in profile.autostartComponents) {
            val intent = Intent().apply {
                component = ComponentName(spec.packageName, spec.className)
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            // resolveActivity 在有 exported=false 的组件上会返回 null，这正是我们要的「打不开」判定
            val resolved = intent.resolveActivity(context.packageManager) ?: continue
            if (openIntent(context, intent)) {
                Log.i(TAG, "已打开厂商页面: ${resolved.className}")
                return true
            }
        }
        Log.w(TAG, "所有厂商自启动页面都打不开，${profile.key}")
        return openIntent(context, appDetailsIntent(context))
    }

    fun openIntent(context: Context, intent: Intent): Boolean = try {
        context.startActivity(intent)
        true
    } catch (e: Exception) {
        Log.w(TAG, "打开系统页面失败: ${intent.action ?: intent.component}", e)
        false
    }

    /**
     * 一句话给出当前保活状态，UI 和诊断日志共用。
     *
     * 文案全部走资源，切语言后会跟着变；这里只负责挑哪一条。
     */
    fun statusSummary(context: Context): String {
        val battery = context.getString(
            if (isIgnoringBatteryOptimizations(context)) R.string.keep_alive_summary_ignored
            else R.string.keep_alive_summary_not_ignored,
        )
        val notif = context.getString(
            if (notificationsEnabled(context)) R.string.keep_alive_summary_allowed
            else R.string.keep_alive_summary_denied,
        )
        val service = context.getString(
            if (isServiceRunning()) R.string.keep_alive_summary_running
            else R.string.keep_alive_summary_stopped,
        )
        return context.getString(R.string.keep_alive_summary, battery, notif, service)
    }
}