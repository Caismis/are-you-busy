package com.attentiongateway.core.model

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/**
 * 前台应用粗分类，取值固定为 ARCHITECTURE.md 里的四个值。
 *
 * 这里**只做按包名的映射**，不做任何「用户忙不忙」的判断——那是 server presence 引擎的活。
 * 客户端越权判断会污染服务端的融合结果，而且换一套规则就要发版。
 */
@Serializable
enum class AppCategory(val wire: String) {
    /** 工作类：办公、笔记、文档、代码、日历 */
    @SerialName("work")
    WORK("work"),

    /** 通信类：IM、邮件、会议。用户说的「在工作上回复消息」主要落在这里 */
    @SerialName("communication")
    COMMUNICATION("communication"),

    /** 娱乐类：短视频、视频、游戏、社交信息流 */
    @SerialName("entertainment")
    ENTERTAINMENT("entertainment"),

    /** 其他：系统界面、浏览器、购物、工具等 */
    @SerialName("other")
    OTHER("other");

    companion object {
        /** server 或用户配置里拿到的字符串转枚举，未知值退化成 OTHER，不抛异常。 */
        fun fromWire(value: String?): AppCategory {
            if (value.isNullOrBlank()) return OTHER
            val normalized = value.trim().lowercase()
            return entries.firstOrNull { it.wire == normalized } ?: OTHER
        }
    }
}
