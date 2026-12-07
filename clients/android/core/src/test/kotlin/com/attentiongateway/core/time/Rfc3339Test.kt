package com.attentiongateway.core.time

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class Rfc3339Test {

    @Test
    fun `毫秒为零时输出不带小数`() {
        assertEquals("1970-01-01T00:00:00Z", Rfc3339.fromMillis(0))
        assertEquals("2026-12-06T12:00:00Z", Rfc3339.fromMillis(1_796_558_400_000))
    }

    @Test
    fun `往返解析不丢毫秒`() {
        val millis = 1_796_558_400_123
        assertEquals(millis, Rfc3339.parseMillis(Rfc3339.fromMillis(millis)))
    }

    @Test
    fun `带时区偏移的写法也能解析`() {
        assertEquals(
            Rfc3339.parseMillis("2026-12-06T12:00:00Z"),
            Rfc3339.parseMillis("2026-12-06T20:00:00+08:00"),
        )
    }

    @Test
    fun `非法输入返回 null 而不是 1970`() {
        assertNull(Rfc3339.parseMillis(""))
        assertNull(Rfc3339.parseMillis(null))
        assertNull(Rfc3339.parseMillis("昨天下午"))
        assertNull(Rfc3339.parseMillis("2026-13-45T99:00:00Z"))
    }
}