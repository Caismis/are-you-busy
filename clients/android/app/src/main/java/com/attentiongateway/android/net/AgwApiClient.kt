package com.attentiongateway.android.net

import android.util.Log
import com.attentiongateway.android.data.Settings
import com.attentiongateway.core.api.AgwContractException
import com.attentiongateway.core.api.ApiPaths
import com.attentiongateway.core.api.DeviceContributionLookup
import com.attentiongateway.core.api.PendingNotificationsParser
import com.attentiongateway.core.api.PresenceContributionParser
import com.attentiongateway.core.api.SignalBatcher
import com.attentiongateway.core.model.NotificationAck
import com.attentiongateway.core.model.PendingNotification
import com.attentiongateway.core.model.RawSignal
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.io.IOException
import java.util.concurrent.TimeUnit

/** HTTP 调用的三种结局。刻意不抛异常：调用方（服务）需要按类型决定「重试」还是「丢弃」。 */
sealed class ApiResult<out T> {
    data class Ok<T>(val value: T) : ApiResult<T>()

    /** 网络层失败（断网、超时、DNS）。**可重试**。 */
    data class NetworkError(val message: String) : ApiResult<Nothing>()

    /** server 返回了非 2xx。4xx 通常是配置/协议错误，重试没意义；5xx 可重试。 */
    data class HttpError(val code: Int, val body: String) : ApiResult<Nothing>()

    /** 响应能拿到但不是合法契约（例如代理返回 HTML）。**不可重试**，记日志丢弃。 */
    data class ContractError(val message: String) : ApiResult<Nothing>()
}

/**
 * attention-gateway server 的 HTTP 客户端。
 *
 * 协议来源：docs/ARCHITECTURE.md「客户端 ↔ Server（HTTP REST）」，端点定义在 core 的 [ApiPaths]。
 * 认证用 bearer token（单用户自托管，不是多租户）。
 *
 * 连接/读取超时给得保守（10s/15s）：手机常在弱网，太长会拖住心跳循环，
 * 太短会把慢一点的局域网 server 判成失败。超时后队列会退避重试，不会丢数据。
 */
class AgwApiClient(
    private val settings: Settings,
    httpClient: OkHttpClient? = null,
) {
    private val client: OkHttpClient = httpClient ?: OkHttpClient.Builder()
        .connectTimeout(10, TimeUnit.SECONDS)
        .readTimeout(15, TimeUnit.SECONDS)
        .writeTimeout(15, TimeUnit.SECONDS)
        .retryOnConnectionFailure(true)
        .build()

    /**
     * 上报原始信号。
     *
     * 报文形状：1 条发单个对象、多条发数组（见 [SignalBatcher] 的注释，这里依赖 server 支持批量）。
     * 返回 2xx 即成功。
     */
    suspend fun uploadSignals(signals: List<RawSignal>): ApiResult<Unit> = withContext(Dispatchers.IO) {
        if (signals.isEmpty()) return@withContext ApiResult.Ok(Unit)
        val body = try {
            SignalBatcher.bodyFor(signals)
        } catch (e: IllegalArgumentException) {
            return@withContext ApiResult.ContractError(e.message.orEmpty())
        }
        post(ApiPaths.SIGNALS, body)
    }

    /**
     * 拉取本设备的待投递通知。
     * `GET /api/v1/notifications/pending?deviceId=` —— deviceId 是客户端首次安装时生成的稳定 id。
     *
     * [limit] 必须传给 server：server 会把本次返回的通知立即标为 delivered，
     * 如果 server 返回得比客户端准备展示得多，超出的部分会在没有任何展示或回执的情况下丢失。
     */
    suspend fun fetchPendingNotifications(limit: Int? = null): ApiResult<List<PendingNotification>> =
        withContext(Dispatchers.IO) {
            val request = newRequest(ApiPaths.pendingNotifications(settings.deviceId, limit)).get().build()
            try {
                client.newCall(request).execute().use { response ->
                    val text = response.body?.string().orEmpty()
                    if (!response.isSuccessful) {
                        ApiResult.HttpError(response.code, text.take(500))
                    } else {
                        try {
                            ApiResult.Ok(PendingNotificationsParser.parse(text))
                        } catch (e: AgwContractException) {
                            ApiResult.ContractError(e.message.orEmpty())
                        }
                    }
                }
            } catch (e: IOException) {
                ApiResult.NetworkError(e.message ?: e.javaClass.simpleName)
            }
        }

    /**
     * 读取当前 status 并提取本设备在 presence 融合里的真实贡献。
     * `GET /api/v1/status` 是只读接口；旧 server 没有 additive 字段时返回 `supported=false`，不是错误。
     */
    suspend fun fetchOwnPresenceContribution(): ApiResult<DeviceContributionLookup> = withContext(Dispatchers.IO) {
        val request = newRequest(ApiPaths.STATUS).get().build()
        try {
            client.newCall(request).execute().use { response ->
                val text = response.body?.string().orEmpty()
                if (!response.isSuccessful) {
                    ApiResult.HttpError(response.code, text.take(500))
                } else {
                    try {
                        ApiResult.Ok(PresenceContributionParser.parseForDevice(text, settings.deviceId))
                    } catch (e: AgwContractException) {
                        ApiResult.ContractError(e.message.orEmpty())
                    }
                }
            }
        } catch (e: IOException) {
            ApiResult.NetworkError(e.message ?: e.javaClass.simpleName)
        }
    }

    /** 上报投递结果。`POST /api/v1/notifications/{id}/ack`。 */
    suspend fun ack(ack: NotificationAck): ApiResult<Unit> = withContext(Dispatchers.IO) {
        post(ApiPaths.notificationAck(ack.notificationId), ack.toJson())
    }

    private fun post(path: String, bodyJson: String): ApiResult<Unit> {
        val request = newRequest(path)
            .post(bodyJson.toRequestBody(JSON_MEDIA))
            .build()
        return try {
            client.newCall(request).execute().use { response ->
                val text = response.body?.string().orEmpty()
                if (response.isSuccessful) ApiResult.Ok(Unit)
                else ApiResult.HttpError(response.code, text.take(500))
            }
        } catch (e: IOException) {
            Log.w(TAG, "请求失败: $path", e)
            ApiResult.NetworkError(e.message ?: e.javaClass.simpleName)
        }
    }

    private fun newRequest(path: String): Request.Builder {
        val builder = Request.Builder().url(settings.serverUrl + path)
        val token = settings.token
        if (token.isNotBlank()) builder.header("Authorization", "Bearer $token")
        return builder
    }

    companion object {
        private const val TAG = "AgwApi"
        private val JSON_MEDIA = "application/json; charset=utf-8".toMediaType()
    }
}