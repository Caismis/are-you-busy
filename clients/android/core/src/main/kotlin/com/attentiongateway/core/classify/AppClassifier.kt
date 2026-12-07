package com.attentiongateway.core.classify

import com.attentiongateway.core.model.AppCategory

/**
 * 前台应用分类器：包名 → 粗分类。
 *
 * 纯函数、无 Android 依赖、无状态，可以被 JVM 单测直接覆盖。
 * Android 侧只负责把 UsageStatsManager 拿到的包名喂进来。
 *
 * 匹配优先级：
 * 1. 用户覆盖（[overrides]，用户在设置页手动指定过的包名）
 * 2. 本应用自己
 * 3. 内置规则，按 EXACT → PREFIX → CONTAINS
 * 4. 都没命中 → OTHER（交给 server 融合其它信号判断，客户端不猜）
 */
class AppClassifier(
    rules: List<CategoryRule> = DefaultRules.rules,
    overrides: Map<String, AppCategory> = emptyMap(),
    private val selfPackages: Set<String> = DEFAULT_SELF_PACKAGES,
) {

    /** 稳定排序：同优先级内保持声明顺序，便于规则调试。 */
    private val orderedRules: List<CategoryRule> = rules.sortedBy { it.kind.ordinal }

    private val overrideMap: Map<String, AppCategory> =
        overrides.mapKeys { (pkg, _) -> pkg.trim().lowercase() }.filterKeys { it.isNotBlank() }

    private val exactRulesLongestFirst: List<CategoryRule> =
        orderedRules.filter { it.kind == MatchKind.EXACT }.sortedByDescending { it.pattern.length }

    /**
     * @param packageName UsageStatsManager 给出的前台包名；null/空 表示拿不到
     * @param activityName 可选，某些 ROM 只给得到 Activity 名
     */
    fun classify(packageName: String?, activityName: String? = null): ClassifiedApp {
        val pkg = normalize(packageName)
            ?: derivePackageFromActivity(activityName)
            ?: return ClassifiedApp.unknown()

        overrideMap[pkg]?.let { return ClassifiedApp(pkg, it, "override:${it.wire}") }

        if (selfPackages.contains(pkg)) {
            return ClassifiedApp(pkg, AppCategory.OTHER, "self")
        }

        for (rule in orderedRules) {
            val pattern = rule.pattern.lowercase()
            val hit = when (rule.kind) {
                MatchKind.EXACT -> pkg == pattern
                MatchKind.PREFIX -> pkg.startsWith(pattern)
                MatchKind.CONTAINS -> pkg.contains(pattern)
            }
            if (hit) {
                val note = if (rule.note.isBlank()) rule.pattern else rule.note
                return ClassifiedApp(pkg, rule.category, "${rule.kind.name.lowercase()}:$note")
            }
        }
        return ClassifiedApp(pkg, AppCategory.OTHER, matchedRule = null)
    }

    /** 只取分类，不需要调试信息时的便捷方法。 */
    fun categoryOf(packageName: String?): AppCategory = classify(packageName).category

    fun isSelfApp(packageName: String?): Boolean =
        normalize(packageName)?.let { selfPackages.contains(it) } ?: false

    private fun normalize(packageName: String?): String? {
        val trimmed = packageName?.trim()?.lowercase()
        return if (trimmed.isNullOrEmpty()) null else trimmed
    }

    /**
     * 只有 Activity 名时的兜底：Activity 全名以 `包名.` 开头，反查精确规则。
     * 不做更花哨的推断——推错了会污染 server 的融合结果，不如老实报 OTHER。
     */
    private fun derivePackageFromActivity(activityName: String?): String? {
        val activity = normalize(activityName) ?: return null
        return exactRulesLongestFirst.firstOrNull { rule ->
            activity == rule.pattern || activity.startsWith(rule.pattern + ".")
        }?.pattern
    }

    companion object {
        val DEFAULT_SELF_PACKAGES: Set<String> = setOf(
            "com.attentiongateway.android",
            "com.attentiongateway.android.debug",
        )

        /** 默认分类器（内置规则，无用户覆盖）。 */
        val DEFAULT: AppClassifier = AppClassifier()
    }
}