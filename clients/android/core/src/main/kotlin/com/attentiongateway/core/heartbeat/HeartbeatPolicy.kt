package com.attentiongateway.core.heartbeat

import kotlin.math.roundToLong
import kotlin.random.Random

/**
 * 当前的屏幕二态。用户的原话是「主要就锁屏 / 亮屏两种状态」，所以这里不再拆更细的档位；
 * 缺的粒度（具体在用哪个 app、用了多久）由 [com.attentiongateway.core.aggregate.ActivityAggregator] 提供。
 */
data class ScreenSnapshot(
    val screenOn: Boolean,
    val locked: Boolean,
) {
    /** 亮屏且已解锁——真正「人可能在用手机」的状态。 */
    val active: Boolean get() = screenOn && !locked

    companion object {
        val SCREEN_OFF = ScreenSnapshot(screenOn = false, locked = true)
        val LOCKED_SCREEN_ON = ScreenSnapshot(screenOn = true, locked = true)
        val UNLOCKED = ScreenSnapshot(screenOn = true, locked = false)
    }
}

/**
 * 心跳间隔配置。
 *
 * 设计依据：
 * - 亮屏时手机状态变化快（切 app、回消息），需要高频采样，server 才能抓到「工作间隙」；
 * - 锁屏时状态几乎不变（就是锁着），拉长间隔省电；
 * - 熄屏（未锁）也是低频；
 * - 上报失败要退避，否则断网时会把电和流量全烧在重试上。
 */
data class HeartbeatConfig(
    /** 亮屏解锁：默认 20 秒。 */
    val unlockedMillis: Long = 20_000,
    /** 亮屏但停在锁屏界面：默认 60 秒。 */
    val lockedMillis: Long = 60_000,
    /** 熄屏：默认 5 分钟。 */
    val screenOffMillis: Long = 300_000,
    /** 同一个 app 连续在前台超过这个时长后，认为状态稳定，采样降频。 */
    val longUseThresholdMillis: Long = 10 * 60_000,
    /** 状态稳定时的降频倍数。 */
    val longUseMultiplier: Double = 2.0,
    /** 失败退避的起点。 */
    val failureBaseMillis: Long = 15_000,
    /** 失败退避的上限。 */
    val failureMaxMillis: Long = 300_000,
    /** 抖动比例，避免多台设备同一秒上报。单设备也无害，能打散重试。 */
    val jitterRatio: Double = 0.10,
    /** 亮屏/熄屏事件之后补一次观测的延迟：刚解锁时前台 app 往往还没稳定。 */
    val screenEventFollowUpMillis: Long = 3_000,
    val minMillis: Long = 5_000,
    val maxMillis: Long = 900_000,
) {
    init {
        require(unlockedMillis > 0 && lockedMillis > 0 && screenOffMillis > 0) {
            "心跳间隔必须是正数"
        }
        require(jitterRatio in 0.0..0.9) { "jitterRatio 必须在 0.0..0.9" }
    }
}

/**
 * 心跳调度策略：**只决定下一次采样/上报隔多久**，不碰任何 Android API，也不判断用户忙不忙。
 *
 * 全部输入显式传入（屏幕状态、持续使用时长、连续失败次数），因此可以完整单测。
 */
class HeartbeatPolicy(
    private val config: HeartbeatConfig = HeartbeatConfig(),
    private val random: Random = Random.Default,
) {

    /** 不考虑抖动与失败退避的基准间隔。 */
    fun baseIntervalMillis(screen: ScreenSnapshot?, foregroundDurationMillis: Long? = null): Long {
        if (screen == null) return config.lockedMillis // 状态未知：保守按锁屏处理，别高频打 server
        return when {
            !screen.screenOn -> config.screenOffMillis
            screen.locked -> config.lockedMillis
            else -> {
                val longUse = (foregroundDurationMillis ?: 0L) >= config.longUseThresholdMillis
                if (longUse) (config.unlockedMillis * config.longUseMultiplier).roundToLong()
                else config.unlockedMillis
            }
        }
    }

    /**
     * 下一次心跳延迟。
     *
     * @param screen 当前屏幕状态，null 表示还没采到
     * @param foregroundDurationMillis 当前前台 app 已持续多久
     * @param consecutiveFailures 连续上报失败次数（成功一次就清零）
     */
    fun nextDelayMillis(
        screen: ScreenSnapshot?,
        foregroundDurationMillis: Long?,
        consecutiveFailures: Int,
    ): Long {
        var delay = baseIntervalMillis(screen, foregroundDurationMillis)
        if (consecutiveFailures > 0) {
            delay = maxOf(delay, failureBackoffMillis(consecutiveFailures))
        }
        delay = applyJitter(delay)
        return delay.coerceIn(config.minMillis, config.maxMillis)
    }

    /** 指数退避：base * 2^(n-1)，封顶 failureMaxMillis。 */
    fun failureBackoffMillis(consecutiveFailures: Int): Long {
        if (consecutiveFailures <= 0) return 0L
        val exponent = (consecutiveFailures - 1).coerceAtMost(16)
        val raw = config.failureBaseMillis * (1L shl exponent)
        return raw.coerceAtMost(config.failureMaxMillis)
    }

    /** 屏幕事件（亮屏/熄屏/解锁）之后要补一次观测的延迟。 */
    fun screenEventFollowUpMillis(): Long = config.screenEventFollowUpMillis

    private fun applyJitter(delay: Long): Long {
        if (config.jitterRatio <= 0.0) return delay
        val factor = 1.0 + random.nextDouble(-config.jitterRatio, config.jitterRatio)
        return (delay * factor).roundToLong()
    }

    fun config(): HeartbeatConfig = config
}