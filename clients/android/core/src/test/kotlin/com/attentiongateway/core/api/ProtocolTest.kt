package com.attentiongateway.core.api

import com.attentiongateway.core.json.AgwJson
import com.attentiongateway.core.model.AppCategory
import com.attentiongateway.core.model.NotificationAck
import com.attentiongateway.core.model.AckAction
import com.attentiongateway.core.model.PendingNotification
import com.attentiongateway.core.model.RawSignal
import com.attentiongateway.core.model.SignalPayload
import java.io.File
import java.time.Instant
import java.time.ZoneId
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Assume.assumeTrue
import org.junit.Test
import kotlinx.serialization.builtins.ListSerializer

class ProtocolTest {

    private fun signal(id: String = "dev-1") = RawSignal(
        deviceId = id,
        observedAt = "2026-12-06T12:00:00Z",
        signals = SignalPayload(
            screenLocked = false,
            screenOn = true,
            idleSeconds = 3,
            inputActive = true,
            foregroundApp = "com.tencent.mm",
            foregroundCategory = AppCategory.COMMUNICATION,
        ),
    )

    @Test
    fun `单条信号发单个对象`() {
        val body = SignalBatcher.bodyFor(listOf(signal()))
        assertTrue("应该是对象: $body", body.trimStart().startsWith("{"))
        assertTrue(body.contains("\"deviceId\":\"dev-1\""))
        assertTrue(body.contains("\"platform\":\"android\""))
        assertTrue(body.contains("\"foregroundCategory\":\"communication\""))
        assertTrue(body.contains("\"observedAt\":\"2026-12-06T12:00:00Z\""))
    }

    @Test
    fun `多条信号发数组`() {
        val body = SignalBatcher.bodyFor(listOf(signal("a"), signal("b")))
        assertTrue("应该是数组: $body", body.trimStart().startsWith("["))
        val decoded = AgwJson.decodeFromString(ListSerializer(RawSignal.serializer()), body)
        assertEquals(2, decoded.size)
    }

    @Test
    fun `包装形状可以切换`() {
        val body = SignalBatcher.bodyFor(listOf(signal()), SignalBatchShape.WRAPPED)
        assertTrue(body.startsWith("{\"signals\":["))
    }

    @Test
    fun `空批次直接拒绝而不是发空包`() {
        try {
            SignalBatcher.bodyFor(emptyList())
            fail("应当抛异常")
        } catch (e: IllegalArgumentException) {
            assertEquals("不能发送空批次", e.message)
        }
    }

    @Test
    fun `信号 JSON 序列化后能还原`() {
        val original = signal()
        val decoded = AgwJson.decodeFromString(RawSignal.serializer(), original.toJson())
        assertEquals(original, decoded)
    }

    @Test
    fun `未知字段不影响解析`() {
        val json = """{"id":"n1","title":"你好","body":"","priority":"urgent","deadline":"whatever"}"""
        val list = PendingNotificationsParser.parse("[$json]")
        assertEquals(1, list.size)
        assertEquals("你好", list.single().title)
    }

    @Test
    fun `pending 响应支持裸数组`() {
        val list = PendingNotificationsParser.parse("""[{"id":"n1","title":"a"},{"id":"n2","title":"b"}]""")
        assertEquals(listOf("n1", "n2"), list.map { it.id })
    }

    @Test
    fun `pending 响应支持 notifications 包装`() {
        val list = PendingNotificationsParser.parse("""{"notifications":[{"id":"n1","title":"a"}]}""")
        assertEquals(1, list.size)
    }

    @Test
    fun `pending 响应支持 data 包装`() {
        val list = PendingNotificationsParser.parse("""{"data":[{"id":"n1","title":"a"}]}""")
        assertEquals(1, list.size)
    }

    @Test
    fun `pending 响应支持单条对象`() {
        val list = PendingNotificationsParser.parse("""{"id":"n1","title":"a"}""")
        assertEquals(1, list.size)
    }

    @Test
    fun `通知 UTC 跨天跨月时间解析成正确瞬时`() {
        val list = PendingNotificationsParser.parse(
            """{"notifications":[{"id":"n-time","title":"a","deliverAfter":"2026-12-31T15:59:59Z","expiresAt":"2027-01-31T15:59:59Z","createdAt":"2026-12-31T15:59:59Z"}]}""",
        )
        val n = list.single()
        assertEquals(1_798_732_799_000, n.deliverAfterMillis)
        assertEquals(1_801_411_199_000, n.expiresAtMillis)
        assertEquals(1_798_732_799_000, n.createdAtMillis)
    }

    @Test
    fun `真实 server 时间响应用生产模型解析成正确本地时间`() {
        val fixture = System.getenv("AGW_TIME_FIXTURE")
        assumeTrue("fixture only exists when scripts/time-e2e.ps1 runs", fixture != null)
        val expectedExpiresMillis = System.getenv("AGW_TIME_EXPECT_EXPIRES_MS")!!.toLong()
        val expectedLocal = System.getenv("AGW_TIME_EXPECT_LOCAL")!!

        val n = AgwJson.decodeFromString(PendingNotification.serializer(), File(fixture).readText())
        assertEquals(expectedExpiresMillis, n.expiresAtMillis!!.toLong())
        val local = Instant.ofEpochMilli(n.expiresAtMillis!!)
            .atZone(ZoneId.of("Asia/Shanghai"))
            .toLocalDateTime()
            .toString()
            .replace('T', ' ')
        assertEquals(expectedLocal, local)
    }

    @Test
    fun `空响应体返回空列表`() {
        assertTrue(PendingNotificationsParser.parse("").isEmpty())
        assertTrue(PendingNotificationsParser.parse("   ").isEmpty())
    }

    @Test
    fun `非法 JSON 抛契约异常`() {
        try {
            PendingNotificationsParser.parse("<html>502 Bad Gateway</html>")
            fail("应当抛 AgwContractException")
        } catch (e: AgwContractException) {
            assertTrue(e.message!!.contains("JSON"))
        }
    }

    @Test
    fun `数组里的坏元素被跳过而不是整批失败`() {
        val list = PendingNotificationsParser.parse("""[{"id":"n1","title":"ok"},{"title":"no id"},42]""")
        assertEquals(1, list.size)
        assertEquals("n1", list.single().id)
    }

    @Test
    fun `ack 报文包含必要字段`() {
        val ack = NotificationAck(
            notificationId = "n1",
            deviceId = "dev-1",
            action = AckAction.DELIVERED,
            at = "2026-12-06T12:00:00Z",
        )
        val json = ack.toJson()
        assertTrue(json.contains("\"notificationId\":\"n1\""))
        assertTrue(json.contains("\"state\":\"delivered\""))
        assertTrue(json.contains("\"deviceId\":\"dev-1\""))
        assertTrue("error 为 null 时不应出现", !json.contains("error"))
    }

    @Test
    fun `旧版 action ack 仍能解码`() {
        val legacy = """{"notificationId":"n1","deviceId":"dev-1","action":"dismissed","at":"2026-12-06T12:00:00Z"}"""
        val decoded = AgwJson.decodeFromString(NotificationAck.serializer(), legacy)
        assertEquals(AckAction.DISMISSED, decoded.action)
    }

    @Test
    fun `端点路径与架构文档一致`() {
        assertEquals("/api/v1/signals", ApiPaths.SIGNALS)
        assertEquals("/api/v1/notifications/pending?deviceId=dev-1", ApiPaths.pendingNotifications("dev-1"))
        assertEquals("/api/v1/notifications/pending?deviceId=dev-1&limit=5", ApiPaths.pendingNotifications("dev-1", 5))
        assertEquals("/api/v1/notifications/n1/ack", ApiPaths.notificationAck("n1"))
    }
}
