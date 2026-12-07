package com.attentiongateway.android.collect

import android.content.Context
import android.os.BatteryManager
import com.attentiongateway.android.data.Settings
import com.attentiongateway.core.aggregate.ActivityAggregator
import com.attentiongateway.core.aggregate.ActivitySample
import com.attentiongateway.core.aggregate.ActivitySummary
import com.attentiongateway.core.classify.AppClassifier
import com.attentiongateway.core.heartbeat.ScreenSnapshot
import com.attentiongateway.core.model.AppCategory
import com.attentiongateway.core.model.RawSignal
import com.attentiongateway.core.model.SignalPayload
import com.attentiongateway.core.time.Rfc3339

/** 一次采集的完整结果：协议报文 + 服务的调度需要的原始状态。 */
data class CollectedSignal(
    val signal: RawSignal,
    val screen: ScreenSnapshot,
    val packageName: String?,
    val category: AppCategory,
    val summary: ActivitySummary,
)

/**
 * 采集编排：把各路的 Android 读取拼成一条 [SignalPayload]。
 *
 * 分工原则（对应任务要求 2）：
 * - 这里只负责「取数 + 组装」，不做任何忙碌判断；
 * - 分类规则、聚合统计、时间格式都在 :core 里，可被 JVM 单测覆盖；
 * - 时间一律显式传入 [collect] 的 `nowMillis`，方便测试和「服务被冻结后补采」的场景。
 *
 * 线程模型：非线程安全（内部有上一次屏幕状态和聚合器），只允许服务的心跳线程串行调用。
 */
class SignalCollector(
    private val context: Context,
    private val settings: Settings,
    private val classifier: AppClassifier,
) {
    private val screenReader = ScreenStateReader(context)
    private val foregroundReader = ForegroundAppReader(context)
    private val audioReader = AudioStateReader(context)
    private val interaction = InteractionTracker(settings)
    private val aggregator = ActivityAggregator()
    private val batteryManager = context.getSystemService(Context.BATTERY_SERVICE) as? BatteryManager

    private var previousScreen: ScreenSnapshot? = null
    private var previousPackage: String? = null

    /** 最近的聚合结果，UI 展示用；还没采过时为 null。 */
    var lastSummary: ActivitySummary? = null
        private set

    fun collect(nowMillis: Long = System.currentTimeMillis()): CollectedSignal {
        val screen = screenReader.read()
        observeScreenEdges(screen, nowMillis)

        val packageName = foregroundReader.currentForegroundPackage(screen, nowMillis)
        if (packageName != null && packageName != previousPackage) {
            // 前台应用切换同样是用户动手的证据
            interaction.onInteraction(nowMillis)
        }
        previousPackage = packageName

        val classified = classifier.classify(packageName)
        aggregator.add(
            ActivitySample(
                atMillis = nowMillis,
                screen = screen,
                packageName = packageName,
                category = classified.category,
            ),
        )
        val summary = aggregator.summary(nowMillis)
        lastSummary = summary

        val battery = readBattery()
        val payload = SignalPayload(
            screenLocked = !screen.active,
            screenOn = screen.screenOn,
            idleSeconds = interaction.idleSeconds(nowMillis),
            inputActive = interaction.inputActive(nowMillis),
            foregroundApp = packageName,
            foregroundCategory = classified.category,
            fullscreen = false, // 见 README「已知限制」：没有可靠 API，宁可报 false 也不猜
            micInUse = audioReader.isMicInUse(),
            cameraInUse = false, // 同上：Android 无公开的全局相机占用查询
            foregroundDurationSeconds = summary.currentPackageStreakSeconds(),
            unlocksLast15m = interaction.unlocksInWindow(nowMillis),
            batteryPercent = battery.percent,
            charging = battery.charging,
        )

        return CollectedSignal(
            signal = RawSignal(
                deviceId = settings.deviceId,
                observedAt = Rfc3339.fromMillis(nowMillis),
                signals = payload,
            ),
            screen = screen,
            packageName = packageName,
            category = classified.category,
            summary = summary,
        )
    }

    private fun observeScreenEdges(screen: ScreenSnapshot, nowMillis: Long) {
        val previous = previousScreen
        if (previous == null) {
            if (screen.active) interaction.onUnlock(nowMillis)
        } else {
            if (screen.active && !previous.active) interaction.onUnlock(nowMillis)
            else if (!screen.screenOn && previous.screenOn) interaction.onInteraction(nowMillis)
        }
        previousScreen = screen
    }

    private data class Battery(val percent: Int?, val charging: Boolean?)

    private fun readBattery(): Battery {
        val bm = batteryManager ?: return Battery(null, null)
        val percent = try {
            bm.getIntProperty(BatteryManager.BATTERY_PROPERTY_CAPACITY).takeIf { it in 0..100 }
        } catch (e: Exception) {
            null
        }
        val charging = try {
            bm.isCharging
        } catch (e: Exception) {
            null
        }
        return Battery(percent, charging)
    }
}