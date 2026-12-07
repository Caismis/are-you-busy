package com.attentiongateway.android.ui

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.Bundle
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
import com.attentiongateway.android.keepalive.KeepAliveManager
import com.attentiongateway.android.service.NotificationDispatcher
import com.attentiongateway.android.service.ServiceSnapshot
import com.attentiongateway.android.service.ServiceState
import com.attentiongateway.android.service.SignalService
import com.attentiongateway.core.heartbeat.ScreenSnapshot
import com.attentiongateway.core.model.AckAction
import com.attentiongateway.core.model.AppCategory
import com.attentiongateway.core.model.NotificationAck
import com.attentiongateway.core.time.Rfc3339
import kotlinx.coroutines.launch

/**
 * 主界面：诊断面板 + 开关。
 *
 * 它不呈现「用户忙不忙」——那是 server 的判断，客户端显示了反而会误导。
 * 这里只如实展示「客户端采集到了什么、送到哪儿了、卡在哪」，
 * 用户排查保活/权限问题时需要的正是这些。
 */
class MainActivity : AppCompatActivity() {

    private val container by lazy { agwContainer }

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
    private lateinit var btnStart: android.widget.Button
    private lateinit var btnStop: android.widget.Button
    private lateinit var btnFlush: android.widget.Button
    private lateinit var tvPermissions: TextView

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
    }

    // ---------- 界面 ----------

    private fun buildContent(): ScrollView {
        val column = pageColumn()
        column.addView(bodyText(getString(R.string.app_name), muted = false, sizeSp = 22f))
        column.addView(bodyText("只上报原始信号，忙碌判断在 server 侧", muted = true))

        column.addView(sectionTitle("当前状态"))
        tvService = rowValue("未运行")
        tvScreen = rowValue()
        tvForeground = rowValue()
        tvCategory = rowValue()
        tvUsage = rowValue()
        tvQueue = rowValue()
        tvLastSignal = rowValue()
        tvLastUpload = rowValue()
        tvError = rowValue()
        column.addView(valueRow(rowLabel("采集服务"), tvService))
        column.addView(valueRow(rowLabel("屏幕"), tvScreen))
        column.addView(valueRow(rowLabel("前台应用"), tvForeground))
        column.addView(valueRow(rowLabel("分类"), tvCategory))
        column.addView(valueRow(rowLabel("本次连续使用"), tvUsage))
        column.addView(valueRow(rowLabel("待上传 / 待回执"), tvQueue))
        column.addView(valueRow(rowLabel("最近采样"), tvLastSignal))
        column.addView(valueRow(rowLabel("最近上报"), tvLastUpload))
        column.addView(valueRow(rowLabel("最近错误"), tvError))

        btnStart = actionButton("启动采集") { startCollection() }
        btnStop = actionButton("暂停") { SignalService.stop(this); renderPermissions() }
        btnFlush = actionButton("立即上报") { SignalService.flushNow(this) }
        column.addView(buttonRow(btnStart, btnStop, btnFlush))

        column.addView(sectionTitle("权限与保活"))
        tvPermissions = bodyText("")
        column.addView(tvPermissions)
        column.addView(
            buttonRow(
                actionButton("保活设置") { startActivity(Intent(this, KeepAliveActivity::class.java)) },
                actionButton("应用详情") { KeepAliveManager.openIntent(this, KeepAliveManager.appDetailsIntent(this)) },
            ),
        )

        column.addView(sectionTitle("连接"))
        tvServer = rowValue()
        tvDevice = rowValue()
        column.addView(valueRow(rowLabel("服务器"), tvServer))
        column.addView(valueRow(rowLabel("设备 ID"), tvDevice))
        column.addView(buttonRow(actionButton("修改服务器 / Token") { editConfig() }))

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
        val usage = com.attentiongateway.android.collect.UsageAccess.isGranted(this)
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
        val urlField = android.widget.EditText(this).apply {
            setText(container.settings.serverUrl)
            hint = "http://192.168.1.2:8080"
        }
        val tokenField = android.widget.EditText(this).apply {
            setText(container.settings.token)
            hint = "AGW_TOKEN（server 未开鉴权可留空）"
        }
        val form = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(24), dp(8), dp(24), 0)
            addView(rowLabel("服务器地址"))
            addView(urlField)
            addView(spacing(this@MainActivity, 8))
            addView(rowLabel("Bearer Token"))
            addView(tokenField)
        }
        AlertDialog.Builder(this)
            .setTitle("连接设置")
            .setView(form)
            .setPositiveButton("保存") { _, _ ->
                container.settings.serverUrl = urlField.text.toString()
                container.settings.token = tokenField.text.toString()
                render(ServiceState.current())
                if (container.settings.collectionEnabled) SignalService.start(this)
                else SignalService.flushNow(this)
            }
            .setNegativeButton("取消", null)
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
        !screen.screenOn -> "熄屏"
        screen.locked -> "锁屏界面"
        else -> "亮屏使用中"
    }

    private fun categoryText(category: AppCategory): String = when (category) {
        AppCategory.WORK -> "工作"
        AppCategory.COMMUNICATION -> "通信"
        AppCategory.ENTERTAINMENT -> "娱乐"
        AppCategory.OTHER -> "其他"
    }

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