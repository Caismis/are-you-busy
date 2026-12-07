package com.attentiongateway.android.collect

import android.app.usage.UsageEvents
import android.app.usage.UsageStatsManager
import android.content.Context
import android.util.Log
import com.attentiongateway.core.heartbeat.ScreenSnapshot

/**
 * 前台应用采集。
 *
 * 这是判断「在工作上回复消息」还是「在刷娱乐应用」的唯一数据来源，
 * 也是整个 Android 采集里**最不确定**的一路：
 *
 * - 需要用户在系统设置里给「使用情况访问」权限（见 [UsageAccess]）；
 * - 各厂商 ROM 对 UsageStats 的写入时机不一致，个别机型有数秒延迟；
 * - 锁屏 / 熄屏时前台应用无意义，直接返回 null。
 *
 * 采集策略：先查最近 [lookbackMillis] 的事件流找最后一次 ACTIVITY_RESUMED；
 * 事件流为空（最常见原因就是没权限）再退回 queryUsageStats 的近似值。
 * 两条都失败就返回 null——让 server 知道「这一路信号缺失」，而不是塞一个假包名。
 */
class ForegroundAppReader(private val context: Context) {

    private val usageStatsManager: UsageStatsManager? =
        context.getSystemService(Context.USAGE_STATS_SERVICE) as? UsageStatsManager

    fun currentForegroundPackage(
        screen: ScreenSnapshot,
        nowMillis: Long = System.currentTimeMillis(),
        lookbackMillis: Long = 90_000L,
    ): String? {
        if (!screen.active) return null
        val usm = usageStatsManager ?: return null
        return fromEvents(usm, nowMillis, lookbackMillis) ?: fromUsageStats(usm, nowMillis)
    }

    private fun fromEvents(usm: UsageStatsManager, nowMillis: Long, lookbackMillis: Long): String? {
        val events = try {
            usm.queryEvents(nowMillis - lookbackMillis, nowMillis)
        } catch (e: Exception) {
            Log.w(TAG, "queryEvents 失败", e)
            return null
        } ?: return null

        var lastResumed: String? = null
        var lastResumedAt = Long.MIN_VALUE
        val event = UsageEvents.Event()
        while (events.hasNextEvent()) {
            if (!events.getNextEvent(event)) break
            when (event.eventType) {
                // ACTIVITY_RESUMED 与旧常量 MOVE_TO_FOREGROUND 同为 1，低版本系统也能命中
                UsageEvents.Event.ACTIVITY_RESUMED -> {
                    if (event.timeStamp >= lastResumedAt) {
                        lastResumed = event.packageName
                        lastResumedAt = event.timeStamp
                    }
                }

                // 熄屏 / 弹出锁屏：此时前台应用不再代表用户在用
                SCREEN_NON_INTERACTIVE, KEYGUARD_SHOWN -> {
                    lastResumed = null
                    lastResumedAt = Long.MIN_VALUE
                }

                else -> Unit
            }
        }
        return lastResumed?.takeIf { it.isNotBlank() }
    }

    /**
     * 兜底：按 lastTimeUsed 找最近用过的应用。
     * 只在事件流拿不到时用；它不知道「现在」，可能给出几秒前切走的应用，属于可接受误差。
     */
    private fun fromUsageStats(usm: UsageStatsManager, nowMillis: Long): String? {
        val stats = try {
            usm.queryUsageStats(
                UsageStatsManager.INTERVAL_DAILY,
                nowMillis - FALLBACK_WINDOW_MILLIS,
                nowMillis,
            )
        } catch (e: Exception) {
            Log.w(TAG, "queryUsageStats 失败", e)
            return null
        } ?: return null

        return stats.asSequence()
            .filter { it.lastTimeUsed >= nowMillis - FALLBACK_WINDOW_MILLIS }
            .maxByOrNull { it.lastTimeUsed }
            ?.packageName
            ?.takeIf { it.isNotBlank() }
    }

    companion object {
        private const val TAG = "AgwForeground"
        private const val FALLBACK_WINDOW_MILLIS = 10 * 60_000L

        // UsageEvents.Event 里的常量在低 API 上不存在，但值是稳定的整数，直接内联使用。
        // 参考 android.app.usage.UsageEvents.Event: SCREEN_NON_INTERACTIVE=16, KEYGUARD_SHOWN=17
        private const val SCREEN_NON_INTERACTIVE = 16
        private const val KEYGUARD_SHOWN = 17
    }
}