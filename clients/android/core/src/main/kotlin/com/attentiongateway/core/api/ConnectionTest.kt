package com.attentiongateway.core.api

/**
 * 服务器地址的校验与归一化。
 *
 * 为什么放在 core：这是「测试连接」按钮报错的第一道关，也是最容易被用户踩到的——
 * 手填 `192.168.1.2:8080`（没 scheme）、`http://` 后面空着、多打了空格。
 * 纯函数、无 Android 依赖，所以能在 JVM 单测里把所有坏输入都过一遍。
 */
object ServerUrl {

    /** 形如 `scheme://` 的开头。用来区分「用户写了别的协议」和「用户忘了写协议」。 */
    private val SCHEME_PREFIX = Regex("^[a-zA-Z][a-zA-Z0-9+.\\-]*://")

    /**
     * 补全 scheme、去掉末尾斜杠和首尾空白。
     *
     * 两个容易写错的地方，都有对应单测：
     * - `http://` 这种只有协议的输入**不能**被当成「末尾斜杠」削成 `http:`，
     *   否则校验会把它误报成「协议不支持」而不是「缺主机名」；
     * - 用户显式写了别的协议（`ws://`、`ftp://`）时**不要**硬补 `http://`，
     *   否则会变成 `http://ws://host` 这种更费解的错。
     *
     * @param fallback 输入为空时返回的默认地址（app 层传 BuildConfig.DEFAULT_SERVER_URL）
     */
    fun normalize(raw: String?, fallback: String): String {
        val trimmed = raw?.trim().orEmpty()
        if (trimmed.isEmpty()) return fallback
        val withScheme = if (SCHEME_PREFIX.containsMatchIn(trimmed)) {
            trimmed
        } else {
            "http://$trimmed"
        }
        return trimTrailingSlashes(withScheme)
    }

    /**
     * 归一化后做结构校验。返回 null 表示可用，否则是具体原因。
     *
     * 只做「能不能发出请求」级别的检查，不校验可达性——那是连接测试的事。
     */
    fun validate(raw: String?): UrlProblem? {
        val trimmed = raw?.trim().orEmpty()
        if (trimmed.isEmpty()) return UrlProblem.EMPTY

        val normalized = normalize(trimmed, fallback = "")
        val scheme = when {
            normalized.startsWith("https://") -> "https"
            normalized.startsWith("http://") -> "http"
            else -> return UrlProblem.UNSUPPORTED_SCHEME
        }

        // 去掉 scheme 后的第一段必须是 host，不能为空、也不能直接就是路径
        val afterScheme = normalized.removePrefix("$scheme://")
        if (afterScheme.isEmpty() || afterScheme.startsWith("/")) return UrlProblem.NO_HOST

        val authority = afterScheme.substringBefore('/').substringBefore('?').substringBefore('#')
        if (authority.isEmpty()) return UrlProblem.NO_HOST

        // 端口必须是数字（允许缺省）。写错端口是常见手误，早报比等超时好。
        // 注意 IPv6 字面量形如 [::1]:8080，端口在最后一个冒号之后。
        val portPart = authority.substringAfterLast(':', missingDelimiterValue = "")
        val hasPort = authority.contains(':') && !authority.endsWith("]")
        if (hasPort) {
            if (portPart.isEmpty() || portPart.toIntOrNull() == null) return UrlProblem.BAD_PORT
            if (portPart.toInt() !in 1..65535) return UrlProblem.BAD_PORT
        }
        return null
    }

    /** 只削末尾斜杠，且保证协议部分不被削掉。 */
    private fun trimTrailingSlashes(url: String): String {
        val match = SCHEME_PREFIX.find(url) ?: return url.trimEnd('/')
        val scheme = match.value
        val rest = url.substring(scheme.length).trimEnd('/')
        return scheme + rest
    }
}

/** 地址不可用的原因。UI 按枚举取字符串资源，不在逻辑层拼文案。 */
enum class UrlProblem {
    /** 输入为空 */
    EMPTY,

    /** 不是 http/https */
    UNSUPPORTED_SCHEME,

    /** 有 scheme 但没有主机名 */
    NO_HOST,

    /** 端口不是 1..65535 的数字 */
    BAD_PORT,
}

/** 单次探测（一个端点）的结果。 */
data class ProbeResult(
    /** HTTP 状态码；没拿到响应时为 null */
    val httpStatus: Int?,
    /** 从发请求到拿到响应头的耗时；失败时也记录，便于判断是秒失败还是超时 */
    val latencyMillis: Long,
    /** null 表示成功 */
    val error: ProbeError?,
) {
    val isSuccess: Boolean get() = error == null
}

/** 探测失败的类型。分开是为了让 UI 给出可操作的提示，而不是一句「连接失败」。 */
sealed class ProbeError {
    /** DNS / 拒绝连接 / 断网等 IO 层失败；kind 是跨端统一语义，message 只进诊断 */
    data class Network(val message: String, val kind: GatewayErrorKind = GatewayErrorKind.NETWORK) : ProbeError()

    /** 超时。单独一类：用户看到「超时」就知道要查网络，而不是查 token */
    data class Timeout(val millis: Long) : ProbeError()

    /** 拿到了响应但状态码非 2xx；serverCode 是 server 错误信封里的机器码（如果有） */
    data class HttpStatus(val code: Int, val serverCode: String? = null) : ProbeError()

    /** 401/403：token 错或没填。这是最常见的配置错误，必须单独提示 */
    data class Unauthorized(val code: Int) : ProbeError()

    /** 响应不是合法 JSON（典型场景：地址填成了别的服务，或中间有代理） */
    data class Malformed(val message: String) : ProbeError()
}

/**
 * 「测试连接」的整体结果。
 *
 * 语义与 Windows 端一致：先 `/healthz`（免认证）确认 server 活着，
 * 再带 token 请求 `/api/v1/status` 确认鉴权和 API 正常。
 * healthz 失败就不必再测 status——避免把「服务器地址错了」显示成「token 错误」。
 */
data class ConnectionTestResult(
    val urlProblem: UrlProblem? = null,
    val health: ProbeResult? = null,
    val status: ProbeResult? = null,
) {
    /** 两步都成功才算通。 */
    val ok: Boolean
        get() = urlProblem == null && health?.isSuccess == true && status?.isSuccess == true

    /**
     * 归因：UI 用这个枚举去取一句最贴切的提示。
     * 顺序即优先级——先报地址问题，再报 healthz，最后才是 status。
     */
    val summary: ConnectionSummary
        get() = when {
            urlProblem != null -> ConnectionSummary.BAD_URL
            health == null -> ConnectionSummary.NOT_RUN
            health.error != null -> ConnectionSummary.HEALTH_FAILED
            status == null -> ConnectionSummary.STATUS_NOT_RUN
            status.error is ProbeError.Unauthorized -> ConnectionSummary.UNAUTHORIZED
            status.error is ProbeError.HttpStatus -> ConnectionSummary.STATUS_BAD_STATUS
            status.error != null -> ConnectionSummary.STATUS_FAILED
            else -> ConnectionSummary.OK
        }
}

/** 结果归因。文案在 app 层按语言取资源。 */
enum class ConnectionSummary {
    /** 地址格式就不对，根本没发请求 */
    BAD_URL,

    /** 还没测 */
    NOT_RUN,

    /** /healthz 没通：地址错、server 没起、网络不通 */
    HEALTH_FAILED,

    /** healthz 通了但 status 没测（异常中断） */
    STATUS_NOT_RUN,

    /** 401/403：token 错或没填 */
    UNAUTHORIZED,

    /** status 返回了别的非 2xx */
    STATUS_BAD_STATUS,

    /** status 网络层失败 */
    STATUS_FAILED,

    /** 全通 */
    OK,
}
