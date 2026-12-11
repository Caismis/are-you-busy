package com.attentiongateway.core.api

import java.net.ConnectException
import java.net.NoRouteToHostException
import java.net.SocketTimeoutException
import java.net.UnknownHostException
import javax.net.ssl.SSLException

/**
 * 跨端统一的网关错误语义。三端各自做 i18n，但 kind 的用户含义与下一步必须一致。
 * 对照表见 docs/ERROR_COPY.md。
 */
enum class GatewayErrorKind {
    BAD_URL,
    DNS,
    CONNECTION_REFUSED,
    TIMEOUT,
    UNAUTHORIZED,
    TLS,
    SERVER,
    STORAGE,
    NETWORK,
    CONTRACT,
}

object GatewayErrorClassifier {

    /** 从异常链分类网络/TLS/超时错误；无法识别时保守归为 NETWORK。 */
    fun fromThrowable(error: Throwable): GatewayErrorKind {
        var cur: Throwable? = error
        while (cur != null) {
            when (cur) {
                is UnknownHostException -> return GatewayErrorKind.DNS
                is SocketTimeoutException -> return GatewayErrorKind.TIMEOUT
                is SSLException -> return GatewayErrorKind.TLS
                is NoRouteToHostException -> return GatewayErrorKind.NETWORK
                is ConnectException -> {
                    val msg = cur.message.orEmpty().lowercase()
                    return if ("refused" in msg || "econnrefused" in msg) {
                        GatewayErrorKind.CONNECTION_REFUSED
                    } else {
                        GatewayErrorKind.NETWORK
                    }
                }
            }
            cur = cur.cause
        }
        return GatewayErrorKind.NETWORK
    }

    /** server 错误信封里的 machine-readable code；非 JSON/不是信封时返回 null。 */
    fun serverCode(body: String?): String? {
        if (body.isNullOrBlank()) return null
        val match = Regex("\\\"code\\\"\\s*:\\s*\\\"([^\\\"]+)\\\"").find(body)
        return match?.groupValues?.get(1)
    }

    fun fromHttpStatus(status: Int, serverCode: String? = null): GatewayErrorKind = when {
        status == 401 || status == 403 -> GatewayErrorKind.UNAUTHORIZED
        serverCode == "storage_unavailable" -> GatewayErrorKind.STORAGE
        status == 408 || status == 504 -> GatewayErrorKind.TIMEOUT
        status >= 500 -> GatewayErrorKind.SERVER
        else -> GatewayErrorKind.CONTRACT
    }
}
