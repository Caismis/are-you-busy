package com.attentiongateway.core.api

/**
 * 客户端用到的 HTTP 端点。路径严格对齐 docs/ARCHITECTURE.md「客户端 ↔ Server（HTTP REST）」。
 *
 * 认证：单用户自托管，bearer token（服务端来自 `AGW_TOKEN` 环境变量）。
 * 客户端在设置页填 token，加在 `Authorization: Bearer <token>` 头里。
 */
object ApiPaths {
    const val SIGNALS = "/api/v1/signals"
    const val STATUS = "/api/v1/status"

    /**
     * 健康检查，**免认证**（server 的 `GET /healthz` 不在 auth 中间件后面）。
     * 「测试连接」先打这个确认 server 活着，再带 token 打 [STATUS] 确认鉴权正常——
     * 两步分开才能区分「连不上」「连上了但 token 不对」。
     */
    const val HEALTHZ = "/healthz"

    fun pendingNotifications(deviceId: String, limit: Int? = null): String {
        val base = "/api/v1/notifications/pending?deviceId=" + encodeQuery(deviceId)
        return if (limit == null) base else "$base&limit=${limit.coerceIn(1, 100)}"
    }

    fun notificationAck(notificationId: String): String =
        "/api/v1/notifications/" + encodePathSegment(notificationId) + "/ack"

    /** 最小化 query 编码：deviceId 是我们自己生成的（字母数字和短横线），不引入额外依赖。 */
    internal fun encodeQuery(value: String): String = value
        .map { ch -> if (ch.isLetterOrDigit() || ch == '-' || ch == '_' || ch == '.' || ch == '~') ch else '+' }
        .joinToString("")

    /** 路径段编码：id 是 UUID，理论上不需要转义，但别赌 server 的实现。 */
    internal fun encodePathSegment(value: String): String =
        encodeQuery(value)
}
