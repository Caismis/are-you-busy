package com.attentiongateway.core.api

import com.attentiongateway.core.json.AgwJson
import com.attentiongateway.core.model.PendingNotification
import com.attentiongateway.core.model.RawSignal
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject

/** 报文形状不符合契约（而不是网络错误）。调用方应该记日志、丢弃这批数据，不要无限重试。 */
class AgwContractException(message: String, cause: Throwable? = null) : Exception(message, cause)

/**
 * `POST /api/v1/signals` 的报文形状。
 *
 * **不确定点**：ARCHITECTURE.md 只说「支持批量」，没写批量形状。
 * 客户端的选择：1 条发单个对象（和文档示例一致），多条发数组。
 * 这样最保守——单条时任何按示例实现的 server 都能解；批量时数组是最自然的扩展。
 * 如果后端最终只接受 `{"signals":[...]}` 包装，改这一个对象即可，队列不用动。
 */
enum class SignalBatchShape {
    SINGLE_OBJECT,
    ARRAY,
    WRAPPED,
}

object SignalBatcher {

    fun bodyFor(signals: List<RawSignal>, shape: SignalBatchShape = SignalBatchShape.ARRAY): String {
        require(signals.isNotEmpty()) { "不能发送空批次" }
        return when (shape) {
            SignalBatchShape.SINGLE_OBJECT -> AgwJson.encodeToString(RawSignal.serializer(), signals.first())
            SignalBatchShape.ARRAY -> AgwJson.encodeToString(
                kotlinx.serialization.builtins.ListSerializer(RawSignal.serializer()),
                signals,
            )
            SignalBatchShape.WRAPPED -> {
                val json = AgwJson.encodeToString(
                    kotlinx.serialization.builtins.ListSerializer(RawSignal.serializer()),
                    signals,
                )
                "{\"signals\":$json}"
            }
        }
    }

    /** 根据条数自动选形状：1 条用单对象，多条用数组。 */
    fun bodyFor(signals: List<RawSignal>): String = when (signals.size) {
        0 -> throw IllegalArgumentException("不能发送空批次")
        1 -> bodyFor(signals, SignalBatchShape.SINGLE_OBJECT)
        else -> bodyFor(signals, SignalBatchShape.ARRAY)
    }
}

/**
 * `GET /api/v1/notifications/pending?deviceId=` 的响应解析。
 *
 * **不确定点**：响应包装形状未定。这里同时接受：
 * - `[ {...}, {...} ]`
 * - `{"notifications": [...]}` / `{"items": [...]}` / `{"data": [...]}` / `{"results": [...]}`
 * - 单个通知对象 `{ "id": ..., "title": ... }`
 * 后端定稿后，把多余的兼容分支删掉即可，测试里每种形状都有用例。
 */
object PendingNotificationsParser {

    private val WRAPPER_KEYS = listOf("notifications", "items", "data", "results")

    fun parse(body: String): List<PendingNotification> {
        val trimmed = body.trim()
        if (trimmed.isEmpty()) return emptyList()
        val root = try {
            AgwJson.parseToJsonElement(trimmed)
        } catch (e: SerializationException) {
            throw AgwContractException("pending 响应不是合法 JSON", e)
        } catch (e: IllegalArgumentException) {
            throw AgwContractException("pending 响应不是合法 JSON", e)
        }
        return when (root) {
            is JsonArray -> decodeList(root)
            is JsonObject -> decodeObject(root)
            else -> throw AgwContractException("pending 响应既不是数组也不是对象")
        }
    }

    private fun decodeObject(root: JsonObject): List<PendingNotification> {
        for (key in WRAPPER_KEYS) {
            val value = root[key] ?: continue
            when (value) {
                is JsonArray -> return decodeList(value)
                is JsonObject -> return decodeList(JsonArray(listOf(value)))
                else -> throw AgwContractException("pending 响应的 `$key` 字段不是数组")
            }
        }
        // 单条通知对象
        if (root.containsKey("id") && root.containsKey("title")) {
            return listOf(decodeNotification(root))
        }
        return emptyList()
    }

    private fun decodeList(array: JsonArray): List<PendingNotification> = array.mapNotNull { element ->
        when (element) {
            is JsonObject -> runCatching { decodeNotification(element) }.getOrNull()
            else -> null
        }
    }

    private fun decodeNotification(obj: JsonObject): PendingNotification =
        AgwJson.decodeFromJsonElement(PendingNotification.serializer(), obj)
}