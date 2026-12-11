package com.attentiongateway.android.service

import com.attentiongateway.core.heartbeat.ScreenSnapshot
import com.attentiongateway.core.model.AppCategory
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

/**
 * 服务的运行时状态，给 UI 读。
 *
 * 为什么用单例 + StateFlow 而不是 bindService：这个应用只有一个服务、一份状态，
 * bind 的样板代码（几处 onServiceConnected、泄漏风险）换不来任何好处。
 * 跨进程不可用无所谓——组件都在同一进程。
 */
data class ServiceSnapshot(
    val running: Boolean = false,
    val screen: ScreenSnapshot? = null,
    val foregroundPackage: String? = null,
    val category: AppCategory = AppCategory.OTHER,
    val foregroundStreakSeconds: Int = 0,
    val unlocksLast15m: Int = 0,
    val lastSignalAtMillis: Long = 0L,
    val lastUploadAtMillis: Long = 0L,
    val lastUploadError: String? = null,
    val queuedSignals: Int = 0,
    val queuedAcks: Int = 0,
    val notificationPermissionGranted: Boolean = false,
    val usageAccessGranted: Boolean = false,
    val batteryOptimizationIgnored: Boolean = false,
    val serverUrl: String = "",
    val deviceId: String = "",
    /** null=还没读到 status；false=旧 server 不支持 deviceContributions；true=已按新契约解析。 */
    val contributionSupported: Boolean? = null,
    val contributionWeight: Double? = null,
    val contributionReason: String? = null,
)

/** 采集停止后丢弃 contribution 展示，避免把旧 server 解释误读成当前状态。 */
fun ServiceSnapshot.withoutContribution(): ServiceSnapshot = copy(
    contributionSupported = null,
    contributionWeight = null,
    contributionReason = null,
)

object ServiceState {

    private val _state = MutableStateFlow(ServiceSnapshot())
    val state: StateFlow<ServiceSnapshot> = _state.asStateFlow()

    fun current(): ServiceSnapshot = _state.value

    fun update(transform: (ServiceSnapshot) -> ServiceSnapshot) {
        _state.value = transform(_state.value)
    }
}