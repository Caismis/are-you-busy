package com.attentiongateway.android.data

import org.junit.Assert.assertEquals
import org.junit.Test

/**
 * 服务器地址归一化。看起来是小事，但用户手填 `192.168.1.2:8080` 是常态，
 * 少补 `http://` 的话 OkHttp 会直接抛 IllegalArgumentException，
 * 表现成「一直上报失败」——这种坑值得一条测试。
 */
class SettingsUrlTest {

    @Test
    fun `没有 scheme 时补 http`() {
        assertEquals("http://192.168.1.2:8080", Settings.normalizeBaseUrl("192.168.1.2:8080"))
        assertEquals("http://gateway.lan", Settings.normalizeBaseUrl("gateway.lan"))
    }

    @Test
    fun `已有的 scheme 保持不变`() {
        assertEquals("http://192.168.1.2:8080", Settings.normalizeBaseUrl("http://192.168.1.2:8080"))
        assertEquals("https://gateway.example.com", Settings.normalizeBaseUrl("https://gateway.example.com"))
    }

    @Test
    fun `去掉首尾空格和末尾斜杠`() {
        assertEquals("http://192.168.1.2:8080", Settings.normalizeBaseUrl("  http://192.168.1.2:8080/  "))
        assertEquals("https://a.b.c", Settings.normalizeBaseUrl("https://a.b.c///"))
    }

    @Test
    fun `空白输入回退到默认地址`() {
        assertEquals(Settings.normalizeBaseUrl("  "), Settings.normalizeBaseUrl(""))
    }
}