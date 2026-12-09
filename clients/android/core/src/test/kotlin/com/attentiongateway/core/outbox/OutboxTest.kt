package com.attentiongateway.core.outbox

import com.attentiongateway.core.json.AgwJson
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class OutboxTest {

    private var seq = 0

    private fun outbox(
        maxItems: Int = 1000,
        ttlMillis: Long = 72L * 60 * 60 * 1000,
        maxBatchSignals: Int = 20,
        maxBatchAcks: Int = 20,
    ) = Outbox(
        maxItems = maxItems,
        ttlMillis = ttlMillis,
        maxBatchSignals = maxBatchSignals,
        maxBatchAcks = maxBatchAcks,
        backoff = Backoff(jitterRatio = 0.0),
        idGenerator = { "id-${seq++}" },
    )

    @Test
    fun `入队后能整批取出并清空`() {
        val q = outbox()
        q.enqueueSignal("""{"a":1}""", 1_000)
        q.enqueueSignal("""{"a":2}""", 2_000)
        q.enqueueAck("""{"ack":1}""", "ack:n1:delivered", 3_000)

        val batch = q.readyBatch(10_000)
        assertNotNull(batch)
        assertEquals(2, batch!!.signals.size)
        assertEquals(1, batch.acks.size)

        q.onSuccess(batch.allIds, 10_000)
        assertEquals(0, q.size())
        assertNull(q.readyBatch(10_000))
    }

    @Test
    fun `失败后保留数据并进入退避窗口`() {
        val q = outbox()
        q.enqueueSignal("""{"a":1}""", 1_000)
        val batch = q.readyBatch(5_000)!!
        q.onFailure(batch.allIds, "connection refused", 5_000)

        assertEquals(1, q.size())
        assertEquals(1, q.consecutiveFailures())
        assertTrue("应该有退避时间", q.nextAttemptAtMillis() > 5_000)
        // 退避窗口内不能再取
        assertNull(q.readyBatch(5_100))
        // 过了退避时间可以重试，条目还在且 attempts 已累加
        val retry = q.readyBatch(60_000)
        assertNotNull(retry)
        assertEquals(1, retry!!.signals.single().attempts)
        assertEquals("connection refused", retry.signals.single().lastError?.take("connection refused".length))
    }

    @Test
    fun `恢复事件可提前重试但不清失败计数`() {
        val q = outbox()
        q.enqueueSignal("""{"a":1}""", 1_000)
        q.onFailure(q.readyBatch(5_000)!!.allIds, "network down", 5_000)
        assertNull(q.readyBatch(5_100))

        q.retryNow(5_100)

        assertNotNull(q.readyBatch(5_100))
        assertEquals(1, q.consecutiveFailures())
    }

    @Test
    fun `成功一次后失败计数清零`() {
        val q = outbox()
        q.enqueueSignal("""{}""", 1_000)
        q.onFailure(q.readyBatch(1_000)!!.allIds, "boom", 1_000)
        assertEquals(1, q.consecutiveFailures())

        q.onSuccess(q.readyBatch(100_000)!!.allIds, 100_000)
        assertEquals(0, q.consecutiveFailures())
    }

    @Test
    fun `超过 TTL 的条目被清理`() {
        val q = outbox(ttlMillis = 60_000)
        q.enqueueSignal("""{"old":true}""", 0)
        q.enqueueSignal("""{"new":true}""", 50_000)

        val purged = q.purgeExpired(65_000)
        assertEquals(1, purged)
        assertEquals(1, q.size())
        assertEquals("""{"new":true}""", q.items().single().payload)
    }

    @Test
    fun `超过容量时丢最旧的`() {
        val q = outbox(maxItems = 3)
        repeat(5) { i -> q.enqueueSignal("""{"i":$i}""", i.toLong()) }

        assertEquals(3, q.size())
        assertEquals(listOf("""{"i":2}""", """{"i":3}""", """{"i":4}"""), q.items().map { it.payload })
    }

    @Test
    fun `相同去重键的 ack 只保留一条`() {
        val q = outbox()
        q.enqueueAck("""{"ack":1}""", "ack:n1:delivered", 1_000)
        q.enqueueAck("""{"ack":1-again}""", "ack:n1:delivered", 2_000)

        assertEquals(1, q.size())
        assertEquals("""{"ack":1}""", q.items().single().payload)
    }

    @Test
    fun `信号批次受条数上限约束`() {
        val q = outbox(maxBatchSignals = 2)
        repeat(5) { i -> q.enqueueSignal("""{"i":$i}""", i.toLong()) }

        val batch = q.readyBatch(10_000)!!
        assertEquals(2, batch.signals.size)
        assertEquals(5, q.size()) // 取走一批不等于删除
    }

    @Test
    fun `快照可以序列化并恢复`() {
        val q = outbox()
        q.enqueueSignal("""{"a":1}""", 1_000)
        q.onFailure(q.readyBatch(2_000)!!.allIds, "net down", 2_000)

        val json = AgwJson.encodeToString(OutboxSnapshot.serializer(), q.snapshot())
        val restored = AgwJson.decodeFromString(OutboxSnapshot.serializer(), json)
        val q2 = Outbox(backoff = Backoff(jitterRatio = 0.0), snapshot = restored)

        assertEquals(1, q2.size())
        assertEquals(1, q2.consecutiveFailures())
        assertEquals(q.nextAttemptAtMillis(), q2.nextAttemptAtMillis())
        assertNull(q2.readyBatch(2_100))
    }

    @Test
    fun `清空后什么都不剩`() {
        val q = outbox()
        q.enqueueSignal("""{}""", 1_000)
        q.clear()
        assertEquals(0, q.size())
        assertNull(q.readyBatch(2_000))
    }
}