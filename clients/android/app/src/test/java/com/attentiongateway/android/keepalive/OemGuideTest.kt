package com.attentiongateway.android.keepalive

import com.attentiongateway.android.R
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 厂商识别与指引结构的测试。
 *
 * 文案已经挪进资源文件（`values/` 英文、`values-zh/` 中文），这里只验证**结构**：
 * 识别是否正确、每套指引是否都带了可用的资源 id 和自启动入口候选。
 * 真正的文案由 lint 的 MissingTranslation 检查兜底（`:app:lintDebug` 会跑）。
 *
 * 这个文件刻意不 import 任何 android.*，也不调用 Context.getString，
 * 所以在普通 JVM 上就能跑（不需要 Robolectric）。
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
    fun `三星单独一套`() {
        assertEquals("samsung", OemGuide.profileFor("samsung").key)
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
            profile.autostartComponents.forEach { spec ->
                assertTrue("$key 的包名为空", spec.packageName.isNotBlank())
                assertTrue("$key 的类名为空", spec.className.isNotBlank())
            }
        }
    }

    @Test
    fun `已知的分版包名入口都在候选表里`() {
        val huawei = OemGuide.byKey("huawei").autostartComponents
        assertTrue(
            "荣耀独立后的 hihonor systemmanager 入口缺失",
            huawei.any { it.packageName == "com.hihonor.systemmanager" },
        )

        val oppo = OemGuide.byKey("oppo").autostartComponents
        assertTrue(
            "ColorOS 12+ 的 oplus safe 入口缺失",
            oppo.any { it.packageName == "com.oplus.safe" },
        )
        assertTrue(
            "realme security 入口缺失",
            oppo.any { it.packageName == "com.realme.security" },
        )
        assertTrue(
            "旧 OxygenOS 的 oneplus security 入口缺失",
            oppo.any { it.packageName == "com.oneplus.security" },
        )
    }

    @Test
    fun `每套指引都指向非空的文案资源`() {
        for (profile in OemGuide.all) {
            assertNotEquals("${profile.key} 的厂商名为空资源", 0, profile.nameRes)
            assertNotEquals("${profile.key} 的步骤为空资源", 0, profile.stepRes)
            assertNotEquals("${profile.key} 的坑为空资源", 0, profile.noteRes)
        }
    }

    @Test
    fun `每家的资源 id 互不重复`() {
        val nameIds = OemGuide.all.map { it.nameRes }
        assertEquals("厂商名资源 id 有重复", nameIds.size, nameIds.toSet().size)
        val stepIds = OemGuide.all.map { it.stepRes }
        assertEquals("步骤资源 id 有重复", stepIds.size, stepIds.toSet().size)
    }

    @Test
    fun `通用指引不假装能跳到厂商页面`() {
        assertFalse(OemGuide.byKey("generic").autostartComponents.isNotEmpty())
    }

    @Test
    fun `未知 key 退回通用指引`() {
        assertEquals("generic", OemGuide.byKey("nokia").key)
    }

    @Test
    fun `资源 id 指向的是真实存在的资源`() {
        // 只是防止重构时把某个 id 删掉后忘记改这里：值为 0 说明资源不存在
        assertTrue(OemGuide.byKey("xiaomi").nameRes == R.string.oem_xiaomi)
        assertTrue(OemGuide.byKey("generic").stepRes == R.array.oem_generic_steps)
    }
}