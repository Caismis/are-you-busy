package com.attentiongateway.core.api

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import java.net.ConnectException
import java.net.SocketTimeoutException
import java.net.UnknownHostException
import javax.net.ssl.SSLHandshakeException

class GatewayErrorTest {

    @Test
    fun `DNS failure maps to DNS kind`() {
        assertEquals(GatewayErrorKind.DNS, GatewayErrorClassifier.fromThrowable(UnknownHostException("gw.local")))
    }

    @Test
    fun `connection refused maps separately from generic network`() {
        assertEquals(
            GatewayErrorKind.CONNECTION_REFUSED,
            GatewayErrorClassifier.fromThrowable(ConnectException("Connection refused")),
        )
    }

    @Test
    fun `timeout nested in cause chain maps to timeout`() {
        val wrapped = RuntimeException("outer", SocketTimeoutException("read timed out"))
        assertEquals(GatewayErrorKind.TIMEOUT, GatewayErrorClassifier.fromThrowable(wrapped))
    }

    @Test
    fun `TLS handshake failure maps to TLS`() {
        assertEquals(GatewayErrorKind.TLS, GatewayErrorClassifier.fromThrowable(SSLHandshakeException("certificate unknown")))
    }

    @Test
    fun `HTTP 401 and 403 map to unauthorized`() {
        assertEquals(GatewayErrorKind.UNAUTHORIZED, GatewayErrorClassifier.fromHttpStatus(401))
        assertEquals(GatewayErrorKind.UNAUTHORIZED, GatewayErrorClassifier.fromHttpStatus(403))
    }

    @Test
    fun `HTTP timeout statuses map to timeout`() {
        assertEquals(GatewayErrorKind.TIMEOUT, GatewayErrorClassifier.fromHttpStatus(408))
        assertEquals(GatewayErrorKind.TIMEOUT, GatewayErrorClassifier.fromHttpStatus(504))
    }

    @Test
    fun `storage error code beats generic server error`() {
        val body = """{"error":{"code":"storage_unavailable","message":"database unavailable"}}"""
        assertEquals("storage_unavailable", GatewayErrorClassifier.serverCode(body))
        assertEquals(GatewayErrorKind.STORAGE, GatewayErrorClassifier.fromHttpStatus(503, GatewayErrorClassifier.serverCode(body)))
    }

    @Test
    fun `ordinary 500 maps to server and malformed body has no server code`() {
        assertEquals(GatewayErrorKind.SERVER, GatewayErrorClassifier.fromHttpStatus(500))
        assertNull(GatewayErrorClassifier.serverCode("not json"))
    }
}
