package com.attentiongateway.android.collect

import com.attentiongateway.android.data.Settings

/**
 * 交互时刻的跟踪。
 *
 * Android 不像 Windows 能直接问「用户上次输入是多久以前」，只能拿可观测的事件近似：
 * 亮屏、解锁、前台应用切换。这三个事件都是用户动手的结果，作为「刚才有人用」的代理足够。
 *
 * 因此 `idleSeconds` 是**近似值**，协议里也是这么写的（见 SignalPayload 注释）。
 * 它只被用来输出 `inputActive`，不参与任何本地忙碌判断。
 */
class InteractionTracker(private val settings: Settings) {

    /** 观察到用户交互（亮屏 / 熄屏 / 切应用）。 */
    fun onInteraction(nowMillis: Long) {
        settings.lastInteractionAtMillis = nowMillis
    }

    /** 观察到解锁：既是交互，也要记进使用频率。 */
    fun onUnlock(nowMillis: Long) {
        settings.lastInteractionAtMillis = nowMillis
        settings.recordUnlock(nowMillis)
    }

    /**
     * 距离上次交互的秒数。
     *
     * 冷启动且没有任何历史事件时**不能返回 0**——那会被读成「用户刚刚还在用」，
     * 与屏幕实际状态矛盾。返回 [UNKNOWN_IDLE_SECONDS] 表示「不知道，但肯定不是刚动过」。
     */
    fun idleSeconds(nowMillis: Long): Int {
        val last = settings.lastInteractionAtMillis
        if (last <= 0L) return UNKNOWN_IDLE_SECONDS
        if (nowMillis <= last) return 0
        val seconds = (nowMillis - last) / 1000L
        return seconds.coerceIn(0L, Int.MAX_VALUE.toLong()).toInt()
    }

    /** 是否「正在用」：60 秒内有交互。阈值是经验值，可调，不含业务含义。 */
    fun inputActive(nowMillis: Long): Boolean = idleSeconds(nowMillis) < INPUT_ACTIVE_THRESHOLD_SECONDS

    /** 窗口内解锁次数，使用频率的直接度量。 */
    fun unlocksInWindow(nowMillis: Long, windowMillis: Long = DEFAULT_UNLOCK_WINDOW_MILLIS): Int =
        settings.recentUnlockMillis(nowMillis, windowMillis).size

    companion object {
        const val INPUT_ACTIVE_THRESHOLD_SECONDS = 60

        /** 冷启动时无历史交互，用一个「很久没动」的哨兵值，避免误报「正在使用」。 */
        const val UNKNOWN_IDLE_SECONDS = 3600
        const val DEFAULT_UNLOCK_WINDOW_MILLIS = 15 * 60 * 1000L
    }
}