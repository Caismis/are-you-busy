package com.attentiongateway.core.classify

import com.attentiongateway.core.model.AppCategory

/**
 * 包名匹配方式。顺序即优先级：EXACT > PREFIX > CONTAINS。
 * CONTAINS 是兜底启发式，只在没有更精确规则时生效，避免误伤。
 */
enum class MatchKind {
    /** 完整包名相等 */
    EXACT,

    /** 包名前缀匹配，例如 `com.tencent.tmgp.` 覆盖一系列腾讯手游 */
    PREFIX,

    /** 包名包含子串，最粗的兜底 */
    CONTAINS,
}

/**
 * 一条分类规则。规则表本身是纯数据，方便用配置文件/用户自定义覆盖，也方便单测。
 *
 * @param pattern 匹配串（EXACT/PREFIX 按小写比较；包名本身已经全是小写，这里统一 lowercase 处理）
 * @param category 命中的分类
 * @param note 人类可读的说明，出现在日志和「为什么这么分」里，不进协议
 */
data class CategoryRule(
    val kind: MatchKind,
    val pattern: String,
    val category: AppCategory,
    val note: String = "",
) {
    init {
        require(pattern.isNotBlank()) { "分类规则的 pattern 不能为空" }
    }
}

/**
 * 一次分类结果。
 *
 * [matchedRule] 只在调试和日志里用：出问题时能直接看出是「用户覆盖」「内置规则」还是「兜底」命中的。
 */
data class ClassifiedApp(
    val packageName: String?,
    val category: AppCategory,
    val matchedRule: String? = null,
) {
    val isKnown: Boolean get() = packageName != null && matchedRule != null

    companion object {
        /** 拿不到前台应用（锁屏、无权限、采集失败）时的统一结果。 */
        fun unknown(): ClassifiedApp = ClassifiedApp(packageName = null, category = AppCategory.OTHER, matchedRule = null)
    }
}
