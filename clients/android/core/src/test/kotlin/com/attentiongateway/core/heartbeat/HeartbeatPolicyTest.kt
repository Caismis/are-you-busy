package com.attentiongateway.core.heartbeat

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class HeartbeatPolicyTest {

    private val noJitterConfig = HeartbeatConfig(
        unlockedMillis = 20_000,
        lockedMillis = 60_000,
        screenOffMillis = 300_000,
        jitterRatio = 0.0,
    )
    private val policy = HeartbeatPolicy(noJitterConfig)

    @Test
    fun `亮屏解锁是高频档`() {
        assertEquals(20_000L, policy.baseIntervalMillis(ScreenSnapshot.UNLOCKED))
    }

    @Test
    fun `锁屏界面亮着是中频档`() {
        assertEquals(60_000L, policy.baseIntervalMillis(ScreenSnapshot.LOCKED_SCREEN_ON))
    }

    @Test
    fun `熄屏是低频档`() {
        assertEquals(300_000L, policy.baseIntervalMillis(ScreenSnapshot.SCREEN_OFF))
    }

    @Test
    fun `状态未知时按锁屏处理`() {
        assertEquals(60_000L, policy.baseIntervalMillis(null))
    }

    @Test
    fun `同一应用连续使用超过阈值后降频`() {
        val shortUse = policy.baseIntervalMillis(ScreenSnapshot.UNLOCKED, foregroundDurationMillis = 60_000)
        val longUse = policy.baseIntervalMillis(ScreenSnapshot.UNLOCKED, foregroundDurationMillis = 11 * 60_000L)
        assertEquals(20_000L, shortUse)
        assertEquals(40_000L, longUse)
    }

    @Test
    fun `失败时取基准间隔和退避的较大值`() {
        assertEquals(15_000L, policy.failureBackoffMillis(1))
        // 基准 20s 比退避 15s 长，所以第一次失败仍按 20s 走
        assertEquals(20_000L, policy.nextDelayMillis(ScreenSnapshot.UNLOCKED, null, consecutiveFailures = 1))
        // 第二次失败退避 30s，已经超过亮屏基准，开始真正降频
        assertEquals(30_000L, policy.nextDelayMillis(ScreenSnapshot.UNLOCKED, null, consecutiveFailures = 2))
        val delay = policy.nextDelayMillis(ScreenSnapshot.UNLOCKED, null, consecutiveFailures = 3)
        assertTrue("连续失败后应明显降频，实际 $delay", delay >= 60_000)
    }

    @Test
    fun `退避指数增长并封顶`() {
        assertEquals(15_000L, policy.failureBackoffMillis(1))
        assertEquals(30_000L, policy.failureBackoffMillis(2))
        assertEquals(60_000L, policy.failureBackoffMillis(3))
        assertEquals(300_000L, policy.failureBackoffMillis(8))
        assertEquals(300_000L, policy.failureBackoffMillis(50))
    }

    @Test
    fun `连续失败时取退避和基准的较大值`() {
        val delay = policy.nextDelayMillis(ScreenSnapshot.SCREEN_OFF, null, consecutiveFailures = 3)
        assertEquals(300_000L, delay) // 熄屏基准 300s 比退避 60s 大
    }

    @Test
    fun `延迟被夹在最小最大之间`() {
        val tiny = HeartbeatPolicy(
            HeartbeatConfig(unlockedMillis = 100, lockedMillis = 100, screenOffMillis = 100, jitterRatio = 0.0),
        )
        assertEquals(tiny.config().minMillis, tiny.nextDelayMillis(ScreenSnapshot.UNLOCKED, null, 0))

        val huge = HeartbeatPolicy(
            HeartbeatConfig(unlockedMillis = 10_000_000, lockedMillis = 10_000_000, screenOffMillis = 10_000_000, jitterRatio = 0.0),
        )
        assertEquals(huge.config().maxMillis, huge.nextDelayMillis(ScreenSnapshot.UNLOCKED, null, 0))
    }

    @Test
    fun `抖动幅度不超过配置比例`() {
        val jittered = HeartbeatPolicy(HeartbeatConfig(unlockedMillis = 20_000, jitterRatio = 0.1))
        repeat(200) {
            val delay = jittered.nextDelayMillis(ScreenSnapshot.UNLOCKED, null, 0)
            assertTrue("抖动越界: $delay", delay in 18_000..22_000)
        }
    }
}