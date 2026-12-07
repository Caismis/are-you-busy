package com.attentiongateway.core.classify

import com.attentiongateway.core.model.AppCategory
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AppClassifierTest {

    private val classifier = AppClassifier.DEFAULT

    @Test
    fun `微信归为通信`() {
        val result = classifier.classify("com.tencent.mm")
        assertEquals(AppCategory.COMMUNICATION, result.category)
        assertTrue(result.isKnown)
    }

    @Test
    fun `抖音归为娱乐`() {
        assertEquals(AppCategory.ENTERTAINMENT, classifier.classify("com.ss.android.ugc.aweme").category)
    }

    @Test
    fun `Word 归为工作`() {
        assertEquals(AppCategory.WORK, classifier.classify("com.microsoft.office.word").category)
    }

    @Test
    fun `未知包名退化为 other 而不是猜测`() {
        val result = classifier.classify("com.some.unknown.app")
        assertEquals(AppCategory.OTHER, result.category)
        assertNull(result.matchedRule)
        assertFalse(result.isKnown)
    }

    @Test
    fun `拿不到包名时返回 unknown`() {
        val result = classifier.classify(null)
        assertNull(result.packageName)
        assertEquals(AppCategory.OTHER, result.category)
    }

    @Test
    fun `前缀规则覆盖一系列游戏`() {
        assertEquals(AppCategory.ENTERTAINMENT, classifier.classify("com.tencent.tmgp.speedmobile").category)
    }

    @Test
    fun `包含规则只做兜底`() {
        assertEquals(AppCategory.ENTERTAINMENT, classifier.classify("com.indie.coolgame").category)
        assertEquals(AppCategory.COMMUNICATION, classifier.classify("org.example.mailclient").category)
    }

    @Test
    fun `用户覆盖优先于内置规则`() {
        val custom = AppClassifier(overrides = mapOf("com.tencent.mm" to AppCategory.WORK))
        assertEquals(AppCategory.WORK, custom.classify("com.tencent.mm").category)
        // 未覆盖的仍然走内置规则
        assertEquals(AppCategory.ENTERTAINMENT, custom.classify("com.ss.android.ugc.aweme").category)
    }

    @Test
    fun `包名大小写和空格被归一化`() {
        assertEquals(AppCategory.COMMUNICATION, classifier.classify("  COM.Tencent.MM ").category)
    }

    @Test
    fun `本应用自己归为 other`() {
        assertTrue(classifier.isSelfApp("com.attentiongateway.android"))
        assertEquals(AppCategory.OTHER, classifier.classify("com.attentiongateway.android").category)
    }

    @Test
    fun `只有 Activity 名时能反查包名`() {
        val result = classifier.classify(packageName = null, activityName = "com.tencent.mm.ui.LauncherUI")
        assertEquals("com.tencent.mm", result.packageName)
        assertEquals(AppCategory.COMMUNICATION, result.category)
    }

    @Test
    fun `自定义规则表可以完全替换内置表`() {
        val custom = AppClassifier(rules = listOf(CategoryRule(MatchKind.EXACT, "com.foo", AppCategory.WORK)))
        assertEquals(AppCategory.WORK, custom.classify("com.foo").category)
        // 内置规则不再生效
        assertEquals(AppCategory.OTHER, custom.classify("com.tencent.mm").category)
    }
}