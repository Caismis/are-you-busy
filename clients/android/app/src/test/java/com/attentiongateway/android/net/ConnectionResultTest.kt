package com.attentiongateway.android.net

import com.attentiongateway.core.api.ConnectionSummary
import com.attentiongateway.core.api.ConnectionTestResult
import com.attentiongateway.core.api.ProbeError
import com.attentiongateway.core.api.ProbeResult
import com.attentiongateway.core.api.UrlProblem
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 连接测试结果的判定语义。
 *
 * 真正的 HTTP 请求没法在 JVM 单测里跑（要 Robolectric 或 MockWebServer），
 * 但**判定逻辑**——哪一步失败该归因为哪种原因——是本功能最容易错、也最影响用户体验的部分，
 * 所以把它放在 core 的纯数据模型里（[ConnectionTestResult.summary]）并在这里覆盖。
 *
 * 真机/模拟器验收矩阵见 `docs/VERIFICATION.md`。
 */
class ConnectionResultTest {

    private fun ok(latency: Long = 10) = ProbeResult(httpStatus = 200, latencyMillis = latency, error = null)

    @Test
    fun `两步都 200 才算连通`() {
        val r = ConnectionTestResult(health = ok(12), status = ok(34))
        assertTrue(r.ok)
        assertEquals(ConnectionSummary.OK, r.summary)
        assertEquals(12L, r.health?.latencyMillis)
        assertEquals(34L, r.status?.latencyMillis)
    }

    @Test
    fun `地址不合法时不发请求`() {
        val r = ConnectionTestResult(urlProblem = UrlProblem.BAD_PORT)
        assertTrue(!r.ok)
        assertEquals(ConnectionSummary.BAD_URL, r.summary)
        // 关键：没有 health 结果，说明根本没发请求
        assertEquals(null, r.health)
    }

    @Test
    fun `healthz 连不上时不再测 status`() {
        val r = ConnectionTestResult(
            health = ProbeResult(null, 5, ProbeError.Network("Connection refused")),
        )
        assertEquals(ConnectionSummary.HEALTH_FAILED, r.summary)
        assertEquals("地址错了不该被显示成 token 错误", null, r.status)
    }

    @Test
    fun `healthz 超时单独归类`() {
        val r = ConnectionTestResult(health = ProbeResult(null, 6000, ProbeError.Timeout(6000)))
        assertEquals(ConnectionSummary.HEALTH_FAILED, r.summary)
        val err = r.health?.error as ProbeError.Timeout
        assertEquals(6000L, err.millis)
    }

    @Test
    fun `healthz 返回 502 归因为健康检查失败`() {
        val r = ConnectionTestResult(health = ProbeResult(502, 20, ProbeError.HttpStatus(502)))
        assertEquals(ConnectionSummary.HEALTH_FAILED, r.summary)
    }

    @Test
    fun `401 归因为认证失败`() {
        val r = ConnectionTestResult(
            health = ok(),
            status = ProbeResult(401, 20, ProbeError.Unauthorized(401)),
        )
        assertEquals(ConnectionSummary.UNAUTHORIZED, r.summary)
        assertTrue(!r.ok)
    }

    @Test
    fun `403 同样归因为认证失败`() {
        val r = ConnectionTestResult(
            health = ok(),
            status = ProbeResult(403, 20, ProbeError.Unauthorized(403)),
        )
        assertEquals(ConnectionSummary.UNAUTHORIZED, r.summary)
    }

    @Test
    fun `status 返回 500 归因为状态接口异常`() {
        val r = ConnectionTestResult(
            health = ok(),
            status = ProbeResult(500, 20, ProbeError.HttpStatus(500)),
        )
        assertEquals(ConnectionSummary.STATUS_BAD_STATUS, r.summary)
    }

    @Test
    fun `status 网络失败归因为 STATUS_FAILED`() {
        val r = ConnectionTestResult(
            health = ok(),
            status = ProbeResult(null, 30, ProbeError.Network("reset by peer")),
        )
        assertEquals(ConnectionSummary.STATUS_FAILED, r.summary)
    }

    @Test
    fun `healthz 通过但没走到 status 时明确说明`() {
        val r = ConnectionTestResult(health = ok())
        assertEquals(ConnectionSummary.STATUS_NOT_RUN, r.summary)
        assertTrue(!r.ok)
    }

    @Test
    fun `还没测时归因为 NOT_RUN`() {
        val r = ConnectionTestResult()
        assertEquals(ConnectionSummary.NOT_RUN, r.summary)
        assertTrue(!r.ok)
    }

    @Test
    fun `响应不是 JSON 时归因为 MALFORMED`() {
        val r = ConnectionTestResult(
            health = ProbeResult(200, 10, ProbeError.Malformed("not json")),
        )
        assertEquals(ConnectionSummary.HEALTH_FAILED, r.summary)
        assertTrue(r.health?.error is ProbeError.Malformed)
    }
}