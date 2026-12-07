package com.attentiongateway.core.aggregate

import com.attentiongateway.core.heartbeat.ScreenSnapshot
import com.attentiongateway.core.model.AppCategory
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class ActivityAggregatorTest {

    private fun sample(at: Long, screen: ScreenSnapshot, pkg: String?, category: AppCategory) =
        ActivitySample(at, screen, pkg, category)

    @Test
    fun `空窗口返回空统计`() {
        val agg = ActivityAggregator(windowMillis = 60_000)
        assertEquals(ActivitySummary.EMPTY, agg.summary(nowMillis = 10_000))
    }

    @Test
    fun `窗口内按时间加权算主力应用与分类`() {
        val agg = ActivityAggregator(windowMillis = 60_000)
        agg.add(sample(50_000, ScreenSnapshot.UNLOCKED, "com.a", AppCategory.WORK))
        agg.add(sample(60_000, ScreenSnapshot.UNLOCKED, "com.a", AppCategory.WORK))
        agg.add(sample(70_000, ScreenSnapshot.UNLOCKED, "com.b", AppCategory.COMMUNICATION))
        agg.add(sample(80_000, ScreenSnapshot.LOCKED_SCREEN_ON, null, AppCategory.OTHER))
        agg.add(sample(90_000, ScreenSnapshot.SCREEN_OFF, null, AppCategory.OTHER))

        val summary = agg.summary(nowMillis = 100_000)
        assertEquals("com.a", summary.dominantPackage)
        assertEquals(AppCategory.WORK, summary.dominantCategory)
        assertEquals(30_000L, summary.activeMillis)   // 50s-80s 之间只有前 30s 是解锁在用
        assertEquals(40_000L, summary.screenOnMillis) // 50s-90s 亮屏
        assertEquals(0.8, summary.screenOnRatio, 0.001)
        assertEquals(5, summary.sampleCount)
    }

    @Test
    fun `解锁次数按亮屏上升沿统计`() {
        val agg = ActivityAggregator(windowMillis = 100_000)
        agg.add(sample(0, ScreenSnapshot.SCREEN_OFF, null, AppCategory.OTHER))
        agg.add(sample(10_000, ScreenSnapshot.UNLOCKED, "com.a", AppCategory.WORK))
        agg.add(sample(20_000, ScreenSnapshot.SCREEN_OFF, null, AppCategory.OTHER))
        agg.add(sample(30_000, ScreenSnapshot.UNLOCKED, "com.a", AppCategory.WORK))

        assertEquals(2, agg.summary(nowMillis = 40_000).unlocks)
    }

    @Test
    fun `连续使用时长从最近一次切换算起`() {
        val agg = ActivityAggregator(windowMillis = 60_000)
        agg.add(sample(88_000, ScreenSnapshot.UNLOCKED, "com.a", AppCategory.WORK))
        agg.add(sample(90_000, ScreenSnapshot.UNLOCKED, "com.a", AppCategory.WORK))
        agg.add(sample(95_000, ScreenSnapshot.UNLOCKED, "com.a", AppCategory.WORK))

        assertEquals(12_000L, agg.currentStreakMillis(nowMillis = 100_000))
        assertEquals(12, agg.summary(100_000).currentPackageStreakSeconds())
    }

    @Test
    fun `切换应用后连续时长重置`() {
        val agg = ActivityAggregator(windowMillis = 60_000)
        agg.add(sample(80_000, ScreenSnapshot.UNLOCKED, "com.a", AppCategory.WORK))
        agg.add(sample(90_000, ScreenSnapshot.UNLOCKED, "com.b", AppCategory.COMMUNICATION))
        agg.add(sample(95_000, ScreenSnapshot.UNLOCKED, "com.b", AppCategory.COMMUNICATION))

        assertEquals(10_000L, agg.currentStreakMillis(nowMillis = 100_000))
    }

    @Test
    fun `锁屏时连续使用时长为零`() {
        val agg = ActivityAggregator(windowMillis = 60_000)
        agg.add(sample(90_000, ScreenSnapshot.UNLOCKED, "com.a", AppCategory.WORK))
        agg.add(sample(95_000, ScreenSnapshot.SCREEN_OFF, null, AppCategory.OTHER))

        assertEquals(0L, agg.currentStreakMillis(nowMillis = 100_000))
    }

    @Test
    fun `时间倒流的样本被丢弃`() {
        val agg = ActivityAggregator(windowMillis = 60_000)
        agg.add(sample(90_000, ScreenSnapshot.UNLOCKED, "com.a", AppCategory.WORK))
        agg.add(sample(80_000, ScreenSnapshot.UNLOCKED, "com.b", AppCategory.WORK))

        assertEquals(1, agg.size())
        assertEquals("com.a", agg.snapshot().single().packageName)
    }

    @Test
    fun `超出窗口的样本被裁掉`() {
        val agg = ActivityAggregator(windowMillis = 60_000)
        agg.add(sample(0, ScreenSnapshot.UNLOCKED, "com.old", AppCategory.WORK))
        agg.add(sample(50_000, ScreenSnapshot.UNLOCKED, "com.a", AppCategory.WORK))

        val summary = agg.summary(nowMillis = 100_000)
        // cutoff = 40_000，0ms 的样本已被清掉
        assertTrue(agg.size() <= 2)
        assertEquals("com.a", summary.dominantPackage)
    }

    @Test
    fun `样本数超过上限时丢最旧的`() {
        val agg = ActivityAggregator(windowMillis = 1_000_000, maxSamples = 3)
        repeat(5) { i -> agg.add(sample(i * 1_000L, ScreenSnapshot.UNLOCKED, "com.a", AppCategory.WORK)) }
        assertEquals(3, agg.size())
    }
}