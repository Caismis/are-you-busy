package com.attentiongateway.core.aggregate

import com.attentiongateway.core.heartbeat.ScreenSnapshot
import com.attentiongateway.core.model.AppCategory

/**
 * 一次采样点。[category] 由 [com.attentiongateway.core.classify.AppClassifier] 给出，
 * 这里只做统计，不重新分类。
 */
data class ActivitySample(
    val atMillis: Long,
    val screen: ScreenSnapshot,
    val packageName: String?,
    val category: AppCategory,
)

/**
 * 一个时间窗口内的使用特征。**这是给 client 自己用的**（UI 展示、心跳降频判断、
 * 上报里的 usage 扩展字段），不是给 server 的忙碌判断。
 *
 * 注意：这里所有数字都是「客户端近似值」，不要拿它替代 server 的融合逻辑。
 */
data class ActivitySummary(
    val windowMillis: Long,
    val sampleCount: Int,
    /** 窗口内「亮屏且解锁」的累计时长 */
    val activeMillis: Long,
    /** 窗口内屏幕点亮的总时长 */
    val screenOnMillis: Long,
    /** 窗口内解锁次数（亮屏上升沿） */
    val unlocks: Int,
    /** 时长加权占比最高的前台包名 */
    val dominantPackage: String?,
    val dominantCategory: AppCategory,
    /** 当前前台包已经连续在前台多久（从最后一次 app 切换算起） */
    val currentPackageStreakMillis: Long,
    /** 亮屏时长 / 窗口时长，0..1 */
    val screenOnRatio: Double,
    /** 各分类累计时长（只统计亮屏解锁期间） */
    val categoryMillis: Map<AppCategory, Long>,
) {
    /** 用于 SignalPayload.unlocksLast15m 这类扩展字段的秒数换算。 */
    fun activeSeconds(): Int = (activeMillis / 1000L).toInt()

    fun currentPackageStreakSeconds(): Int = (currentPackageStreakMillis / 1000L).toInt()

    companion object {
        val EMPTY = ActivitySummary(
            windowMillis = 0,
            sampleCount = 0,
            activeMillis = 0,
            screenOnMillis = 0,
            unlocks = 0,
            dominantPackage = null,
            dominantCategory = AppCategory.OTHER,
            currentPackageStreakMillis = 0,
            screenOnRatio = 0.0,
            categoryMillis = emptyMap(),
        )
    }
}

/**
 * 内存内的滑动窗口聚合器。
 *
 * 为什么放 core 而不是 app：这段逻辑（时间加权、解锁计数、连续使用时长）最容易写错，
 * 而且和 Android 无关，放在这里可以被 JUnit 直接按毫秒级时间线验证。
 *
 * 线程模型：非线程安全。调用方（前台服务）自己保证串行访问，或者加锁。
 */
class ActivityAggregator(
    private val windowMillis: Long = DEFAULT_WINDOW_MILLIS,
    private val maxSamples: Int = DEFAULT_MAX_SAMPLES,
) {
    init {
        require(windowMillis > 0) { "windowMillis 必须为正" }
        require(maxSamples > 0) { "maxSamples 必须为正" }
    }

    private val samples = ArrayDeque<ActivitySample>()

    fun add(sample: ActivitySample) {
        // 时间倒流的样本（系统时间被改）直接丢掉，否则窗口计算会出现负区间
        val last = samples.lastOrNull()
        if (last != null && sample.atMillis < last.atMillis) return
        samples.addLast(sample)
        trim(sample.atMillis)
    }

    /** 清空（例如用户暂停采集）。 */
    fun clear() = samples.clear()

    fun size(): Int = samples.size

    fun snapshot(): List<ActivitySample> = samples.toList()

    /** 按 [nowMillis] 计算窗口统计。窗口以 now 为右端点。 */
    fun summary(nowMillis: Long): ActivitySummary {
        trim(nowMillis)
        if (samples.isEmpty()) return ActivitySummary.EMPTY

        val windowStart = nowMillis - windowMillis
        var activeMillis = 0L
        var screenOnMillis = 0L
        var unlocks = 0
        val perPackage = LinkedHashMap<String, Long>()
        val perCategory = LinkedHashMap<AppCategory, Long>()
        var totalInterval = 0L

        for (i in samples.indices) {
            val sample = samples[i]
            val end = if (i + 1 < samples.size) samples[i + 1].atMillis else nowMillis
            val from = maxOf(sample.atMillis, windowStart)
            val dt = (end - from).coerceAtLeast(0L)
            if (dt == 0L) continue

            totalInterval += dt
            if (sample.screen.screenOn) screenOnMillis += dt
            if (sample.screen.active) {
                activeMillis += dt
                val pkg = sample.packageName
                if (pkg != null) perPackage[pkg] = (perPackage[pkg] ?: 0L) + dt
                perCategory[sample.category] = (perCategory[sample.category] ?: 0L) + dt
            }
            if (i > 0 && sample.screen.screenOn && !samples[i - 1].screen.screenOn) unlocks++
        }
        // 首个样本之前的一段未知，不计入总时长，避免把 ratio 拉低

        val dominantPackage = perPackage.maxByOrNull { it.value }?.key
        val dominantCategory = perCategory.maxByOrNull { it.value }?.key ?: AppCategory.OTHER
        val streak = currentStreakMillis(nowMillis)

        return ActivitySummary(
            windowMillis = windowMillis,
            sampleCount = samples.size,
            activeMillis = activeMillis,
            screenOnMillis = screenOnMillis,
            unlocks = unlocks,
            dominantPackage = dominantPackage,
            dominantCategory = dominantCategory,
            currentPackageStreakMillis = streak,
            screenOnRatio = if (totalInterval > 0L) screenOnMillis.toDouble() / totalInterval else 0.0,
            categoryMillis = perCategory,
        )
    }

    /**
     * 当前前台包连续在前的时长。
     *
     * 从最新样本往回走，遇到「包名变了」或「屏幕不再亮/锁屏」就停。
     * 停止时用上一个样本的时间当边界——这是近似，真实切换时刻在两次采样之间。
     */
    fun currentStreakMillis(nowMillis: Long): Long {
        val last = samples.lastOrNull() ?: return 0L
        if (!last.screen.active || last.packageName == null) return 0L
        val pkg = last.packageName
        var start = last.atMillis
        for (i in samples.indices.reversed()) {
            val s = samples[i]
            if (s.packageName != pkg || !s.screen.active) {
                start = if (i + 1 < samples.size) samples[i + 1].atMillis else s.atMillis
                break
            }
            start = s.atMillis
        }
        return (nowMillis - start).coerceAtLeast(0L)
    }

    private fun trim(nowMillis: Long) {
        val cutoff = nowMillis - windowMillis
        while (samples.isNotEmpty() && samples.first().atMillis < cutoff) samples.removeFirst()
        while (samples.size > maxSamples) samples.removeFirst()
    }

    companion object {
        /** 15 分钟窗口：够判断「刚才在干嘛」，也不会让内存无限涨。 */
        const val DEFAULT_WINDOW_MILLIS: Long = 15 * 60_000L
        /** 20 秒一次心跳时 15 分钟约 45 个样本，留足余量。 */
        const val DEFAULT_MAX_SAMPLES: Int = 512
    }
}