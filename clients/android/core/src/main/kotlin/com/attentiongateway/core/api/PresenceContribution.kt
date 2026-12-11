package com.attentiongateway.core.api

import com.attentiongateway.core.json.AgwJson
import kotlinx.serialization.SerializationException
import kotlinx.serialization.Serializable

/**
 * `GET /api/v1/status` 中一台设备对 presence 融合结论的真实贡献。
 *
 * 字段语义与 server 的 `presence.DeviceContribution` 对齐。这里刻意把 reason/state 保留为字符串：
 * server 以后新增枚举值时，旧客户端应该原样显示/记录，而不是因为未知枚举解析失败。
 */
@Serializable
data class DeviceContribution(
    val deviceId: String,
    val observedAt: String,
    val weight: Double,
    val inferredState: String? = null,
    val contributionReason: String,
)

/** 本设备 contribution 的查询结果；[supported]=false 表示旧 server 没有该 additive 字段。 */
data class DeviceContributionLookup(
    val supported: Boolean,
    val contribution: DeviceContribution?,
)

@Serializable
private data class StatusContributionsEnvelope(
    val deviceContributions: List<DeviceContribution>? = null,
)

object PresenceContributionParser {

    /**
     * 解析当前设备在 status 响应里的贡献。
     *
     * 前向/后向兼容边界：
     * - server 新增其它顶层字段：由 `AgwJson.ignoreUnknownKeys` 忽略；
     * - 旧 server 没有 `deviceContributions`：返回 `supported=false`；
     * - 新 server 返回空数组或没有本设备：返回 `supported=true, contribution=null`；
     * - 报文不是合法 JSON 或字段类型错误：抛 [AgwContractException]，调用方按契约错误处理。
     */
    fun parseForDevice(body: String, deviceId: String): DeviceContributionLookup {
        val envelope = try {
            AgwJson.decodeFromString(StatusContributionsEnvelope.serializer(), body)
        } catch (e: SerializationException) {
            throw AgwContractException("status 响应不符合契约", e)
        } catch (e: IllegalArgumentException) {
            throw AgwContractException("status 响应不符合契约", e)
        }
        val contributions = envelope.deviceContributions ?: return DeviceContributionLookup(false, null)
        return DeviceContributionLookup(true, contributions.firstOrNull { it.deviceId == deviceId })
    }
}
