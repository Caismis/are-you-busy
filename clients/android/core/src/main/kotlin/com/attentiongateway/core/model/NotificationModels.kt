package com.attentiongateway.core.model

import com.attentiongateway.core.json.AgwJson
import com.attentiongateway.core.time.Rfc3339
import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonNames

/**
 * 通知优先级，语义见 ARCHITECTURE.md「优先级语义」：
 * `urgent` 专用于「Agent 正在等用户审批」和真实故障，允许打断专注。
 * 客户端**不重新判断**优先级，只按 server 给的值决定通道和提示方式。
 */
@Serializable
enum class NotificationPriority(val wire: String, val rank: Int) {
    @SerialName("urgent")
    URGENT("urgent", 3),

    @SerialName("high")
    HIGH("high", 2),

    @SerialName("normal")
    NORMAL("normal", 1),

    @SerialName("low")
    LOW("low", 0);

    companion object {
        fun fromWire(value: String?): NotificationPriority {
            if (value.isNullOrBlank()) return NORMAL
            val normalized = value.trim().lowercase()
            return entries.firstOrNull { it.wire == normalized } ?: NORMAL
        }
    }
}

/**
 * `GET /api/v1/notifications/pending?deviceId=` 返回的待投递通知。
 *
 * server 当前用 `{"notifications": [...]}` 包装；客户端仍兼容早期/代理可能返回的
 * `[...]` / `{"items": [...]}` / `{"data": [...]}` 等形状，
 * 见 [com.attentiongateway.core.api.PendingNotificationsParser]。
 */
@Serializable
data class PendingNotification(
    val id: String,
    val sourceAgent: String = "",
    val title: String,
    val body: String = "",
    /** 原始字符串，通过 [priorityValue] 转枚举；未知值按 normal 处理。 */
    val priority: String = NotificationPriority.NORMAL.wire,
    /** immediate / next_breakpoint / batch。协议回显字段；客户端不做策略判断，当前仅随模型保留。 */
    val deliveryPolicy: String = "immediate",
    val category: String = "",
    /** 最早投递时间（RFC3339）；null 表示不限制。 */
    val deliverAfter: String? = null,
    /** 过期时间（RFC3339）；null 表示不过期。 */
    val expiresAt: String? = null,
    val createdAt: String? = null,
) {
    val priorityValue: NotificationPriority get() = NotificationPriority.fromWire(priority)

    val deliverAfterMillis: Long? get() = Rfc3339.parseMillis(deliverAfter)
    val expiresAtMillis: Long? get() = Rfc3339.parseMillis(expiresAt)
    val createdAtMillis: Long? get() = Rfc3339.parseMillis(createdAt)

    fun toJson(): String = AgwJson.encodeToString(serializer(), this)
}

/** 投递结果上报的动作类型。 */
@Serializable
enum class AckAction(val wire: String) {
    /** 通知已弹出到系统通知栏 */
    @SerialName("delivered")
    DELIVERED("delivered"),

    /** 用户点开了通知 */
    @SerialName("read")
    READ("read"),

    /** 用户划掉了通知 */
    @SerialName("dismissed")
    DISMISSED("dismissed"),

    /** 客户端本次无法完成投递（过期 / 权限缺失或通知通道不可用）；重复投递仍会补 delivered */
    @SerialName("failed")
    FAILED("failed");

    companion object {
        fun fromWire(value: String?): AckAction =
            entries.firstOrNull { it.wire == value?.trim()?.lowercase() } ?: DELIVERED
    }
}

/**
 * `POST /api/v1/notifications/{id}/ack` 的请求体。
 *
 * server 的契约字段是 `state`（delivered / read / dismissed / failed）。
 * 这里的 `failed` 只是 ACK 结果值，不是 server 的 lifecycle state；
 * server 会据此退回 `queued` 重试，attempts 用尽后才进入 `expired`。
 * `notificationId`、`deviceId` 与 `at` 对 server 是冗余字段，会被忽略；保留它们是因为
 * 客户端 ack 走离线队列重传时需要稳定的关联键和本地发生时间。
 *
 * `@JsonNames("action")` 只用于解码升级前已经落在本地队列里的旧报文；新写出的报文一律是 `state`。
 */
@OptIn(ExperimentalSerializationApi::class)
@Serializable
data class NotificationAck(
    val notificationId: String,
    val deviceId: String,
    @SerialName("state")
    @JsonNames("action")
    val action: AckAction,
    /** RFC3339 UTC，动作发生时刻 */
    val at: String,
    /** 仅 FAILED 时有值，给后端排查用 */
    val error: String? = null,
) {
    fun toJson(): String = AgwJson.encodeToString(serializer(), this)
}
