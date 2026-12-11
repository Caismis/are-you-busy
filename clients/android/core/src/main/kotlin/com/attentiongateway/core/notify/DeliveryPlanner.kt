package com.attentiongateway.core.notify

import com.attentiongateway.core.json.AgwJson
import com.attentiongateway.core.model.AckAction
import com.attentiongateway.core.model.NotificationAck
import com.attentiongateway.core.model.NotificationPriority
import com.attentiongateway.core.model.PendingNotification
import com.attentiongateway.core.outbox.OutboxItem
import com.attentiongateway.core.outbox.OutboxKind

/**
 * 通知重要性，数值对齐 Android 的 NotificationManager.IMPORTANCE_*。
 * core 不 import android.*，所以这里用一套自己的枚举，由 :app 映射回系统常量
 * （见 NotificationChannels.kt 的 adapter）。
 */
enum class AppImportance(val androidLevel: Int) {
    MIN(1),
    LOW(2),
    DEFAULT(3),
    HIGH(4),
}

/** 一个通知通道的定义。通道在 app 启动时先创建，之后不能改重要性——所以这里要一次定准。 */
data class NotificationChannelSpec(
    val id: String,
    val name: String,
    val description: String,
    val importance: AppImportance,
    val playSound: Boolean,
    val vibrate: Boolean,
    /** 是否尝试绕过勿扰。需要用户单独授权，拿不到就退化成普通通知，不报错。 */
    val bypassDnd: Boolean,
)

/**
 * 四个优先级对应的四个通道。
 *
 * 为什么分通道而不是一个通道：重要性一旦创建就不能改，而 `urgent`（Agent 在等审批）
 * 和 `low`（可以稍后再看的资讯）必须有不同的打扰强度；分通道后用户还能在系统设置里逐档静音。
 */
object NotificationChannels {
    val URGENT = NotificationChannelSpec(
        id = "agw_urgent",
        name = "紧急 · Agent 等待审批",
        description = "Agent 卡住等你的决定，或服务本身故障。会响铃并震动。",
        importance = AppImportance.HIGH,
        playSound = true,
        vibrate = true,
        bypassDnd = false,
    )
    val HIGH = NotificationChannelSpec(
        id = "agw_high",
        name = "重要",
        description = "高优先级任务完成通知。",
        importance = AppImportance.HIGH,
        playSound = true,
        vibrate = true,
        bypassDnd = false,
    )
    val NORMAL = NotificationChannelSpec(
        id = "agw_default",
        name = "一般",
        description = "普通任务完成通知。",
        importance = AppImportance.DEFAULT,
        playSound = true,
        vibrate = false,
        bypassDnd = false,
    )
    val LOW = NotificationChannelSpec(
        id = "agw_low",
        name = "低优先级 · 静默",
        description = "可以稍后看的通知，不响铃。",
        importance = AppImportance.LOW,
        playSound = false,
        vibrate = false,
        bypassDnd = false,
    )

    val all: List<NotificationChannelSpec> = listOf(URGENT, HIGH, NORMAL, LOW)

    fun forPriority(priority: NotificationPriority): NotificationChannelSpec = when (priority) {
        NotificationPriority.URGENT -> URGENT
        NotificationPriority.HIGH -> HIGH
        NotificationPriority.NORMAL -> NORMAL
        NotificationPriority.LOW -> LOW
    }
}

/** 一条准备弹给用户的通知。 */
data class ShowRequest(
    val notification: PendingNotification,
    val channel: NotificationChannelSpec,
)

/**
 * 一轮拉取的处理结果。
 *
 * 拆成四类而不是直接「展示/丢弃」，是因为每一类要发给 server 的回执不一样：
 * 展示 → delivered；过期 → failed(expired)；已投递过 → 不重弹，但仍要补 delivered ACK。
 */
data class DeliveryPlan(
    val toShow: List<ShowRequest> = emptyList(),
    val expired: List<PendingNotification> = emptyList(),
    val deferred: List<PendingNotification> = emptyList(),
    val alreadyDelivered: List<PendingNotification> = emptyList(),
) {
    val isEmpty: Boolean
        get() = toShow.isEmpty() && expired.isEmpty() && deferred.isEmpty() && alreadyDelivered.isEmpty()
}

/**
 * 待投递通知的筛选与排序（纯逻辑）。
 *
 * 客户端的职责边界：**只做「能不能现在弹」的机械判断**，不做「用户忙不忙」的业务判断——
 * 后者是 server 的事，server 已经用 deliveryPolicy / deliverAfter / expiresAt 表达了它的决定。
 * 客户端再自作主张延迟投递，就会和 server 的调度打架。
 */
object DeliveryPlanner {
    /** 一轮最多弹几条。拉取 pending 时也必须用同一个上限，否则 server 会把未展示的通知标成 delivered。 */
    const val DEFAULT_MAX_PER_CYCLE = 5

    /**
     * @param nowMillis 当前时间
     * @param pending server 返回的待投递列表（可能乱序）
     * @param alreadyDelivered 调用方判定应视为已展示的通知 id（用于幂等，防重复弹；调用方仍应补确认回执）
     * @param maxPerCycle 一次最多弹几条，避免恢复网络时一次糊用户一屏
     */
    fun plan(
        nowMillis: Long,
        pending: List<PendingNotification>,
        alreadyDelivered: Set<String>,
        maxPerCycle: Int = DEFAULT_MAX_PER_CYCLE,
    ): DeliveryPlan {
        if (pending.isEmpty()) return DeliveryPlan()

        val deduped = LinkedHashMap<String, PendingNotification>()
        for (n in pending) {
            if (n.id.isBlank()) continue
            deduped.putIfAbsent(n.id, n)
        }

        val expired = ArrayList<PendingNotification>()
        val deferred = ArrayList<PendingNotification>()
        val already = ArrayList<PendingNotification>()
        val candidates = ArrayList<PendingNotification>()

        for (n in deduped.values) {
            val expiresAt = n.expiresAtMillis
            val deliverAfter = n.deliverAfterMillis
            when {
                // 先判「已投递」：已经弹给用户的通知，过期后不该再回一条「过期」回执
                alreadyDelivered.contains(n.id) -> already += n
                expiresAt != null && nowMillis >= expiresAt -> expired += n
                deliverAfter != null && nowMillis < deliverAfter -> deferred += n
                else -> candidates += n
            }
        }

        val ordered = candidates.sortedWith(
            compareByDescending<PendingNotification> { it.priorityValue.rank }
                .thenBy { it.createdAtMillis ?: Long.MAX_VALUE }
                .thenBy { it.id },
        )

        val limit = maxPerCycle.coerceAtLeast(1)
        val toShow = ordered.take(limit).map { ShowRequest(it, NotificationChannels.forPriority(it.priorityValue)) }

        // 纯逻辑里不 sleep：多条通知之间的间隔由 app 层调度器控制（见 NotificationPoller）。
        return DeliveryPlan(
            toShow = toShow,
            expired = expired,
            deferred = deferred,
            alreadyDelivered = already,
        )
    }
}

/**
 * 本地已经记录 `read`/`dismissed`、但还在 outbox 里等待上传的用户终态动作。
 *
 * 同一个 id 可能先有 read、后有 dismissed；dismissed 是更强的终态，合并时优先保留。
 */
fun pendingTerminalUserAcks(items: List<OutboxItem>): Map<String, AckAction> {
    val actions = mutableMapOf<String, AckAction>()
    for (item in items) {
        if (item.kind != OutboxKind.ACK) continue
        val ack = runCatching { AgwJson.decodeFromString(NotificationAck.serializer(), item.payload) }.getOrNull() ?: continue
        if ((ack.action == AckAction.READ || ack.action == AckAction.DISMISSED) && ack.notificationId.isNotBlank()) {
            val existing = actions[ack.notificationId]
            if (existing != AckAction.DISMISSED) actions[ack.notificationId] = ack.action
        }
    }
    return actions
}

/**
 * 计算本轮 server 重投里哪些 id 应该按「已处理/已展示」抑制。
 *
 * 证据优先级：
 * 1. 用户已经 read/dismissed：无论通知栏是否还活着都 suppress，并应由调用方补发同一个终态 ACK；
 * 2. 只有 delivered 证据：通知栏仍活着才 suppress；force-stop 清空通知栏时要恢复展示一次；
 * 3. activeNotificationTags 为 null 表示系统状态读取失败，不是「没有活通知」；此时保守使用完整持久化缓存，
 *    宁可补确认，也不能把用户已看过的通知全弹一遍。
 */
fun redeliverySuppressionIds(
    persistedDelivered: Set<String>,
    terminalUserActionIds: Set<String>,
    activeNotificationTags: Set<String>?,
): Set<String> {
    val deliveredSuppression = if (activeNotificationTags == null) {
        persistedDelivered
    } else {
        persistedDelivered.intersect(activeNotificationTags)
    }
    return terminalUserActionIds + deliveredSuppression
}

/**
 * 已投递 id 的有限集合（LRU 淘汰）。
 *
 * 作用只有一个：server 可能在 ack 到达前重发同一条通知，客户端不能重复弹。
 * 容量有限，所以老 id 会被挤掉——挤掉之后重发会再弹一次，可以接受
 * （server 端也有自己去重，双保险，不需要客户端无限保留）。
 */
class DeliveredIdCache(private val capacity: Int = 512) {
    private val ids = LinkedHashSet<String>()

    fun contains(id: String): Boolean = ids.contains(id)

    fun markDelivered(id: String) {
        if (id.isBlank()) return
        ids.remove(id)
        ids.add(id)
        while (ids.size > capacity) {
            val oldest = ids.firstOrNull() ?: break
            ids.remove(oldest)
        }
    }

    fun snapshot(): Set<String> = ids.toSet()

    fun restore(stored: Collection<String>) {
        ids.clear()
        stored.forEach { markDelivered(it) }
    }

    fun size(): Int = ids.size
}