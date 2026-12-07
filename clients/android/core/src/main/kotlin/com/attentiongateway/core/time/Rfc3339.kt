package com.attentiongateway.core.time

import java.time.Instant
import java.time.OffsetDateTime
import java.time.format.DateTimeParseException
import java.time.temporal.ChronoUnit

/**
 * RFC3339 时间工具。
 *
 * 协议约定（docs/ARCHITECTURE.md「时间与时区」）：一律 UTC，形如 `2026-12-06T12:00:00Z`。
 * 输出用 [fromMillis]，输入用 [parseMillis]；解析失败一律返回 null，由调用方按「时间未知」处理，
 * 不要把坏数据当成 1970 年。
 */
object Rfc3339 {

    /** epoch 毫秒 → `2026-12-06T12:00:00Z`（毫秒为 0 时省略小数部分，仍然是合法 RFC3339）。 */
    fun fromMillis(epochMillis: Long): String =
        Instant.ofEpochMilli(epochMillis).truncatedTo(ChronoUnit.MILLIS).toString()

    /** 解析 RFC3339 / ISO-8601 时间；容忍 `+08:00` 这类偏移写法。失败返回 null。 */
    fun parseMillis(text: String?): Long? {
        if (text.isNullOrBlank()) return null
        val trimmed = text.trim()
        return try {
            Instant.parse(trimmed).toEpochMilli()
        } catch (_: DateTimeParseException) {
            try {
                OffsetDateTime.parse(trimmed).toInstant().toEpochMilli()
            } catch (_: DateTimeParseException) {
                null
            }
        }
    }
}
