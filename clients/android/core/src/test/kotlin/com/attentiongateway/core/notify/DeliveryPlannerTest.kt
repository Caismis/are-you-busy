package com.attentiongateway.core.notify

import com.attentiongateway.core.model.AckAction
import com.attentiongateway.core.model.NotificationAck
import com.attentiongateway.core.model.NotificationPriority
import com.attentiongateway.core.model.PendingNotification
import com.attentiongateway.core.outbox.OutboxItem
import com.attentiongateway.core.outbox.OutboxKind
import com.attentiongateway.core.time.Rfc3339
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class DeliveryPlannerTest {

    private val now = 1_000_000L

    private fun notification(
        id: String,
        priority: String = "normal",
        expiresAt: Long? = null,
        deliverAfter: Long? = null,
        createdAt: Long = 100_000,
    ) = PendingNotification(
        id = id,
        title = "title-$id",
        body = "body",
        priority = priority,
        expiresAt = expiresAt?.let { Rfc3339.fromMillis(it) },
        deliverAfter = deliverAfter?.let { Rfc3339.fromMillis(it) },
        createdAt = Rfc3339.fromMillis(createdAt),
    )

    @Test
    fun `按优先级排序 urgent 在前`() {
        val plan = DeliveryPlanner.plan(
            nowMillis = now,
            pending = listOf(
                notification("n-low", priority = "low"),
                notification("n-urgent", priority = "urgent"),
                notification("n-high", priority = "high"),
            ),
            alreadyDelivered = emptySet(),
        )
        assertEquals(listOf("n-urgent", "n-high", "n-low"), plan.toShow.map { it.notification.id })
    }

    @Test
    fun `过期通知不展示而是标记为过期`() {
        val plan = DeliveryPlanner.plan(
            nowMillis = now,
            pending = listOf(notification("n-old", expiresAt = now - 1_000)),
            alreadyDelivered = emptySet(),
        )
        assertTrue(plan.toShow.isEmpty())
        assertEquals(listOf("n-old"), plan.expired.map { it.id })
    }

    @Test
    fun `已投递的通知即使过期也不再回过期回执`() {
        val plan = DeliveryPlanner.plan(
            nowMillis = now,
            pending = listOf(notification("n-1", expiresAt = now - 1_000)),
            alreadyDelivered = setOf("n-1"),
        )
        assertTrue("已投递的不应再判过期", plan.expired.isEmpty())
        assertEquals(listOf("n-1"), plan.alreadyDelivered.map { it.id })
    }

    @Test
    fun `未到投递时间的通知先压着`() {
        val plan = DeliveryPlanner.plan(
            nowMillis = now,
            pending = listOf(notification("n-later", deliverAfter = now + 60_000)),
            alreadyDelivered = emptySet(),
        )
        assertTrue(plan.toShow.isEmpty())
        assertEquals(listOf("n-later"), plan.deferred.map { it.id })
    }

    @Test
    fun `已投递过的通知不重复弹`() {
        val plan = DeliveryPlanner.plan(
            nowMillis = now,
            pending = listOf(notification("n-1")),
            alreadyDelivered = setOf("n-1"),
        )
        assertTrue(plan.toShow.isEmpty())
        assertEquals(listOf("n-1"), plan.alreadyDelivered.map { it.id })
    }

    @Test
    fun `同一批里的重复 id 只算一次`() {
        val plan = DeliveryPlanner.plan(
            nowMillis = now,
            pending = listOf(notification("n-1"), notification("n-1", priority = "urgent")),
            alreadyDelivered = emptySet(),
        )
        assertEquals(1, plan.toShow.size)
        assertEquals("n-1", plan.toShow.single().notification.id)
    }

    @Test
    fun `每轮展示条数受限`() {
        val plan = DeliveryPlanner.plan(
            nowMillis = now,
            pending = (1..10).map { notification("n-$it") },
            alreadyDelivered = emptySet(),
            maxPerCycle = 3,
        )
        assertEquals(3, plan.toShow.size)
    }

    @Test
    fun `优先级映射到对应通道`() {
        assertEquals(NotificationChannels.URGENT.id, NotificationChannels.forPriority(NotificationPriority.URGENT).id)
        assertEquals(NotificationChannels.HIGH.id, NotificationChannels.forPriority(NotificationPriority.HIGH).id)
        assertEquals(NotificationChannels.NORMAL.id, NotificationChannels.forPriority(NotificationPriority.NORMAL).id)
        assertEquals(NotificationChannels.LOW.id, NotificationChannels.forPriority(NotificationPriority.LOW).id)
        // 未知优先级退化成 normal，不崩
        assertEquals("agw_default", NotificationChannels.forPriority(NotificationPriority.fromWire("bogus")).id)
    }

    @Test
    fun `低优先级通道是静默的`() {
        val low = NotificationChannels.forPriority(NotificationPriority.LOW)
        assertEquals(false, low.playSound)
        assertEquals(false, low.vibrate)
        assertTrue(NotificationChannels.URGENT.playSound)
    }

    @Test
    fun `空 id 的通知被忽略`() {
        val plan = DeliveryPlanner.plan(
            nowMillis = now,
            pending = listOf(PendingNotification(id = "", title = "x")),
            alreadyDelivered = emptySet(),
        )
        assertTrue(plan.isEmpty)
    }

    @Test
    fun `未送达的用户终态 ACK 会抑制租约重投`() {
        fun ackItem(id: String, action: AckAction, payload: String? = null) = OutboxItem(
            id = "item-$id-${action.wire}",
            kind = OutboxKind.ACK,
            createdAtMillis = now,
            payload = payload ?: NotificationAck(id, "device-1", action, Rfc3339.fromMillis(now)).toJson(),
        )
        val legacyDismissed = """{"notificationId":"n-legacy","deviceId":"device-1","action":"dismissed","at":"${Rfc3339.fromMillis(now)}"}"""
        val items = listOf(
            ackItem("n-dismissed", AckAction.DISMISSED),
            ackItem("n-read", AckAction.READ),
            ackItem("n-legacy", AckAction.DISMISSED, legacyDismissed),
            ackItem("n-delivered", AckAction.DELIVERED),
            ackItem("n-failed", AckAction.FAILED),
            OutboxItem("signal-1", OutboxKind.SIGNAL, now, "{}"),
            OutboxItem("bad-ack", OutboxKind.ACK, now, "{broken"),
        )

        val terminalIds = pendingTerminalUserAcks(items).keys
        assertEquals(setOf("n-dismissed", "n-read", "n-legacy"), terminalIds)

        val serverPending = listOf(
            notification("n-dismissed"),
            notification("n-read"),
            notification("n-legacy"),
            notification("n-delivered"),
            notification("n-failed"),
        )
        val visiblePending = serverPending.filterNot { it.id in terminalIds }
        val plan = DeliveryPlanner.plan(nowMillis = now, pending = visiblePending, alreadyDelivered = emptySet())
        assertEquals(listOf("n-delivered", "n-failed"), plan.toShow.map { it.notification.id })
    }


    @Test
    fun `重投抑制优先使用用户终态动作`() {
        val suppression = redeliverySuppressionIds(
            persistedDelivered = setOf("n-dismissed", "n-read"),
            terminalUserActionIds = setOf("n-dismissed", "n-read"),
            activeNotificationTags = emptySet(),
        )
        val plan = DeliveryPlanner.plan(
            nowMillis = now,
            pending = listOf(notification("n-dismissed"), notification("n-read")),
            alreadyDelivered = suppression,
        )
        assertTrue(plan.toShow.isEmpty())
        assertEquals(listOf("n-dismissed", "n-read"), plan.alreadyDelivered.map { it.id })
    }


    @Test
    fun `用户终态动作在 delivered 缓存淘汰后仍抑制同一 id`() {
        val suppression = redeliverySuppressionIds(
            persistedDelivered = emptySet(),
            terminalUserActionIds = setOf("n-evicted-terminal"),
            activeNotificationTags = emptySet(),
        )
        val plan = DeliveryPlanner.plan(
            nowMillis = now,
            pending = listOf(notification("n-evicted-terminal")),
            alreadyDelivered = suppression,
        )
        assertTrue(plan.toShow.isEmpty())
        assertEquals(listOf("n-evicted-terminal"), plan.alreadyDelivered.map { it.id })
    }

    @Test
    fun `仅 delivered 且通知栏活着才抑制重投`() {
        val activeSuppression = redeliverySuppressionIds(
            persistedDelivered = setOf("n-active"),
            terminalUserActionIds = emptySet(),
            activeNotificationTags = setOf("n-active"),
        )
        val activePlan = DeliveryPlanner.plan(
            nowMillis = now,
            pending = listOf(notification("n-active")),
            alreadyDelivered = activeSuppression,
        )
        assertTrue(activePlan.toShow.isEmpty())
        assertEquals(listOf("n-active"), activePlan.alreadyDelivered.map { it.id })

        val inactiveSuppression = redeliverySuppressionIds(
            persistedDelivered = setOf("n-inactive"),
            terminalUserActionIds = emptySet(),
            activeNotificationTags = emptySet(),
        )
        val inactivePlan = DeliveryPlanner.plan(
            nowMillis = now,
            pending = listOf(notification("n-inactive")),
            alreadyDelivered = inactiveSuppression,
        )
        assertEquals(listOf("n-inactive"), inactivePlan.toShow.map { it.notification.id })
    }

    @Test
    fun `通知栏状态读取失败时保守使用完整持久化缓存`() {
        val suppression = redeliverySuppressionIds(
            persistedDelivered = setOf("n-unknown-active-state"),
            terminalUserActionIds = emptySet(),
            activeNotificationTags = null,
        )
        val plan = DeliveryPlanner.plan(
            nowMillis = now,
            pending = listOf(notification("n-unknown-active-state")),
            alreadyDelivered = suppression,
        )
        assertTrue(plan.toShow.isEmpty())
        assertEquals(listOf("n-unknown-active-state"), plan.alreadyDelivered.map { it.id })
    }

    @Test
    fun `已投递缓存按容量淘汰最旧的`() {
        val cache = DeliveredIdCache(capacity = 3)
        cache.markDelivered("a")
        cache.markDelivered("b")
        cache.markDelivered("c")
        cache.markDelivered("d")

        assertEquals(3, cache.size())
        assertTrue(!cache.contains("a"))
        assertTrue(cache.contains("d"))
    }

    @Test
    fun `重复标记不会让缓存变大`() {
        val cache = DeliveredIdCache(capacity = 3)
        cache.markDelivered("a")
        cache.markDelivered("a")
        assertEquals(1, cache.size())
    }
}