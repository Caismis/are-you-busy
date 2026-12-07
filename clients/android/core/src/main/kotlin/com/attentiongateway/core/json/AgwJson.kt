package com.attentiongateway.core.json

import kotlinx.serialization.json.Json

/**
 * 全项目共用的 JSON 配置。
 *
 * 约定：
 * - `ignoreUnknownKeys = true`：server 加字段不会把客户端打挂（client/server 版本可能不同步）。
 * - `encodeDefaults = true`：原始信号按 ARCHITECTURE.md 的完整形状上报，缺席的字段显式给默认值，
 *   比「缺字段」更容易让 server 端做一致性判断。
 * - `explicitNulls = false`：可空字段为 null 时不写进 JSON，报文更干净；
 *   server 侧按「字段不存在 = 未知」处理，和 null 语义一致。
 */
val AgwJson: Json = Json {
    ignoreUnknownKeys = true
    encodeDefaults = true
    explicitNulls = false
    isLenient = false
    prettyPrint = false
}

/** 调试/落盘用的可读格式（缩进），只用于本地排查，不用于网络传输。 */
val AgwJsonPretty: Json = Json(AgwJson) {
    prettyPrint = true
}
