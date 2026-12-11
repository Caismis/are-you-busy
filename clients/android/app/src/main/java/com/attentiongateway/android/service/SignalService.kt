package com.attentiongateway.android.service

import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.net.ConnectivityManager
import android.net.Network
import android.os.IBinder
import android.util.Log
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import com.attentiongateway.android.R
import com.attentiongateway.android.agwContainer
import com.attentiongateway.android.collect.CollectedSignal
import com.attentiongateway.android.collect.UsageAccess
import com.attentiongateway.android.keepalive.KeepAliveManager
import com.attentiongateway.android.net.ApiResult
import com.attentiongateway.core.heartbeat.HeartbeatPolicy
import com.attentiongateway.core.json.AgwJson
import com.attentiongateway.core.model.AckAction
import com.attentiongateway.core.model.NotificationAck
import com.attentiongateway.core.model.RawSignal
import com.attentiongateway.core.notify.DeliveryPlanner
import com.attentiongateway.core.notify.pendingTerminalUserAcks
import com.attentiongateway.core.notify.redeliverySuppressionIds
import com.attentiongateway.core.outbox.OutboxKind
import com.attentiongateway.core.time.Rfc3339
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

/**
 * 采集 + 上报 + 通知投递的主力，一个常驻前台服务。
 *
 * 为什么必须是前台服务：普通后台服务在 Android 8+ 活不过几十秒，而我们要以 20 秒的节奏采数据。
 * 常驻通知就是代价——用户装这类工具就必须接受「通知栏有一条不可划掉的通知」，
 * 这一点在 docs/KEEP_ALIVE.md 里写清楚了。
 *
 * 循环结构（一次 tick）：
 *   采集 → 入队（先落盘）→ 尝试批量上报 → 按需拉通知 → 按心跳策略 sleep
 * 任何一步失败都不中断循环：上报失败靠队列退避，拉通知失败靠下个周期。
 */
class SignalService : Service() {

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    private val tickMutex = Mutex()
    private val heartbeat = HeartbeatPolicy()

    private var loopJob: Job? = null
    private var lastForegroundText: String? = null
    private var lastNotificationPermissionGranted: Boolean? = null

    private val screenReceiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context?, intent: Intent?) {
            when (intent?.action) {
                Intent.ACTION_SCREEN_ON, Intent.ACTION_USER_PRESENT -> onScreenEvent()
                Intent.ACTION_SCREEN_OFF -> onScreenEvent()
            }
        }
    }

    private val connectivityManager by lazy { getSystemService(ConnectivityManager::class.java) }

    @Volatile
    private var skipInitialNetworkAvailable = false

    private val networkCallback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            // 注册回调时系统会立刻回调一次当前网络；那不是断网恢复，不能造成额外轮询。
            // 除此之外不依赖 onLost 成对出现：Wi‑Fi/蜂窝切换也可能直接带来新默认网络。
            if (skipInitialNetworkAvailable) {
                skipInitialNetworkAvailable = false
                return
            }

            // 网络恢复/切换是强事件提示：立刻补发队列里的 ACK/信号并拉一次通知。
            // 这比 Windows 式 5 秒轮询省电，因为没有网络变化时不增加任何周期性请求。
            scope.launch {
                tickMutex.withLock {
                    runCatching {
                        val now = System.currentTimeMillis()
                        val container = agwContainer
                        Log.d(TAG, "网络恢复/切换：开始立即补发队列并强制补拉通知")
                        container.outbox.use { it.retryNow(now) }
                        flushOutbox()
                        pollNotifications(ServiceState.current().screen?.active == true, now, force = true)
                        refreshPresenceContribution(ServiceState.current().screen?.active == true, now, force = true)
                        Log.d(TAG, "网络恢复/切换：补发与补拉完成")
                    }.onFailure { Log.w(TAG, "网络恢复后的补发失败", it) }
                }
            }
        }
    }

    override fun onCreate() {
        super.onCreate()
        isRunning = true
        val container = agwContainer
        val dispatcher = container.dispatcher
        try {
            startForeground(
                NotificationDispatcher.FG_NOTIFICATION_ID,
                dispatcher.buildForegroundNotification(getString(R.string.fg_text_waiting)),
            )
        } catch (e: Exception) {
            // 极少数 ROM / 被系统限制时会拒绝前台服务。不能崩，交给看门狗稍后重试。
            Log.e(TAG, "startForeground 失败", e)
        }
        registerScreenReceiver()
        val startupOutbox = container.outbox.use { it.snapshot() }
        Log.d(
            TAG,
            "服务启动：恢复本地队列 signals=${startupOutbox.items.count { it.kind == OutboxKind.SIGNAL }} " +
                "acks=${startupOutbox.items.count { it.kind == OutboxKind.ACK }} deliveredIds=${container.delivered.size()}",
        )
        skipInitialNetworkAvailable = connectivityManager.activeNetwork != null
        runCatching { connectivityManager.registerDefaultNetworkCallback(networkCallback) }
            .onFailure { Log.w(TAG, "注册网络回调失败", it) }
        ServiceState.update { it.copy(running = true, serverUrl = container.settings.serverUrl, deviceId = container.settings.deviceId) }
        ensureLoop()
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_STOP -> {
                agwContainer.settings.collectionEnabled = false
                stopCollection()
                return START_NOT_STICKY
            }
            // 「立即上报」也走完整的一次 tick：采集 + 入队 + 上报，全部在同一个互斥锁下
            ACTION_FLUSH -> scope.launch { runCatching { tick() } }
            ACTION_REFRESH_FOREGROUND -> refreshForegroundNotificationNow()
            else -> Unit
        }
        ensureLoop()
        return START_STICKY
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onDestroy() {
        isRunning = false
        loopJob?.cancel()
        loopJob = null
        runCatching { unregisterReceiver(screenReceiver) }
        runCatching { connectivityManager.unregisterNetworkCallback(networkCallback) }
        ServiceState.update { it.copy(running = false).withoutContribution() }
        scope.cancel()
        super.onDestroy()
    }

    // ---------- 主循环 ----------

    private fun ensureLoop() {
        if (loopJob?.isActive == true) return
        loopJob = scope.launch {
            while (isActive) {
                val nextDelay = try {
                    tick()
                } catch (e: kotlinx.coroutines.CancellationException) {
                    throw e
                } catch (e: Throwable) {
                    Log.e(TAG, "心跳失败", e)
                    DEFAULT_RETRY_MILLIS
                }
                delay(nextDelay)
            }
        }
    }

    /** 一次完整心跳，返回下一次的等待时间。 */
    private suspend fun tick(): Long = tickMutex.withLock {
        val container = agwContainer
        val settings = container.settings
        val now = System.currentTimeMillis()

        val collected = container.collector.collect(now)
        container.outbox.use { it.enqueueSignal(collected.signal.toJson(), now) }
        settings.lastSignalAtMillis = now

        updateForegroundNotification(collected)

        val uploaded = flushOutbox()
        pollNotifications(collected.screen.active, now)
        refreshPresenceContribution(collected.screen.active, now)
        publishState(collected, uploaded)

        heartbeat.nextDelayMillis(
            collected.screen,
            collected.summary.currentPackageStreakMillis,
            container.outbox.use { it.consecutiveFailures() },
        )
    }

    /**
     * 亮屏 / 熄屏 / 解锁事件触发的即时采样。
     *
     * 为什么要补一次：解锁瞬间前台应用往往还是桌面，过 3 秒才稳定在用户真正打开的应用上。
     * 补采一次能显著提高「刚解锁就在用微信」这类状态的准确率。
     */
    private fun onScreenEvent() {
        scope.launch {
            delay(600)
            runCatching { tick() }.onFailure { Log.w(TAG, "屏幕事件采样失败", it) }
            delay(heartbeat.screenEventFollowUpMillis())
            runCatching { tick() }.onFailure { Log.w(TAG, "屏幕事件补采失败", it) }
        }
    }

    private fun registerScreenReceiver() {
        val filter = IntentFilter().apply {
            addAction(Intent.ACTION_SCREEN_ON)
            addAction(Intent.ACTION_SCREEN_OFF)
            addAction(Intent.ACTION_USER_PRESENT)
        }
        runCatching {
            // 这几个是系统广播，用 EXPORTED 注册否则部分版本收不到
            ContextCompat.registerReceiver(this, screenReceiver, filter, ContextCompat.RECEIVER_EXPORTED)
        }.onFailure { Log.e(TAG, "注册屏幕广播失败", it) }
    }

    // ---------- 上报 ----------

    /** 取出队列里的一批并发送。返回本轮是否全部成功。 */
    private suspend fun flushOutbox(): Boolean {
        val container = agwContainer
        val settings = container.settings
        val now = System.currentTimeMillis()

        val batch = container.outbox.use { it.readyBatch(now) } ?: return true
        var allOk = true

        if (batch.signals.isNotEmpty()) {
            val ids = batch.signals.map { it.id }
            val signals = batch.signals.mapNotNull { decodeSignal(it.payload) }
            if (signals.isEmpty()) {
                // 报文解不开的是本地数据损坏，留着只会永远卡住队列，直接丢
                container.outbox.use { it.onSuccess(ids, now) }
                settings.lastUploadError = "本地信号解析失败，已丢弃 ${ids.size} 条"
            } else {
                when (val result = container.api.uploadSignals(signals)) {
                    is ApiResult.Ok -> {
                        container.outbox.use { it.onSuccess(ids, now) }
                        settings.lastUploadAtMillis = now
                        settings.lastUploadError = null
                    }
                    else -> {
                        if (isPoison(result)) {
                            container.outbox.use { it.onSuccess(ids, now) }
                            settings.lastUploadError = "server 拒绝(${result.describe()})，已丢弃 ${ids.size} 条"
                        } else {
                            container.outbox.use { it.onFailure(ids, result.describe(), now) }
                            settings.lastUploadError = result.describe()
                            allOk = false
                        }
                    }
                }
            }
        }

        if (batch.acks.isNotEmpty()) {
            val okIds = ArrayList<String>(batch.acks.size)
            val failedIds = ArrayList<String>(batch.acks.size)
            var lastError: String? = null
            for (item in batch.acks) {
                val ack = decodeAck(item.payload)
                if (ack == null) {
                    okIds += item.id
                    continue
                }
                when (val result = container.api.ack(ack)) {
                    is ApiResult.Ok -> okIds += item.id
                    else -> {
                        if (isPoison(result)) okIds += item.id else {
                            failedIds += item.id
                            lastError = result.describe()
                        }
                    }
                }
            }
            if (okIds.isNotEmpty()) container.outbox.use { it.onSuccess(okIds, now) }
            if (failedIds.isNotEmpty()) {
                container.outbox.use { it.onFailure(failedIds, lastError, now) }
                allOk = false
            }
        }
        return allOk
    }

    /**
     * 「毒数据」判定：只影响本地队列的清理，不改变 server 语义。
     * 401/403 属于配置错误（token 填错），数据要留着等用户改配置；
     * 4xx 的其它值说明这个报文 server 永远收不了，留着只会堵队列。
     */
    private fun isPoison(result: ApiResult<*>): Boolean = when (result) {
        is ApiResult.ContractError -> true
        is ApiResult.HttpError -> result.code in POISON_HTTP_CODES
        else -> false
    }

    // ---------- presence 贡献诊断 ----------

    /**
     * 读取 server 的真实融合解释。频率与通知轮询一致：亮屏 60 秒、锁屏 5 分钟，
     * 不为诊断信息新增更高频的耗电请求。读取失败时保留上一次成功结果——这是状态可见性，
     * 不能因为一次弱网失败把用户已看到的贡献解释清空成“未知”。
     */
    private suspend fun refreshPresenceContribution(screenActive: Boolean, now: Long, force: Boolean = false) {
        val container = agwContainer
        val settings = container.settings
        val interval = if (screenActive) POLL_INTERVAL_ACTIVE_MILLIS else POLL_INTERVAL_IDLE_MILLIS
        if (!force && now - settings.lastStatusPollAtMillis < interval) return
        settings.lastStatusPollAtMillis = now

        when (val result = container.api.fetchOwnPresenceContribution()) {
            is ApiResult.Ok -> {
                val lookup = result.value
                ServiceState.update {
                    it.copy(
                        contributionSupported = lookup.supported,
                        contributionWeight = lookup.contribution?.weight,
                        contributionReason = lookup.contribution?.contributionReason,
                    )
                }
                if (!lookup.supported) {
                    Log.d(TAG, "server 未返回 deviceContributions，按旧 server 降级")
                }
            }
            else -> Log.d(TAG, "读取 presence contribution 失败: ${result.describe()}")
        }
    }

    // ---------- 通知投递 ----------

    private suspend fun pollNotifications(screenActive: Boolean, now: Long, force: Boolean = false) {
        val container = agwContainer
        val settings = container.settings
        val interval = if (screenActive) POLL_INTERVAL_ACTIVE_MILLIS else POLL_INTERVAL_IDLE_MILLIS
        if (!force && now - settings.lastNotificationPollAtMillis < interval) return
        settings.lastNotificationPollAtMillis = now

        when (val result = container.api.fetchPendingNotifications(DeliveryPlanner.DEFAULT_MAX_PER_CYCLE)) {
            is ApiResult.Ok -> {
                // flush/网络请求可能已经花了几秒；server 是按响应时刻领取的。
                // 必须用收到响应后的时间判断 deliverAfter/expiresAt，否则刚到期通知会被 deferred
                // 且没有任何 ACK，最终只被租约反复恢复甚至过期。
                val planNow = System.currentTimeMillis()
                val persistedDelivered = container.delivered.snapshot()
                val activeNotificationTags = container.dispatcher.activeNotificationTags()
                val persistedTerminalActions = container.delivered.userActionSnapshot()
                val outboxTerminalActions = container.outbox.use { pendingTerminalUserAcks(it.items()) }
                val terminalUserActions = persistedTerminalActions.toMutableMap()
                for ((id, action) in outboxTerminalActions) {
                    if (terminalUserActions[id] != AckAction.DISMISSED) terminalUserActions[id] = action
                }
                if (activeNotificationTags == null) {
                    Log.w(TAG, "系统通知栏状态读取失败，按完整持久化缓存保守去重")
                }
                val suppressionIds = redeliverySuppressionIds(
                    persistedDelivered = persistedDelivered,
                    terminalUserActionIds = terminalUserActions.keys,
                    activeNotificationTags = activeNotificationTags,
                )
                val suppressedTerminal = result.value.filter { it.id in terminalUserActions.keys }
                val pending = result.value.filterNot { it.id in terminalUserActions.keys }
                val plan = DeliveryPlanner.plan(
                    nowMillis = planNow,
                    pending = pending,
                    // force-stop 会把应用通知从系统通知栏清掉。此时持久化 id 不能再 suppress，
                    // 否则 server 认为已确认但用户什么都看不到；只有仍在通知栏里的 id 才用于去重。
                    // activeNotificationTags 读取失败时 redeliverySuppressionIds 会保守退回完整缓存。
                    alreadyDelivered = suppressionIds,
                )
                var ackQueued = false
                for (n in suppressedTerminal) {
                    val action = terminalUserActions.getValue(n.id)
                    Log.d(TAG, "本地 ${action.wire} 终态证据抑制租约重投，补发该 ACK: ${n.id}")
                    enqueueAck(n.id, action, planNow, null)
                    ackQueued = true
                }
                for (request in plan.toShow) {
                    val shown = container.dispatcher.show(request)
                    if (shown) {
                        Log.d(TAG, "通知已展示: ${request.notification.id}")
                        container.delivered.markDelivered(request.notification.id)
                        enqueueAck(request.notification.id, AckAction.DELIVERED, planNow, null)
                    } else {
                        enqueueAck(request.notification.id, AckAction.FAILED, planNow, "notification permission denied")
                    }
                    ackQueued = true
                }
                for (n in plan.expired) {
                    enqueueAck(n.id, AckAction.FAILED, planNow, "expired")
                    ackQueued = true
                }
                for (n in plan.alreadyDelivered) {
                    // server 领取时已经先标 delivered；重复下发通常意味着它在等确认重试。
                    // 本地确认这条确实弹出过，必须补 ACK，否则 server 会把可靠的投递误判成丢失。
                    Log.d(TAG, "重复投递被本地持久化去重抑制，补发 delivered ACK: ${n.id}")
                    enqueueAck(n.id, AckAction.DELIVERED, planNow, null)
                    ackQueued = true
                }
                if (ackQueued) flushOutbox()
            }
            else -> Log.d(TAG, "拉取待投递通知失败: ${result.describe()}")
        }
    }

    private fun enqueueAck(notificationId: String, action: AckAction, now: Long, error: String?) {
        val ack = NotificationAck(
            notificationId = notificationId,
            deviceId = agwContainer.settings.deviceId,
            action = action,
            at = Rfc3339.fromMillis(now),
            error = error,
        )
        agwContainer.outbox.use { outbox ->
            outbox.enqueueAck(ack.toJson(), dedupeKey = "ack:$notificationId:${action.wire}", nowMillis = now)
        }
    }

    // ---------- 状态与通知文案 ----------

    private fun refreshForegroundNotificationNow() {
        val text = lastForegroundText ?: getString(R.string.fg_text_waiting)
        lastForegroundText = text
        agwContainer.dispatcher.updateForeground(text)
    }

    private fun updateForegroundNotification(collected: CollectedSignal) {
        val text = when {
            !collected.screen.screenOn -> getString(R.string.fg_text_screen_off)
            collected.screen.locked -> getString(R.string.fg_text_locked)
            else -> getString(R.string.fg_text_active, collected.packageName ?: getString(R.string.fg_text_unknown_app))
        }
        val permissionGranted = NotificationManagerCompat.from(this).areNotificationsEnabled()
        val permissionJustGranted = lastNotificationPermissionGranted == false && permissionGranted
        lastNotificationPermissionGranted = permissionGranted
        if (!permissionJustGranted && text == lastForegroundText) return
        lastForegroundText = text
        agwContainer.dispatcher.updateForeground(text)
    }

    private fun publishState(collected: CollectedSignal, uploaded: Boolean) {
        val container = agwContainer
        val settings = container.settings
        val outboxSnapshot = container.outbox.use { it.snapshot() }
        ServiceState.update {
            it.copy(
                running = true,
                screen = collected.screen,
                foregroundPackage = collected.packageName,
                category = collected.category,
                foregroundStreakSeconds = collected.summary.currentPackageStreakSeconds(),
                unlocksLast15m = collected.signal.signals.unlocksLast15m ?: 0,
                lastSignalAtMillis = settings.lastSignalAtMillis,
                lastUploadAtMillis = settings.lastUploadAtMillis,
                lastUploadError = settings.lastUploadError,
                queuedSignals = outboxSnapshot.items.count { item -> item.kind == OutboxKind.SIGNAL },
                queuedAcks = outboxSnapshot.items.count { item -> item.kind == OutboxKind.ACK },
                notificationPermissionGranted = NotificationManagerCompat.from(this).areNotificationsEnabled(),
                usageAccessGranted = UsageAccess.isGranted(this),
                batteryOptimizationIgnored = KeepAliveManager.isIgnoringBatteryOptimizations(this),
                serverUrl = settings.serverUrl,
                deviceId = settings.deviceId,
            )
        }
        if (!uploaded) Log.d(TAG, "本轮上报未全部成功，队列积压 ${outboxSnapshot.items.size}")
    }

    private fun stopCollection() {
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    private fun decodeSignal(payload: String): RawSignal? =
        runCatching { AgwJson.decodeFromString(RawSignal.serializer(), payload) }.getOrNull()

    private fun decodeAck(payload: String): NotificationAck? =
        runCatching { AgwJson.decodeFromString(NotificationAck.serializer(), payload) }.getOrNull()

    companion object {
        private const val TAG = "AgwService"

        const val ACTION_START = "com.attentiongateway.android.action.START"
        const val ACTION_STOP = "com.attentiongateway.android.action.STOP"
        const val ACTION_FLUSH = "com.attentiongateway.android.action.FLUSH"
        const val ACTION_REFRESH_FOREGROUND = "com.attentiongateway.android.action.REFRESH_FOREGROUND"

        /** 拉通知的节奏：亮屏 60 秒一轮，锁屏 5 分钟一轮（对齐心跳的省电思路）。 */
        private const val POLL_INTERVAL_ACTIVE_MILLIS = 60_000L
        private const val POLL_INTERVAL_IDLE_MILLIS = 300_000L

        private const val DEFAULT_RETRY_MILLIS = 30_000L

        /** 这些 HTTP 码说明报文本身有问题，重试多少次都一样。 */
        private val POISON_HTTP_CODES = setOf(400, 404, 405, 409, 413, 415, 422)

        @Volatile
        var isRunning: Boolean = false
            private set

        /**
         * 启动采集。任何失败都只记日志：调用方可能是广播接收器，不能因为它崩掉。
         * 真正保证最终启动的是 KeepAliveJobService 看门狗。
         */
        fun start(context: Context) {
            if (isRunning) return
            val intent = Intent(context, SignalService::class.java).setAction(ACTION_START)
            try {
                ContextCompat.startForegroundService(context, intent)
            } catch (e: Exception) {
                Log.e(TAG, "启动前台服务失败", e)
            }
        }

        /** 让在跑的服务立刻做一次「采集 + 上报」，用于「立即上报」按钮和通知回执后的催促。 */
        fun flushNow(context: Context) {
            if (!isRunning) return
            runCatching {
                ContextCompat.startForegroundService(
                    context,
                    Intent(context, SignalService::class.java).setAction(ACTION_FLUSH),
                )
            }
        }

        /** 权限刚恢复时立刻重发前台通知；不能排在一次可能受网络阻塞的完整 tick 后面。 */
        fun refreshForegroundNow(context: Context) {
            if (!isRunning) return
            runCatching {
                context.startService(Intent(context, SignalService::class.java).setAction(ACTION_REFRESH_FOREGROUND))
            }
        }

        /** 用户主动停止：清掉开关并停服务。 */
        fun stop(context: Context) {
            context.agwContainer.settings.collectionEnabled = false
            runCatching { context.stopService(Intent(context, SignalService::class.java)) }
            ServiceState.update { it.copy(running = false).withoutContribution() }
        }
    }
}
