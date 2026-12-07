package com.attentiongateway.android.keepalive

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 厂商识别与指引的纯逻辑测试。
 *
 * 这个文件刻意不 import 任何 android.*，所以在普通 JVM 上就能跑（不需要 Robolectric）。
 */
class OemGuideTest {

    @Test
    fun `小米和红米识别为同一套指引`() {
        assertEquals("xiaomi", OemGuide.profileFor("Xiaomi").key)
        assertEquals("xiaomi", OemGuide.profileFor("Redmi", "POCO").key)
        assertEquals("xiaomi", OemGuide.profileFor("xiaomi", "Redmi").key)
    }

    @Test
    fun `华为和荣耀共用指引`() {
        assertEquals("huawei", OemGuide.profileFor("HUAWEI").key)
        assertEquals("huawei", OemGuide.profileFor("HONOR").key)
    }

    @Test
    fun `OPPO realme 一加共用指引`() {
        assertEquals("oppo", OemGuide.profileFor("OPPO").key)
        assertEquals("oppo", OemGuide.profileFor("realme").key)
        assertEquals("oppo", OemGuide.profileFor("OnePlus").key)
    }

    @Test
    fun `vivo 和 iQOO 共用指引`() {
        assertEquals("vivo", OemGuide.profileFor("vivo").key)
        assertEquals("vivo", OemGuide.profileFor("iQOO").key)
    }

    @Test
    fun `认不出的厂商退回通用指引`() {
        assertEquals("generic", OemGuide.profileFor("Google").key)
        assertEquals("generic", OemGuide.profileFor(null).key)
    }

    @Test
    fun `每家推荐的厂商都有自启动入口候选`() {
        for (key in listOf("xiaomi", "huawei", "oppo", "vivo")) {
            val profile = OemGuide.byKey(key)
            assertTrue("$key 缺少自启动入口", profile.autostartComponents.isNotEmpty())
        }
    }

    @Test
    fun `每家都有可读的文字步骤作为兜底`() {
        for (profile in OemGuide.all) {
            assertTrue("${profile.key} 没有文字步骤", profile.steps.isNotEmpty())
            assertTrue("${profile.key} 名称是空的", profile.displayName.isNotBlank())
        }
    }

    @Test
    fun `通用指引不假装能跳到厂商页面`() {
        assertFalse(OemGuide.byKey("generic").autostartComponents.isNotEmpty())
    }

    @Test
    fun `未知 key 退回通用指引`() {
        assertEquals("generic", OemGuide.byKey("nokia").key)
    }
}