package com.attentiongateway.core.model

import com.attentiongateway.core.json.AgwJson
import kotlinx.serialization.Serializable

/**
 * 一次原始观测的 `signals` 对象，字段对齐 docs/ARCHITECTURE.md 的 RawSignal。
 *
 * **扩展字段边界**：ARCHITECTURE.md 只列了 Windows 侧用到的 8 个字段。下面标了「Android 扩展」的
 * 字段是手机端确实能采到、且对判断有用（尤其使用频率）的补充事实；server 会把原始 payload 落库，
 * 但当前 presence 融合尚未使用它们。处理方式：扩展字段一律可空，server 端即使不认识也不会报错
 * （JSON 未知字段被忽略）。如果后端以后采用这些信号，应先统一协议命名；客户端仍不做状态判断。
 */
@Serializable
data class SignalPayload(
    /** 锁屏（含锁屏界面亮着）为 true。用户关心的核心二态之一。 */
    val screenLocked: Boolean,
    /** 屏幕是否点亮。与 screenLocked 区分：点亮但停在锁屏界面 = screenOn && screenLocked。 */
    val screenOn: Boolean,
    /**
     * 距离上一次用户交互（解锁 / 点亮屏幕 / 本服务观测到的活动）过了多少秒。
     * Android 没有 Windows 那种 GetLastInputInfo，这里是近似值，见 SignalCollector 的注释。
     */
    val idleSeconds: Int,
    /** idleSeconds 小于阈值时视为「正在用」。阈值放在 HeartbeatPolicy/采集层，不放协议层。 */
    val inputActive: Boolean,
    /** 前台应用包名，例如 `com.tencent.mm`。拿不到（锁屏、无使用权限）时为 null。 */
    val foregroundApp: String? = null,
    /** 包名粗分类，见 [AppCategory]。 */
    val foregroundCategory: AppCategory = AppCategory.OTHER,
    /** 全屏（无状态栏/导航栏）。Android 侧暂未可靠实现，固定 false，见 README「已知限制」。 */
    val fullscreen: Boolean = false,
    /** 麦克风是否被占用（会议/语音）。Android 用 AudioManager 的活跃录音配置能拿到。 */
    val micInUse: Boolean = false,
    /** 相机是否被占用。Android 没有公开的全局查询 API，暂固定 false。 */
    val cameraInUse: Boolean = false,

    // ---------- 以下为 Android 扩展字段，server 可忽略 ----------
    /** 当前前台应用已连续在前台多少秒。用来区分「持续专注」和「切来切去」。 */
    val foregroundDurationSeconds: Int? = null,
    /** 最近 15 分钟解锁次数，使用频率的直接度量。 */
    val unlocksLast15m: Int? = null,
    /** 电量百分比 0..100。低电量 + 未充电时，server 可以更保守地投递。 */
    val batteryPercent: Int? = null,
    /** 是否在充电。 */
    val charging: Boolean? = null,
) {
    fun toJson(): String = AgwJson.encodeToString(serializer(), this)
}

/**
 * 上报给 `POST /api/v1/signals` 的单条记录。
 *
 * server 契约已确定：一条时发单个对象，多条时发 JSON 数组，两种形状都接受。
 * 客户端按条数自动选择（见 [com.attentiongateway.core.api.SignalBatchShape]）。
 */
@Serializable
data class RawSignal(
    val deviceId: String,
    val platform: String = PLATFORM_ANDROID,
    /** RFC3339 UTC，观测时刻，不是发送时刻。断网重传时这个字段决定数据的新旧。 */
    val observedAt: String,
    val signals: SignalPayload,
) {
    fun toJson(): String = AgwJson.encodeToString(serializer(), this)

    companion object {
        const val PLATFORM_ANDROID = "android"
    }
}
