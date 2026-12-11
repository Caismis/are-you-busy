package com.attentiongateway.android.net

import android.util.Log
import com.attentiongateway.core.api.ApiPaths
import com.attentiongateway.core.api.ConnectionTestResult
import com.attentiongateway.core.api.GatewayErrorClassifier
import com.attentiongateway.core.api.ProbeError
import com.attentiongateway.core.api.ProbeResult
import com.attentiongateway.core.api.ServerUrl
import com.attentiongateway.core.api.UrlProblem
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.Request
import java.io.IOException
import java.net.SocketTimeoutException
import java.util.concurrent.TimeUnit

/**
 * 「测试连接」的实际网络动作。
 *
 * 与 Windows 端语义完全一致（`clients/windows/internal/settings/tester.go`）：
 * 1. `GET /healthz`——**不带 token**，确认 server 活着。这一步失败说明地址错/server 没起/网络不通，
 *    此时不再测第二步，避免把「地址错了」显示成「token 错了」；
 * 2. `GET /api/v1/status`——**带 token**，确认鉴权和 API 正常。401/403 单独归类为「认证失败」。
 *
 * 两步都记录 HTTP 状态码和毫秒延迟。判定逻辑在 core 的 [ConnectionTestResult]（有单测），
 * 这里只负责发请求和把异常翻译成 [ProbeError]。
 *
 * 超时给得比心跳客户端短（6s）：这是用户主动点的按钮，等太久体验差，
 * 而且它的目的就是「快速发现配错了」。
 */
class ConnectionTester(
    private val httpClient: OkHttpClient? = null,
) {
    private val client: OkHttpClient = httpClient ?: OkHttpClient.Builder()
        .connectTimeout(6, TimeUnit.SECONDS)
        .readTimeout(6, TimeUnit.SECONDS)
        .callTimeout(12, TimeUnit.SECONDS)
        .retryOnConnectionFailure(false)
        .build()

    /**
     * 用**待测试的**地址和 token 跑一次完整测试。
     *
     * 注意：参数是显式传入的，不读 [com.attentiongateway.android.data.Settings]。
     * 这样用户在对话框里改了地址、还没保存就能先测一下——这是「测试连接」最有价值的用法。
     */
    suspend fun test(rawUrl: String, rawToken: String): ConnectionTestResult = withContext(Dispatchers.IO) {
        val problem = ServerUrl.validate(rawUrl)
        if (problem != null) return@withContext ConnectionTestResult(urlProblem = problem)

        val base = ServerUrl.normalize(rawUrl, fallback = "")
        if (base.isEmpty()) return@withContext ConnectionTestResult(urlProblem = UrlProblem.EMPTY)

        val health = probe(base + ApiPaths.HEALTHZ, token = null)
        if (!health.isSuccess) {
            return@withContext ConnectionTestResult(health = health)
        }
        val token = rawToken.trim().ifEmpty { null }
        val status = probe(base + ApiPaths.STATUS, token)
        ConnectionTestResult(health = health, status = status)
    }

    /**
     * 发一个 GET，返回状态码与耗时。
     *
     * @param token null 表示**不发送** Authorization 头（healthz 就是这样）。
     *        传空串等同于不发送——server 会明确返回 401，连接测试据此提示凭证问题。
     */
    private fun probe(target: String, token: String?): ProbeResult {
        val builder = Request.Builder()
            .url(target)
            .get()
            .header("Accept", "application/json")
        if (!token.isNullOrBlank()) {
            builder.header("Authorization", "Bearer $token")
        }

        val request = try {
            builder.build()
        } catch (e: IllegalArgumentException) {
            // 地址畸形（例如含非法字符）——归一化没拦住的情况
            return ProbeResult(httpStatus = null, latencyMillis = 0, error = ProbeError.Malformed(e.message.orEmpty()))
        }

        val startedAt = System.nanoTime()
        fun elapsed(): Long = (System.nanoTime() - startedAt) / 1_000_000

        return try {
            client.newCall(request).execute().use { response ->
                val latency = elapsed()
                // 响应体读掉以保证连接复用；只提取 server 错误信封里的机器码，
                // 不把技术细节直接摆到主界面。
                val bodyText = runCatching { response.body?.string() }.getOrNull()
                val serverCode = GatewayErrorClassifier.serverCode(bodyText)
                when {
                    response.isSuccessful -> ProbeResult(response.code, latency, null)
                    response.code == 401 || response.code == 403 ->
                        ProbeResult(response.code, latency, ProbeError.Unauthorized(response.code))
                    else -> ProbeResult(response.code, latency, ProbeError.HttpStatus(response.code, serverCode))
                }
            }
        } catch (e: SocketTimeoutException) {
            Log.d(TAG, "探测超时: $target")
            val latency = elapsed()
            ProbeResult(httpStatus = null, latencyMillis = latency, error = ProbeError.Timeout(latency))
        } catch (e: IOException) {
            Log.d(TAG, "探测失败: $target", e)
            ProbeResult(
                httpStatus = null,
                latencyMillis = elapsed(),
                error = ProbeError.Network(
                    e.message ?: e.javaClass.simpleName,
                    GatewayErrorClassifier.fromThrowable(e),
                ),
            )
        } catch (e: Exception) {
            ProbeResult(
                httpStatus = null,
                latencyMillis = elapsed(),
                error = ProbeError.Network(
                    e.message ?: e.javaClass.simpleName,
                    GatewayErrorClassifier.fromThrowable(e),
                ),
            )
        }
    }

    companion object {
        private const val TAG = "AgwConnTest"
    }
}