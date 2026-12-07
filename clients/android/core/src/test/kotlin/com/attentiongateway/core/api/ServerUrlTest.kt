package com.attentiongateway.core.api

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ServerUrlTest {

    @Test
    fun `没有 scheme 时补 http`() {
        assertEquals("http://192.168.1.2:8080", ServerUrl.normalize("192.168.1.2:8080", ""))
        assertEquals("http://gateway.lan", ServerUrl.normalize("gateway.lan", ""))
    }

    @Test
    fun `已有 scheme 保持不变`() {
        assertEquals("http://a.b:8080", ServerUrl.normalize("http://a.b:8080", ""))
        assertEquals("https://gateway.example.com", ServerUrl.normalize("https://gateway.example.com", ""))
    }

    @Test
    fun `去掉空白和末尾斜杠`() {
        assertEquals("http://a.b:8080", ServerUrl.normalize("  http://a.b:8080/  ", ""))
        assertEquals("https://a.b.c", ServerUrl.normalize("https://a.b.c///", ""))
    }

    @Test
    fun `空输入回退到默认地址`() {
        assertEquals("http://default:8080", ServerUrl.normalize("", "http://default:8080"))
        assertEquals("http://default:8080", ServerUrl.normalize(null, "http://default:8080"))
        assertEquals("http://default:8080", ServerUrl.normalize("   ", "http://default:8080"))
    }

    @Test
    fun `空地址被判定为 EMPTY`() {
        assertEquals(UrlProblem.EMPTY, ServerUrl.validate(""))
        assertEquals(UrlProblem.EMPTY, ServerUrl.validate("   "))
        assertEquals(UrlProblem.EMPTY, ServerUrl.validate(null))
    }

    @Test
    fun `正常地址校验通过`() {
        assertNull(ServerUrl.validate("http://192.168.1.2:8080"))
        assertNull(ServerUrl.validate("192.168.1.2:8080"))
        assertNull(ServerUrl.validate("https://gateway.example.com"))
        assertNull(ServerUrl.validate("http://gateway.lan/api"))
        assertNull(ServerUrl.validate("http://192.168.1.2:8080/"))
    }

    @Test
    fun `非 http 协议被拒绝`() {
        assertEquals(UrlProblem.UNSUPPORTED_SCHEME, ServerUrl.validate("ftp://a.b"))
        // 注意：没有 scheme 的会被 normalize 补成 http，所以这条只能靠显式别的 scheme 触发
        assertEquals(UrlProblem.UNSUPPORTED_SCHEME, ServerUrl.validate("ws://a.b:8080"))
    }

    @Test
    fun `只有 scheme 没有主机名被拒绝`() {
        assertEquals(UrlProblem.NO_HOST, ServerUrl.validate("http://"))
        assertEquals(UrlProblem.NO_HOST, ServerUrl.validate("http:///path"))
    }

    @Test
    fun `端口不是数字被拒绝`() {
        assertEquals(UrlProblem.BAD_PORT, ServerUrl.validate("http://a.b:abc"))
        assertEquals(UrlProblem.BAD_PORT, ServerUrl.validate("http://a.b:"))
    }

    @Test
    fun `端口越界被拒绝`() {
        assertEquals(UrlProblem.BAD_PORT, ServerUrl.validate("http://a.b:0"))
        assertEquals(UrlProblem.BAD_PORT, ServerUrl.validate("http://a.b:70000"))
    }

    @Test
    fun `测试连接的归因顺序：地址问题优先于网络问题`() {
        val result = ConnectionTestResult(urlProblem = UrlProblem.NO_HOST)
        assertEquals(ConnectionSummary.BAD_URL, result.summary)
        assertTrue(!result.ok)
    }

    @Test
    fun `healthz 失败时归因为 HEALTH_FAILED`() {
        val result = ConnectionTestResult(
            health = ProbeResult(httpStatus = null, latencyMillis = 30, error = ProbeError.Network("refused")),
        )
        assertEquals(ConnectionSummary.HEALTH_FAILED, result.summary)
        assertTrue(!result.ok)
    }

    @Test
    fun `healthz 返回非 200 也归因为 HEALTH_FAILED`() {
        val result = ConnectionTestResult(
            health = ProbeResult(httpStatus = 502, latencyMillis = 12, error = ProbeError.HttpStatus(502)),
        )
        assertEquals(ConnectionSummary.HEALTH_FAILED, result.summary)
    }

    @Test
    fun `token 错误单独归因为 UNAUTHORIZED`() {
        val result = ConnectionTestResult(
            health = ProbeResult(200, 10, null),
            status = ProbeResult(401, 15, ProbeError.Unauthorized(401)),
        )
        assertEquals(ConnectionSummary.UNAUTHORIZED, result.summary)
        assertTrue(!result.ok)
    }

    @Test
    fun `status 返回其它错误码归因为 STATUS_BAD_STATUS`() {
        val result = ConnectionTestResult(
            health = ProbeResult(200, 10, null),
            status = ProbeResult(500, 20, ProbeError.HttpStatus(500)),
        )
        assertEquals(ConnectionSummary.STATUS_BAD_STATUS, result.summary)
    }

    @Test
    fun `两步都成功才算通`() {
        val result = ConnectionTestResult(
            health = ProbeResult(200, 12, null),
            status = ProbeResult(200, 34, null),
        )
        assertTrue(result.ok)
        assertEquals(ConnectionSummary.OK, result.summary)
    }

    @Test
    fun `只测了 healthz 不算通过`() {
        val result = ConnectionTestResult(health = ProbeResult(200, 12, null))
        assertTrue(!result.ok)
        assertEquals(ConnectionSummary.STATUS_NOT_RUN, result.summary)
    }

    @Test
    fun `还没测时归因为 NOT_RUN`() {
        assertEquals(ConnectionSummary.NOT_RUN, ConnectionTestResult().summary)
    }

    @Test
    fun `超时和网络错误是不同类型`() {
        val timeout: ProbeError = ProbeError.Timeout(10_000)
        val network: ProbeError = ProbeError.Network("unreachable")
        assertTrue(timeout is ProbeError.Timeout)
        assertTrue(network is ProbeError.Network)
        assertTrue(timeout !is ProbeError.Network)
    }
}