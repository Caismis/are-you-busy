package com.attentiongateway.android.ui

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.Bundle
import android.widget.Button
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AlertDialog
import androidx.appcompat.app.AppCompatActivity
import androidx.core.content.ContextCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.lifecycleScope
import androidx.lifecycle.repeatOnLifecycle
import com.attentiongateway.android.R
import com.attentiongateway.android.agwContainer
import com.attentiongateway.android.collect.UsageAccess
import com.attentiongateway.android.keepalive.KeepAliveManager
import com.attentiongateway.android.service.NotificationDispatcher
import com.attentiongateway.android.service.ServiceSnapshot
import com.attentiongateway.android.service.ServiceState
import com.attentiongateway.android.service.SignalService
import com.attentiongateway.core.api.ConnectionSummary
import com.attentiongateway.core.api.ConnectionTestResult
import com.attentiongateway.core.api.ProbeError
import com.attentiongateway.core.api.ProbeResult
import com.attentiongateway.core.api.UrlProblem
import com.attentiongateway.core.heartbeat.ScreenSnapshot
import com.attentiongateway.core.model.AckAction
import com.attentiongateway.core.model.AppCategory
import com.attentiongateway.core.model.NotificationAck
import com.attentiongateway.core.time.Rfc3339
import kotlinx.coroutines.launch

/**
 * 主界面：诊断面板 + 开关 + 连接测试。
 *
 * 它不呈现「用户忙不忙」——那是 server 的判断，客户端显示了反而会误导。
 * 这里只如实展示「客户端采集到了什么、送到哪儿了、卡在哪」，
 * 用户排查保活/权限问题时需要的正是这些。
 *
 * 所有文案走资源文件（values/ 英文默认，values-zh/ 中文），不在这里硬编码。
 */
class MainActivity : AppCompatActivity() {

    private val container by lazy { agwContainer }
    /** 与 app 容器共用同一个实例，避免每次测试都新建 OkHttp 客户端与连接池。 */
    private val connectionTester by lazy { container.connectionTester }

    private lateinit var tvService: TextView
    private lateinit var tvScreen: TextView
    private lateinit var tvForeground: TextView
    private lateinit var tvCategory: TextView
    private lateinit var tvUsage: TextView
    private lateinit var tvQueue: TextView
    private lateinit var tvLastSignal: TextView
    private lateinit var tvLastUpload: TextView
    private lateinit var tvError: TextView
    private lateinit var tvServer: TextView
    private lateinit var tvDevice: TextView
    private lateinit var tvConnResult: TextView
    private lateinit var btnStart: Button
    private lateinit var btnStop: Button
    private lateinit var btnFlush: Button
    private lateinit var btnTestConnection: Button
    private lateinit var tvPermissions: TextView

    /** 连接测试进行中：防止连点重复发请求。 */
    private var connectionTestInFlight = false

    /** token 被清掉的提示每次进程只弹一次。 */
    private var tokenResetWarningShown = false

    private val notificationPermissionLauncher =
        registerForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
            if (granted) SignalService.start(this) else renderPermissions()
        }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(buildContent())
        handleNotificationIntent(intent)

        lifecycleScope.launch {
            repeatOnLifecycle(Lifecycle.State.STARTED) {
                ServiceState.state.collect { snapshot -> render(snapshot) }
            }
        }
    }

    override fun onNewIntent(intent: Intent?) {
        super.onNewIntent(intent)
        handleNotificationIntent(intent)
    }

    override fun onResume() {
        super.onResume()
        renderPermissions()
        render(ServiceState.current())
        warnIfTokenWasReset()
    }

    /**
     * token 解密失败（旧版本残留、Keystore 被系统重置、备份恢复后密钥不匹配）时提示一次。
     *
     * 提示只在「确实有 token 被清掉」时出现——首次安装没有 token 是正常状态，不该打扰用户。
     * 用一个进程内标记保证每次启动最多弹一次，不重复骚扰。
     */
    private fun warnIfTokenWasReset() {
        if (tokenResetWarningShown) return
        if (!container.settings.tokenWasReset()) return
        tokenResetWarningShown = true
        AlertDialog.Builder(this)
            .setMessage(getString(R.string.msg_token_reset))
            .setPositiveButton(android.R.string.ok, null)
            .show()
    }

    // ---------- 界面 ----------

    private fun buildContent(): ScrollView {
        val column = pageColumn()
        column.addView(bodyText(getString(R.string.app_name), muted = false, sizeSp = 22f))
        column.addView(bodyText(getString(R.string.main_subtitle), muted = true))

        column.addView(sectionTitle(getString(R.string.section_status)))
        tvService = rowValue(getString(R.string.state_stopped))
        tvScreen = rowValue()
        tvForeground = rowValue()
        tvCategory = rowValue()
        tvUsage = rowValue()
        tvQueue = rowValue()
        tvLastSignal = rowValue()
        tvLastUpload = rowValue()
        tvError = rowValue()
        column.addView(valueRow(rowLabel(getString(R.string.label_service)), tvService))
        column.addView(valueRow(rowLabel(getString(R.string.label_screen)), tvScreen))
        column.addView(valueRow(rowLabel(getString(R.string.label_foreground)), tvForeground))
        column.addView(valueRow(rowLabel(getString(R.string.label_category)), tvCategory))
        column.addView(valueRow(rowLabel(getString(R.string.label_streak)), tvUsage))
        column.addView(valueRow(rowLabel(getString(R.string.label_queue)), tvQueue))
        column.addView(valueRow(rowLabel(getString(R.string.label_last_signal)), tvLastSignal))
        column.addView(valueRow(rowLabel(getString(R.string.label_last_upload)), tvLastUpload))
        column.addView(valueRow(rowLabel(getString(R.string.label_last_error)), tvError))

        btnStart = actionButton(getString(R.string.action_start)) { startCollection() }
        btnStop = actionButton(getString(R.string.action_stop)) {
            SignalService.stop(this)
            renderPermissions()
        }
        btnFlush = actionButton(getString(R.string.action_flush)) { SignalService.flushNow(this) }
        column.addView(buttonRow(btnStart, btnStop, btnFlush))

        column.addView(sectionTitle(getString(R.string.section_permissions)))
        tvPermissions = bodyText("")
        column.addView(tvPermissions)
        column.addView(
            buttonRow(
                actionButton(getString(R.string.action_keep_alive)) {
                    startActivity(Intent(this, KeepAliveActivity::class.java))
                },
                actionButton(getString(R.string.action_app_details)) {
                    KeepAliveManager.openIntent(this, KeepAliveManager.appDetailsIntent(this))
                },
            ),
        )

        column.addView(sectionTitle(getString(R.string.section_connection)))
        tvServer = rowValue()
        tvDevice = rowValue()
        tvConnResult = bodyText(getString(R.string.conn_not_run), muted = true)
        column.addView(valueRow(rowLabel(getString(R.string.label_server)), tvServer))
        column.addView(valueRow(rowLabel(getString(R.string.label_device_id)), tvDevice))
        column.addView(spacing(this, 6))
        column.addView(tvConnResult)

        btnTestConnection = actionButton(getString(R.string.action_test_connection)) { testConnection() }
        column.addView(
            buttonRow(
                btnTestConnection,
                actionButton(getString(R.string.action_edit_config)) { editConfig() },
                actionButton(getString(R.string.action_language)) { showLanguageDialog() },
            ),
        )

        val scroll = ScrollView(this)
        scroll.addView(column)
        return scroll
    }

    private fun render(snapshot: ServiceSnapshot) {
        tvService.text = getString(if (snapshot.running) R.string.state_running else R.string.state_stopped)
        tvScreen.text = screenText(snapshot.screen)
        tvForeground.text = snapshot.foregroundPackage ?: getString(R.string.value_foreground_unknown)
        tvCategory.text = categoryText(snapshot.category)
        val streak = snapshot.foregroundStreakSeconds
        tvUsage.text = getString(R.string.value_duration, streak / 60, streak % 60)
        tvQueue.text = getString(R.string.value_queue, snapshot.queuedSignals, snapshot.queuedAcks)
        tvLastSignal.text = timeText(snapshot.lastSignalAtMillis)
        tvLastUpload.text = timeText(snapshot.lastUploadAtMillis)
        tvError.text = snapshot.lastUploadError ?: getString(R.string.value_none)
        tvServer.text = snapshot.serverUrl.ifBlank { container.settings.serverUrl }
        tvDevice.text = snapshot.deviceId.ifBlank { container.settings.deviceId }

        btnStart.isEnabled = !snapshot.running
        btnStop.isEnabled = snapshot.running
        btnFlush.isEnabled = snapshot.running
    }

    private fun renderPermissions() {
        val notif = KeepAliveManager.notificationsEnabled(this)
        val usage = UsageAccess.isGranted(this)
        val battery = KeepAliveManager.isIgnoringBatteryOptimizations(this)
        val lines = listOf(
            getString(
                R.string.perm_line,
                getString(R.string.perm_notification),
                getString(if (notif) R.string.state_notification_on else R.string.state_notification_off),
            ),
            getString(
                R.string.perm_line,
                getString(R.string.perm_usage_access),
                getString(if (usage) R.string.state_usage_on else R.string.state_usage_off),
            ),
            getString(
                R.string.perm_line,
                getString(R.string.perm_battery),
                getString(if (battery) R.string.state_battery_on else R.string.state_battery_off),
            ),
        )
        tvPermissions.text = lines.joinToString("\n")
    }

    // ---------- 测试连接 ----------

    /**
     * 点「测试连接」：先 `/healthz`（免认证），再带 token 打 `/api/v1/status`。
     *
     * 在协程里跑，不阻塞 UI。结果四段信息都展示：成功/失败、失败原因、HTTP 状态码、各自耗时——
     * 用户能立刻区分「地址写错了」「server 没起」「token 不对」这三种完全不同的故障，
     * 而不是等上报失败几天后再来猜。
     */
    private fun testConnection() {
        if (connectionTestInFlight) return
        connectionTestInFlight = true
        btnTestConnection.isEnabled = false
        tvConnResult.text = getString(R.string.conn_testing)

        // 用当前**已保存**的配置测；用户在对话框里改完保存后再点，就是新配置
        val url = container.settings.serverUrl
        val token = container.settings.token

        lifecycleScope.launch {
            val result = runCatching { connectionTester.test(url, token) }
                .getOrElse { e ->
                    // 测试本身崩了也不能让界面卡在「测试中…」
                    ConnectionTestResult(
                        health = ProbeResult(null, 0, ProbeError.Network(e.message ?: e.javaClass.simpleName)),
                    )
                }
            tvConnResult.text = describe(result)
            connectionTestInFlight = false
            btnTestConnection.isEnabled = true
        }
    }

    /**
     * 把 [ConnectionTestResult] 渲染成本地化文本。
     *
     * 判定逻辑（[ConnectionSummary]）在 core 里有单测；这里只做「枚举 → 资源」的映射，
     * 顺便把状态码和耗时拼进去。
     */
    private fun describe(result: ConnectionTestResult): String {
        val health = result.health
        val status = result.status
        return when (result.summary) {
            ConnectionSummary.BAD_URL -> when (result.urlProblem) {
                UrlProblem.EMPTY -> getString(R.string.conn_bad_url_empty)
                UrlProblem.UNSUPPORTED_SCHEME -> getString(R.string.conn_bad_url_scheme)
                UrlProblem.NO_HOST -> getString(R.string.conn_bad_url_host)
                UrlProblem.BAD_PORT -> getString(R.string.conn_bad_url_port)
                null -> getString(R.string.conn_bad_url_empty)
            }

            ConnectionSummary.NOT_RUN -> getString(R.string.conn_not_run)

            ConnectionSummary.HEALTH_FAILED -> describeProbe(health, isHealth = true)

            ConnectionSummary.STATUS_NOT_RUN -> getString(R.string.conn_status_not_run)

            ConnectionSummary.UNAUTHORIZED -> {
                val code = (status?.error as? ProbeError.Unauthorized)?.code ?: status?.httpStatus ?: 401
                getString(R.string.conn_unauthorized, code)
            }

            ConnectionSummary.STATUS_BAD_STATUS -> {
                val code = (status?.error as? ProbeError.HttpStatus)?.code ?: status?.httpStatus ?: 0
                getString(R.string.conn_status_status, code)
            }

            ConnectionSummary.STATUS_FAILED -> describeProbe(status, isHealth = false)

            ConnectionSummary.OK -> getString(
                R.string.conn_ok,
                health?.latencyMillis ?: 0L,
                status?.latencyMillis ?: 0L,
            )
        }
    }

    private fun describeProbe(probe: ProbeResult?, isHealth: Boolean): String {
        val error = probe?.error
        return when (error) {
            is ProbeError.Timeout -> getString(
                if (isHealth) R.string.conn_health_timeout else R.string.conn_status_timeout,
                error.millis,
            )

            is ProbeError.Network -> getString(
                if (isHealth) R.string.conn_health_network else R.string.conn_status_network,
                error.message,
            )

            is ProbeError.HttpStatus -> getString(
                if (isHealth) R.string.conn_health_status else R.string.conn_status_status,
                error.code,
            )

            is ProbeError.Unauthorized -> getString(R.string.conn_unauthorized, error.code)

            is ProbeError.Malformed -> getString(R.string.conn_health_malformed)

            null -> getString(
                if (isHealth) R.string.conn_health_status else R.string.conn_status_status,
                probe?.httpStatus ?: 0,
            )
        }
    }

    // ---------- 动作 ----------

    private fun startCollection() {
        val needsPermission = Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS) !=
            PackageManager.PERMISSION_GRANTED
        if (needsPermission) {
            // 通知权限不影响采集，但影响投递；先采集起来，同时把权限要了
            SignalService.start(this)
            notificationPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
        } else {
            SignalService.start(this)
        }
        ServiceState.update { it.copy(running = SignalService.isRunning) }
    }

    private fun editConfig() {
        val urlField = EditText(this).apply {
            setText(container.settings.serverUrl)
            hint = getString(R.string.hint_server_url)
            setSingleLine(true)
        }
        val tokenField = EditText(this).apply {
            setText(container.settings.token)
            hint = getString(R.string.hint_token)
            setSingleLine(true)
            // token 不显示明文：肩窥场景很现实
            inputType = android.text.InputType.TYPE_CLASS_TEXT or
                android.text.InputType.TYPE_TEXT_VARIATION_PASSWORD
        }
        val form = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(24), dp(8), dp(24), 0)
            addView(rowLabel(getString(R.string.label_server_url)))
            addView(urlField)
            addView(spacing(this@MainActivity, 8))
            addView(rowLabel(getString(R.string.label_token)))
            addView(tokenField)
        }
        AlertDialog.Builder(this)
            .setTitle(getString(R.string.dialog_config_title))
            .setView(form)
            .setPositiveButton(getString(R.string.action_save)) { _, _ ->
                container.settings.serverUrl = urlField.text.toString()
                val saved = container.settings.saveToken(tokenField.text.toString())
                if (!saved) {
                    AlertDialog.Builder(this)
                        .setMessage(getString(R.string.msg_token_save_failed))
                        .setPositiveButton(android.R.string.ok, null)
                        .show()
                }
                render(ServiceState.current())
                if (container.settings.collectionEnabled) SignalService.start(this)
                else SignalService.flushNow(this)
            }
            .setNegativeButton(getString(R.string.action_cancel), null)
            .show()
    }

    /**
     * 语言切换对话框。选项由 [LanguageManager.SUPPORTED_TAGS] 决定，
     * 文案全部来自资源，切完立即生效（AndroidX 会重建界面）。
     */
    private fun showLanguageDialog() {
        val tags = LanguageManager.SUPPORTED_TAGS
        val labels = tags.map { tag ->
            when (tag) {
                "" -> getString(R.string.language_system)
                "en" -> getString(R.string.language_english)
                "zh" -> getString(R.string.language_chinese)
                else -> tag
            }
        }.toTypedArray()

        val current = LanguageManager.currentTag()
        val checked = tags.indexOf(current).coerceAtLeast(0)

        AlertDialog.Builder(this)
            .setTitle(getString(R.string.dialog_language_title))
            .setSingleChoiceItems(labels, checked) { dialog, which ->
                LanguageManager.select(this, container.settings, tags[which])
                dialog.dismiss()
            }
            .show()
    }

    /**
     * 用户从通知栏点进来 → 记一次 read。
     *
     * 之所以在 Activity 里做而不是通知的 contentIntent 走广播：
     * Android 10+ 禁止后台启动界面，从广播拉 Activity 很容易失败；点开本身就是拉起 Activity，
     * 在这里记最可靠。extra 用完就删，防止旋转/重建时重复上报。
     */
    private fun handleNotificationIntent(intent: Intent?) {
        val id = intent?.getStringExtra(NotificationDispatcher.EXTRA_NOTIFICATION_ID)
        if (id.isNullOrBlank()) return
        intent.removeExtra(NotificationDispatcher.EXTRA_NOTIFICATION_ID)

        val now = System.currentTimeMillis()
        val ack = NotificationAck(
            notificationId = id,
            deviceId = container.settings.deviceId,
            action = AckAction.READ,
            at = Rfc3339.fromMillis(now),
        )
        container.outbox.use {
            it.enqueueAck(ack.toJson(), dedupeKey = "ack:$id:${AckAction.READ.wire}", nowMillis = now)
        }
        container.dispatcher.cancel(id)
        SignalService.flushNow(this)
    }

    // ---------- 文案 ----------

    private fun screenText(screen: ScreenSnapshot?): String = when {
        screen == null -> getString(R.string.value_unknown)
        !screen.screenOn -> getString(R.string.screen_off)
        screen.locked -> getString(R.string.screen_locked)
        else -> getString(R.string.screen_active)
    }

    private fun categoryText(category: AppCategory): String = getString(
        when (category) {
            AppCategory.WORK -> R.string.category_work
            AppCategory.COMMUNICATION -> R.string.category_communication
            AppCategory.ENTERTAINMENT -> R.string.category_entertainment
            AppCategory.OTHER -> R.string.category_other
        },
    )

    private fun timeText(millis: Long): String {
        if (millis <= 0L) return getString(R.string.value_never)
        val seconds = (System.currentTimeMillis() - millis) / 1000L
        return when {
            seconds < 60 -> getString(R.string.time_seconds_ago, seconds)
            seconds < 3600 -> getString(R.string.time_minutes_ago, seconds / 60)
            else -> getString(R.string.time_hours_ago, seconds / 3600)
        }
    }
}