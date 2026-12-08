package com.attentiongateway.android

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import javax.xml.parsers.DocumentBuilderFactory

/**
 * 中英文资源的键名一致性检查。
 *
 * 为什么需要这个测试：`values/strings.xml` 是默认（英文），`values-zh/strings.xml` 是中文。
 * 如果中文里少一个键，Android 会**静默回退到英文**——不会报错，但用户会看到一句英文混在中文界面里。
 * lint 的 MissingTranslation 能查一部分，但它依赖 Gradle 的 lint 任务；
 * 这个测试更直接：读两个 XML 文件比对键集合。
 *
 * 同时校验：中英文的占位符（`%1$s` 这种）必须完全一致，否则运行时会抛
 * IllegalFormatException 或者显示错位——这类 bug 只在特定语言下才炸，最难查。
 */
class StringResourceParityTest {

    private val baseDir = File("src/main/res")

    private fun parseKeys(file: File): Map<String, String> {
        val factory = DocumentBuilderFactory.newInstance()
        val doc = factory.newDocumentBuilder().parse(file)
        val root = doc.documentElement
        val out = mutableMapOf<String, String>()
        val nodes = root.childNodes
        for (i in 0 until nodes.length) {
            val node = nodes.item(i)
            if (node.nodeType != org.w3c.dom.Node.ELEMENT_NODE) continue
            val el = node as org.w3c.dom.Element
            val name = el.getAttribute("name")
            if (name.isNullOrBlank()) continue
            val text = when (el.tagName) {
                "string" -> el.textContent
                "string-array" -> {
                    val items = el.getElementsByTagName("item")
                    (0 until items.length).joinToString("\u0000") { items.item(it).textContent }
                }
                else -> continue
            }
            out[name] = text
        }
        return out
    }

    private fun enKeys() = parseKeys(File(baseDir, "values/strings.xml"))
    private fun zhKeys() = parseKeys(File(baseDir, "values-zh/strings.xml"))

    @Test
    fun `中英文资源键集合完全一致`() {
        val en = enKeys().keys
        val zh = zhKeys().keys

        val missingInZh = (en - zh).sorted()
        val missingInEn = (zh - en).sorted()

        assertTrue("中文缺少这些键（会回退成英文）：$missingInZh", missingInZh.isEmpty())
        assertTrue("英文缺少这些键：$missingInEn", missingInEn.isEmpty())
        assertEquals("键数量应一致", en.size, zh.size)
    }

    @Test
    fun `占位符在中英文里完全一致`() {
        val en = enKeys()
        val zh = zhKeys()
        val placeholder = Regex("%(\\d+\\$)?[sd]")

        for ((key, enText) in en) {
            val zhText = zh[key] ?: continue
            val enArgs = placeholder.findAll(enText).map { it.value }.sorted().toList()
            val zhArgs = placeholder.findAll(zhText).map { it.value }.sorted().toList()
            assertEquals("键 `$key` 的占位符不一致：en=$enArgs zh=$zhArgs", enArgs, zhArgs)
        }
    }

    @Test
    fun `英文资源里没有残留的中文`() {
        val cjk = Regex("[\\u4e00-\\u9fff]")
        // 语言菜单里「简体中文」必须用中文自称——这是通行做法，用户得能在看不懂当前语言时认出来。
        // 除此之外英文资源里不该出现任何中文。
        val allowed = setOf("language_chinese")
        val offenders = enKeys()
            .filterKeys { it !in allowed }
            .filterValues { cjk.containsMatchIn(it) }
            .keys
        assertTrue("这些英文键里还有中文：$offenders", offenders.isEmpty())
    }

    @Test
    fun `中文资源确实被翻译了而不是复制英文`() {
        // 只抽查几个核心文案：如果中文文件是英文的拷贝，说明漏翻了
        val zh = zhKeys()
        // 这些是主界面最核心的文案，改名/重排后仍要抽查它们确实翻译过
        val mustDiffer = listOf(
            "status_collecting", "group_collection", "collection_toggle_title",
            "screen_locked", "keepalive_battery_title", "action_test_connection",
        )
        val en = enKeys()
        for (key in mustDiffer) {
            assertTrue("$key 在中文里应该和英文不同", en[key] != zh[key])
        }
    }
}