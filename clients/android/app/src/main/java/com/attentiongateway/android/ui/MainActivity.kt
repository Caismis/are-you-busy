package com.attentiongateway.android.ui

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.Bundle
import android.text.InputType
import android.util.Log
import android.view.Gravity
import android.view.View
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AlertDialog
import androidx.appcompat.app.AppCompatActivity
import androidx.appcompat.widget.SwitchCompat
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
import com.attentiongateway.android.service.withoutContribution
import com.attentiongateway.core.api.ConnectionSummary
import com.attentiongateway.core.api.ConnectionTestResult
import com.attentiongateway.core.api.ContributionDisplay
import com.attentiongateway.core.api.ContributionDisplayState
import com.attentiongateway.core.api.GatewayErrorClassifier
import com.attentiongateway.core.api.GatewayErrorKind
import com.attentiongateway.core.api.PresenceContributionPresenter
import com.attentiongateway.core.api.ProbeError
import com.attentiongateway.core.api.ProbeResult
import com.attentiongateway.core.api.ServerUrl
import com.attentiongateway.core.api.UrlProblem
import com.attentiongateway.core.heartbeat.ScreenSnapshot
import com.attentiongateway.core.model.AckAction
import com.attentiongateway.core.model.AppCategory
import com.attentiongateway.core.model.NotificationAck
import com.attentiongateway.core.notify.NotificationIntentTokens
import com.attentiongateway.core.time.Rfc3339
import kotlinx.coroutines.launch

/**
 * 主界面，按 docs/DESIGN.md 的四段结构组织：
 *
 *   状态条（常驻，不随内容滚动）
 *   ├ 采集
 *   ├ 连接
 *   ├ 保活
 *   └ 诊断（放最后，排障才用）
 *
 * 布局按 Material 3 走：单栏、设置项「标题+说明」在左、控件在右、触控目标 ≥ 48dp。
 * 统一的是配色、尺度、状态语义和四段结构，不是照搬桌面的两栏。
 *
 * 界面不呈现「用户忙不忙」——那是网关的判断，客户端显示了反而会误导。
 * 这里只展示「采到了什么、送到哪儿了、卡在哪」。
 */
class MainActivity : AppCompatActivity() {

    private val container by lazy { agwContainer }
    private val connectionTester by lazy { container.connectionTester }

    // ---- 状态条 ----
    private lateinit var statusDotHost: LinearLayout
    private lateinit var tvStatusTitle: TextView
    private lateinit var tvStatusDetail: TextView

    // ---- 采集 ----
    private lateinit var switchCollect: SwitchCompat

    // ---- 连接 ----
    private lateinit var tvServerAddress: TextView
    private lateinit var tvTokenState: TextView
    private lateinit var tvDeviceId: TextView
    private lateinit var tvConnResult: TextView
    private lateinit var btnTestConnection: android.widget.Button

    // ---- 保活 ----
    private lateinit var rowNotifStatus: TextView
    private lateinit var btnNotif: android.widget.Button
    private lateinit var rowUsageStatus: TextView
    private lateinit var btnUsage: android.widget.Button
    private lateinit var rowBatteryStatus: TextView
    private lateinit var btnBattery: android.widget.Button
    private lateinit var tvAutostartDesc: TextView

    // ---- 诊断 ----
    private lateinit var tvDiagForeground: TextView
    private lateinit var tvDiagCategory: TextView
    private lateinit var tvDiagStreak: TextView
    private lateinit var tvDiagUnlocks: TextView
    private lateinit var tvDiagQueue: TextView
    private lateinit var tvDiagLastUpload: TextView
    private lateinit var tvDiagContribution: TextView
    private lateinit var tvDiagError: TextView
    private lateinit var btnUploadNow: android.widget.Button

    private var connectionTestInFlight = false
    private var tokenResetWarningShown = false
    private var startCollectionAfterNotificationPermission = false

    /** 保存配置时用：只有地址变了才写盘，避免每次点「保存」都触发一次写。 */
    private var lastConnectionTestText: String? = null

    private val notificationPermissionLauncher =
        registerForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
            val shouldStartCollection = startCollectionAfterNotificationPermission
            startCollectionAfterNotificationPermission = false
            if (granted) {
                if (shouldStartCollection) {
                    switchCollect.isChecked = true
                    SignalService.start(this)
                }
                // 服务已在跑时立刻重发前台通知；权限申请也可能来自保活设置行。
                SignalService.refreshForegroundNow(this)
            }
            refreshKeepAlive()
        }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        // 语言切换只重建 Activity、不杀进程，Application.onCreate 不会重跑，
        // 通道名就会停在旧语言。平台实证（API 34 emulator）：同名重建通道
        // 会更新名称/描述（只有 importance 等行为字段锁定），所以在 Activity
        // 重建点按当前 locale 重建一次通道——幂等，且不会清用户通道设置。
        NotificationDispatcher.ensureChannels(this)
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
        render(ServiceState.current())
        refreshKeepAlive()
        warnIfTokenWasReset()
    }

    // ======================= 布局 =======================

    private fun buildContent(): LinearLayout {
        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(ContextCompat.getColor(this@MainActivity, R.color.agw_background))
        }

        // 状态条常驻在顶部，不随内容滚动（DESIGN.md：状态可见优先）
        root.addView(buildStatusBar())

        val page = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        // weight=1：状态条固定高度，其余内容占满并滚动
        val scrollParams = LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            0,
            1f,
        )
        root.addView(pageScroll(page), scrollParams)

        page.addView(buildCollectionSection())
        page.addView(buildConnectionSection())
        page.addView(buildKeepAliveSection())
        page.addView(buildDiagnosticsSection())

        // 页面底部留白，避免最后一张卡片贴住导航栏
        page.addView(View(this).apply {
            layoutParams = LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, dp(24))
        })

        return root
    }

    /**
     * 顶部状态条：第一行结论（● 采集中），第二行细节（屏幕 · 最近上报 · 待传）。
     * 状态色只落在指示点和状态名上，不铺满整条。
     */
    private fun buildStatusBar(): LinearLayout {
        val bar = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            background = ContextCompat.getDrawable(this@MainActivity, R.drawable.agw_status_bar_bg)
            setPadding(dimenPx(R.dimen.agw_space_l), dimenPx(R.dimen.agw_space_m),
                dimenPx(R.dimen.agw_space_l), dimenPx(R.dimen.agw_space_m))
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT,
            ).apply {
                val m = dimenPx(R.dimen.agw_space_m)
                setMargins(m, dimenPx(R.dimen.agw_space_s), m, 0)
            }
        }

        statusDotHost = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        tvStatusTitle = text(getString(R.string.status_stopped), R.dimen.agw_text_subtitle, R.color.agw_text_secondary, bold = true).apply {
            // 采集/停止是核心状态变化；只给结论行设 live region，避免队列细节变化反复播报。
            accessibilityLiveRegion = View.ACCESSIBILITY_LIVE_REGION_POLITE
        }
        statusDotHost.addView(statusDot(StatusTone.NEUTRAL))
        statusDotHost.addView(tvStatusTitle)
        bar.addView(statusDotHost)

        tvStatusDetail = text(getString(R.string.status_paused_hint), R.dimen.agw_text_caption, R.color.agw_text_secondary).apply {
            setPadding(0, dp(6), 0, 0)
        }
        bar.addView(tvStatusDetail)
        return bar
    }

    /** 分组 1：采集。开关即时生效（DESIGN.md：开关即时保存）。 */
    private fun buildCollectionSection(): LinearLayout {
        val section = section()
        section.addView(groupTitle(getString(R.string.group_collection)))

        val card = card()
        switchCollect = toggleSwitch(container.settings.collectionEnabled) { checked -> onCollectToggled(checked) }.apply {
            contentDescription = getString(R.string.collection_toggle_title)
        }
        card.addView(settingRow(
            getString(R.string.collection_toggle_title),
            getString(R.string.collection_toggle_desc),
            switchCollect,
        ))
        section.addView(card)
        return section
    }

    /** 分组 2：连接。地址/凭证用「修改」对话框（文本用按钮保存），测试连接即时执行。 */
    private fun buildConnectionSection(): LinearLayout {
        val section = section()
        section.addView(groupTitle(getString(R.string.group_connection)))

        val card = card()

        // 网关地址
        val addressBlock = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        addressBlock.addView(itemTitle(getString(R.string.connection_server_title)))
        addressBlock.addView(itemDescription(getString(R.string.connection_server_desc)))
        tvServerAddress = readOnlyField("")
        addressBlock.addView(tvServerAddress, LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            LinearLayout.LayoutParams.WRAP_CONTENT,
        ).apply { topMargin = dimenPx(R.dimen.agw_space_s) })
        card.addView(addressBlock)

        card.addView(divider())

        // 访问凭证：只显示状态，不回显明文
        val tokenBlock = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        tokenBlock.addView(itemTitle(getString(R.string.connection_token_title)))
        tokenBlock.addView(itemDescription(getString(R.string.connection_token_desc)))
        tvTokenState = text("", R.dimen.agw_text_body, R.color.agw_text_secondary).apply {
            setPadding(0, dp(6), 0, 0)
        }
        tokenBlock.addView(tvTokenState)
        card.addView(tokenBlock)

        card.addView(buttonRow(
            primaryButton(getString(R.string.action_change)) { editConnection() },
            secondaryButton(getString(R.string.action_test_connection)) { testConnection() },
        ).also { row ->
            btnTestConnection = row.getChildAt(1) as android.widget.Button
        })

        // 测试结果紧贴按钮下方：成功绿色、失败危险色，但一定带文字
        tvConnResult = text(getString(R.string.conn_not_run), R.dimen.agw_text_caption, R.color.agw_text_secondary).apply {
            setPadding(0, dimenPx(R.dimen.agw_space_s), 0, 0)
        }
        card.addView(tvConnResult)

        card.addView(divider())

        // 设备标识：只读
        card.addView(settingRow(getString(R.string.connection_device_title), getString(R.string.connection_device_desc)))
        tvDeviceId = readOnlyField("")
        card.addView(tvDeviceId)

        section.addView(card)
        return section
    }

    /** 分组 3：保活。每项 = 状态 + 操作按钮，状态用文字+颜色，不靠颜色单独表达。 */
    private fun buildKeepAliveSection(): LinearLayout {
        val section = section()
        section.addView(groupTitle(getString(R.string.group_keepalive)))

        val card = card()

        // 通知权限
        val notifRow = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        notifRow.addView(itemTitle(getString(R.string.keepalive_notif_title)))
        rowNotifStatus = text("", R.dimen.agw_text_caption, R.color.agw_text_secondary).apply {
            setPadding(0, dp(2), 0, 0)
        }
        notifRow.addView(rowNotifStatus)
        btnNotif = secondaryButton(getString(R.string.keepalive_notif_action)) { openNotificationSettings() }
        notifRow.addView(btnNotif, LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT).apply {
            topMargin = dimenPx(R.dimen.agw_space_s)
        })
        card.addView(notifRow)

        card.addView(divider())

        // 使用情况访问
        val usageRow = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        usageRow.addView(itemTitle(getString(R.string.keepalive_usage_title)))
        rowUsageStatus = text("", R.dimen.agw_text_caption, R.color.agw_text_secondary).apply {
            setPadding(0, dp(2), 0, 0)
        }
        usageRow.addView(rowUsageStatus)
        btnUsage = secondaryButton(getString(R.string.keepalive_usage_action)) {
            KeepAliveManager.openIntent(this, KeepAliveManager.usageAccessIntent())
        }
        usageRow.addView(btnUsage, LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT).apply {
            topMargin = dimenPx(R.dimen.agw_space_s)
        })
        card.addView(usageRow)

        card.addView(divider())

        // 电池优化
        val batteryRow = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        batteryRow.addView(itemTitle(getString(R.string.keepalive_battery_title)))
        rowBatteryStatus = text("", R.dimen.agw_text_caption, R.color.agw_text_secondary).apply {
            setPadding(0, dp(2), 0, 0)
        }
        batteryRow.addView(rowBatteryStatus)
        btnBattery = secondaryButton(getString(R.string.keepalive_battery_action)) {
            if (!KeepAliveManager.openIntent(this, KeepAliveManager.ignoreBatteryOptimizationsIntent(this))) {
                // 厂商 ROM 有时拦掉这个弹窗，退回列表页让用户自己找
                KeepAliveManager.openIntent(this, KeepAliveManager.batteryOptimizationListIntent())
            }
        }
        batteryRow.addView(btnBattery, LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT).apply {
            topMargin = dimenPx(R.dimen.agw_space_s)
        })
        card.addView(batteryRow)

        card.addView(divider())

        // 厂商白名单
        val autostartRow = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        autostartRow.addView(itemTitle(getString(R.string.keepalive_autostart_title)))
        tvAutostartDesc = itemDescription("")
        autostartRow.addView(tvAutostartDesc)
        autostartRow.addView(
            secondaryButton(getString(R.string.keepalive_autostart_action)) {
                KeepAliveManager.openAutostartSettings(this, KeepAliveManager.currentOemProfile())
            },
            LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT).apply {
                topMargin = dimenPx(R.dimen.agw_space_s)
            },
        )
        card.addView(autostartRow)

        card.addView(divider())

        // 详细指引入口
        card.addView(settingRow(
            getString(R.string.keepalive_link_title),
            getString(R.string.keepalive_link_desc),
            secondaryButton(getString(R.string.action_view_guide)) {
                startActivity(Intent(this, KeepAliveActivity::class.java))
            },
        ))

        section.addView(card)
        return section
    }

    /** 分组 4：诊断。放最后，排障时才看。 */
    private fun buildDiagnosticsSection(): LinearLayout {
        val section = section()
        section.addView(groupTitle(getString(R.string.group_diagnostics)))

        val card = card()

        tvDiagForeground = diagnosticValue()
        card.addView(settingRow(getString(R.string.diag_foreground_title), null, tvDiagForeground))
        card.addView(divider())

        tvDiagCategory = diagnosticValue()
        card.addView(settingRow(getString(R.string.diag_category_title), null, tvDiagCategory))
        card.addView(divider())

        tvDiagStreak = diagnosticValue()
        card.addView(settingRow(getString(R.string.diag_streak_title), null, tvDiagStreak))
        card.addView(divider())

        tvDiagUnlocks = diagnosticValue()
        card.addView(settingRow(getString(R.string.diag_unlocks_title), null, tvDiagUnlocks))
        card.addView(divider())

        tvDiagLastUpload = diagnosticValue()
        card.addView(settingRow(getString(R.string.diag_last_upload_title), null, tvDiagLastUpload))
        card.addView(divider())

        val contributionBlock = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        contributionBlock.addView(itemTitle(getString(R.string.diag_contribution_title)))
        tvDiagContribution = text("", R.dimen.agw_text_body, R.color.agw_text_secondary).apply {
            setPadding(0, dp(2), 0, 0)
        }
        contributionBlock.addView(tvDiagContribution)
        card.addView(contributionBlock)
        card.addView(divider())

        val queueBlock = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        tvDiagQueue = itemTitle("")
        queueBlock.addView(itemTitle(getString(R.string.diag_queue_title)))
        queueBlock.addView(itemDescription(getString(R.string.diag_queue_desc)))
        queueBlock.addView(tvDiagQueue, LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT).apply {
            topMargin = dimenPx(R.dimen.agw_space_s)
        })
        card.addView(queueBlock)

        card.addView(divider())

        val errorBlock = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        errorBlock.addView(itemTitle(getString(R.string.diag_error_title)))
        tvDiagError = text("", R.dimen.agw_text_caption, R.color.agw_text_secondary).apply {
            setPadding(0, dp(2), 0, 0)
        }
        errorBlock.addView(tvDiagError)
        card.addView(errorBlock)

        btnUploadNow = secondaryButton(getString(R.string.action_upload_now)) { SignalService.flushNow(this) }
        card.addView(buttonRow(
            btnUploadNow,
            secondaryButton(getString(R.string.action_language)) { showLanguageDialog() },
        ))

        // 危险操作单独放最后、红色文字、说明后果（DESIGN.md 原则 5）
        card.addView(divider())
        val resetAction = secondaryButton(getString(R.string.action_reset_history)) { confirmResetHistory() }.apply {
            setTextColor(ContextCompat.getColor(this@MainActivity, R.color.agw_danger))
        }
        card.addView(settingRow(getString(R.string.action_reset_history), null, resetAction))

        section.addView(card)
        return section
    }

    private fun diagnosticValue(): TextView =
        text(getString(R.string.value_unknown), R.dimen.agw_text_body, R.color.agw_text).apply {
            gravity = Gravity.END
            maxLines = 3
        }

    // ======================= 渲染 =======================

    private fun render(snapshot: ServiceSnapshot) {
        // 状态条：结论 + 细节
        val tone = if (snapshot.running) StatusTone.SUCCESS else StatusTone.NEUTRAL
        statusDotHost.removeAllViews()
        statusDotHost.addView(statusDot(tone))
        statusDotHost.addView(tvStatusTitle)
        tvStatusTitle.text = getString(if (snapshot.running) R.string.status_collecting else R.string.status_stopped)
        tvStatusTitle.setTextColor(ContextCompat.getColor(this, tone.colorRes()))

        if (snapshot.running) {
            // 队列条数用 plurals：英文「1 queued / 3 queued」和中文「3 条待传」语法不同
            val queued = resources.getQuantityString(
                R.plurals.queued_count,
                snapshot.queuedSignals,
                snapshot.queuedSignals,
            )
            tvStatusDetail.text = getString(
                R.string.status_detail,
                screenText(snapshot.screen),
                timeText(snapshot.lastUploadAtMillis),
                queued,
            )
        } else {
            tvStatusDetail.text = getString(R.string.status_paused_hint)
        }

        // 采集开关跟随服务状态（服务可能被系统杀掉或由看门狗拉起）。
        // 回填时先摘掉监听器，否则会误触发一次「用户切换」。
        if (switchCollect.isChecked != snapshot.running) {
            switchCollect.setOnCheckedChangeListener(null)
            switchCollect.isChecked = snapshot.running
            switchCollect.setOnCheckedChangeListener { _, checked -> onCollectToggled(checked) }
        }

        // 连接
        val shownServerUrl = snapshot.serverUrl.ifBlank { container.settings.serverUrl }
        tvServerAddress.text = shownServerUrl.ifBlank { getString(R.string.value_not_configured) }
        val hasToken = container.settings.token.isNotBlank()
        tvTokenState.text = if (hasToken) "••••••••" else getString(R.string.value_not_configured)
        tvDeviceId.text = snapshot.deviceId.ifBlank { container.settings.deviceId }

        // 诊断
        tvDiagForeground.text = snapshot.foregroundPackage ?: getString(R.string.value_foreground_unknown)
        tvDiagCategory.text = categoryText(snapshot.category)
        val streak = snapshot.foregroundStreakSeconds
        tvDiagStreak.text = getString(R.string.value_duration, streak / 60, streak % 60)
        tvDiagUnlocks.text = getString(R.string.value_count, snapshot.unlocksLast15m)
        tvDiagQueue.text = getString(R.string.value_queue, snapshot.queuedSignals, snapshot.queuedAcks)
        tvDiagLastUpload.text = timeText(snapshot.lastUploadAtMillis)
        val contribution = contributionDisplay(snapshot)
        tvDiagContribution.text = contributionText(contribution)
        tvDiagContribution.setTextColor(
            ContextCompat.getColor(
                this,
                if (contribution.state == ContributionDisplayState.NOT_PARTICIPATING) {
                    R.color.agw_warning
                } else {
                    R.color.agw_text_secondary
                },
            ),
        )
        tvDiagError.text = snapshot.lastUploadError ?: getString(R.string.value_none)
        tvDiagError.setTextColor(
            ContextCompat.getColor(
                this,
                if (snapshot.lastUploadError.isNullOrBlank()) R.color.agw_text_secondary else R.color.agw_danger,
            ),
        )
        btnUploadNow.isEnabled = snapshot.running
    }

    private fun contributionDisplay(snapshot: ServiceSnapshot) = PresenceContributionPresenter.present(
        supported = snapshot.contributionSupported,
        weight = snapshot.contributionWeight,
        contributionReason = snapshot.contributionReason,
    )

    private fun contributionText(contribution: ContributionDisplay): String {
        return when (contribution.state) {
            ContributionDisplayState.WAITING -> getString(R.string.diag_contribution_waiting)
            ContributionDisplayState.UNSUPPORTED -> getString(R.string.diag_contribution_unsupported)
            ContributionDisplayState.MISSING -> getString(R.string.diag_contribution_missing)
            ContributionDisplayState.NOT_PARTICIPATING -> getString(
                R.string.diag_contribution_not_participating,
                getString(contributionReasonText(contribution.contributionReason)),
            )
            ContributionDisplayState.PARTICIPATING -> getString(
                R.string.diag_contribution_value,
                contribution.weightPercent ?: 0,
                getString(contributionReasonText(contribution.contributionReason)),
            )
        }
    }

    private fun contributionReasonText(reason: String?): Int = when (reason) {
        "primary_state" -> R.string.contrib_reason_primary_state
        "meeting_override" -> R.string.contrib_reason_meeting_override
        "focus_override" -> R.string.contrib_reason_focus_override
        "sleeping_fallback" -> R.string.contrib_reason_sleeping_fallback
        "absence_evidence" -> R.string.contrib_reason_absence_evidence
        "supporting_signal" -> R.string.contrib_reason_supporting_signal
        "stale_signal" -> R.string.contrib_reason_stale_signal
        "invalid_signal" -> R.string.contrib_reason_invalid_signal
        else -> R.string.contrib_reason_unknown
    }

    /**
     * 刷新保活四项的状态。
     * 每项都是「状态词 + 颜色」，颜色只是辅助——文字本身就说明了状态（可访问性要求）。
     */
    private fun refreshKeepAlive() {
        val notif = KeepAliveManager.notificationsEnabled(this)
        val usage = UsageAccess.isGranted(this)
        val battery = KeepAliveManager.isIgnoringBatteryOptimizations(this)

        rowNotifStatus.text = getString(
            if (notif) R.string.keepalive_notif_desc_on else R.string.keepalive_notif_desc_off,
        )
        rowNotifStatus.setTextColor(ContextCompat.getColor(this, if (notif) R.color.agw_success else R.color.agw_warning))
        btnNotif.visibility = if (notif) View.GONE else View.VISIBLE

        rowUsageStatus.text = getString(
            if (usage) R.string.keepalive_usage_desc_on else R.string.keepalive_usage_desc_off,
        )
        rowUsageStatus.setTextColor(ContextCompat.getColor(this, if (usage) R.color.agw_success else R.color.agw_warning))
        btnUsage.visibility = if (usage) View.GONE else View.VISIBLE

        rowBatteryStatus.text = getString(
            if (battery) R.string.keepalive_battery_desc_on else R.string.keepalive_battery_desc_off,
        )
        rowBatteryStatus.setTextColor(ContextCompat.getColor(this, if (battery) R.color.agw_success else R.color.agw_warning))
        btnBattery.visibility = if (battery) View.GONE else View.VISIBLE

        // 自启动白名单没有公开 API 可以查询，只能告诉用户当前是哪个 ROM、该点哪儿
        val profile = KeepAliveManager.currentOemProfile()
        tvAutostartDesc.text = getString(R.string.keepalive_autostart_desc, profile.displayName(this))
    }

    // ======================= 动作 =======================

    /** 用户拨动采集开关：开关即时生效（DESIGN.md：开关即时保存，不用按钮）。 */
    private fun onCollectToggled(checked: Boolean) {
        if (checked) {
            startCollection()
        } else {
            SignalService.stop(this)
            render(ServiceState.current())
            refreshKeepAlive()
        }
    }

    private fun startCollection() {
        // Android 没有像 Windows 那样的本机默认网关；地址或凭证缺失时启动只会制造一串网络错误。
        // 在开关处直接拦住并说明下一步，比让用户去诊断区翻 raw exception 更可操作。
        if (ServerUrl.validate(container.settings.serverUrl) != null || container.settings.token.isBlank()) {
            showMessage(getString(R.string.msg_configure_connection_first))
            render(ServiceState.current())
            return
        }
        // 先持久化用户意图：如果系统暂时拒绝拉起前台服务，KeepAliveJobService 之后还能按这个开关重试。
        container.settings.collectionEnabled = true
        val needsPermission = Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS) !=
            PackageManager.PERMISSION_GRANTED
        startCollectionAfterNotificationPermission = needsPermission
        if (needsPermission) {
            // 通知权限不影响采集，但影响投递；先采集起来，同时把权限要了
            SignalService.start(this)
            notificationPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
        } else {
            SignalService.start(this)
        }
        ServiceState.update { it.copy(running = SignalService.isRunning) }
    }

    private fun openNotificationSettings() {
        startCollectionAfterNotificationPermission = false
        val needsPermission = Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS) !=
            PackageManager.PERMISSION_GRANTED
        if (needsPermission) {
            notificationPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
        } else {
            // 已经被永久拒绝：只能去系统设置里开
            KeepAliveManager.openIntent(this, KeepAliveManager.appNotificationSettingsIntent(this))
        }
    }

    /**
     * 连接设置对话框。凭证输入框默认是密码样式，旁边给「显示/隐藏」按钮——
     * 用户粘贴 token 时需要确认有没有粘全，但平时不该明文暴露。
     */
    private fun editConnection() {
        val urlField = EditText(this).apply {
            setText(container.settings.serverUrl)
            hint = getString(R.string.hint_server_url)
            contentDescription = getString(R.string.label_server_url)
            setSingleLine(true)
            minHeight = dimenPx(R.dimen.agw_touch_target)
            setTextColor(ContextCompat.getColor(context, R.color.agw_text))
            setHintTextColor(ContextCompat.getColor(context, R.color.agw_text_secondary))
            background = ContextCompat.getDrawable(context, R.drawable.agw_control_bg)
            setPadding(dp(12), dp(12), dp(12), dp(12))
        }
        val tokenField = EditText(this).apply {
            setText(container.settings.token)
            hint = getString(R.string.hint_token)
            contentDescription = getString(R.string.label_token)
            setSingleLine(true)
            minHeight = dimenPx(R.dimen.agw_touch_target)
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD
            setTextColor(ContextCompat.getColor(context, R.color.agw_text))
            setHintTextColor(ContextCompat.getColor(context, R.color.agw_text_secondary))
            background = ContextCompat.getDrawable(context, R.drawable.agw_control_bg)
            setPadding(dp(12), dp(12), dp(12), dp(12))
        }
        var tokenVisible = false
        // 「显示/隐藏」切换：粘贴长 token 时用户需要确认粘全了，平时又该遮盖
        val toggleButton = secondaryButton(getString(R.string.action_show_token)) {
            tokenVisible = !tokenVisible
            tokenField.inputType = if (tokenVisible) {
                InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD
            } else {
                InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD
            }
            // 改 inputType 会把光标移到开头，挪到末尾体验更好
            tokenField.setSelection(tokenField.text.length)
            (it as android.widget.Button).text = getString(
                if (tokenVisible) R.string.action_hide_token else R.string.action_show_token,
            )
        }

        val form = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(24), dp(8), dp(24), 0)
            addView(itemTitle(getString(R.string.label_server_url)))
            addView(urlField)
            addView(itemTitle(getString(R.string.label_token)).apply {
                setPadding(0, dp(16), 0, 0)
            })
            addView(tokenField)
            addView(toggleButton, LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT).apply {
                topMargin = dp(8)
            })
        }

        AlertDialog.Builder(this)
            .setTitle(getString(R.string.dialog_config_title))
            .setView(form)
            .setPositiveButton(getString(R.string.action_save)) { _, _ ->
                val rawUrl = urlField.text.toString()
                // 保存前先校验，别让用户存一个发不出请求的地址（DESIGN.md：错误要说下一步）
                if (ServerUrl.validate(rawUrl) != null) {
                    showMessage(getString(R.string.msg_url_invalid))
                    return@setPositiveButton
                }
                container.settings.serverUrl = rawUrl
                // 网关换了之后，旧 server 的 contribution 不能继续冒充当前状态。
                ServiceState.update { it.withoutContribution() }
                val saved = container.settings.saveToken(tokenField.text.toString())
                if (!saved) showMessage(getString(R.string.msg_token_save_failed))
                lastConnectionTestText = null
                render(ServiceState.current())
                if (container.settings.collectionEnabled) SignalService.start(this)
                else SignalService.flushNow(this)
            }
            .setNegativeButton(getString(R.string.action_cancel), null)
            .show()
    }

    // ---------- 测试连接 ----------

    /**
     * 先 `/healthz`（免认证）确认网关活着，再带凭证打 `/api/v1/status` 确认鉴权。
     * 在协程里跑，不阻塞 UI；结果同时给出成败、原因、状态码与耗时。
     */
    private fun testConnection() {
        if (connectionTestInFlight) return
        connectionTestInFlight = true
        btnTestConnection.isEnabled = false
        tvConnResult.text = getString(R.string.conn_testing)
        tvConnResult.setTextColor(ContextCompat.getColor(this, R.color.agw_text_secondary))

        val url = container.settings.serverUrl
        val token = container.settings.token

        lifecycleScope.launch {
            val result = runCatching { connectionTester.test(url, token) }
                .getOrElse { e ->
                    ConnectionTestResult(
                        health = ProbeResult(null, 0, ProbeError.Network(e.message ?: e.javaClass.simpleName)),
                    )
                }
            val text = describe(result)
            lastConnectionTestText = text
            tvConnResult.text = text
            tvConnResult.setTextColor(
                ContextCompat.getColor(
                    this@MainActivity,
                    if (result.ok) R.color.agw_success else R.color.agw_danger,
                ),
            )
            connectionTestInFlight = false
            btnTestConnection.isEnabled = true
        }
    }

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

            ConnectionSummary.STATUS_BAD_STATUS -> describeProbe(status, isHealth = false)

            ConnectionSummary.STATUS_FAILED -> describeProbe(status, isHealth = false)

            ConnectionSummary.OK -> getString(
                R.string.conn_ok,
                health?.latencyMillis ?: 0L,
                status?.latencyMillis ?: 0L,
            )
        }
    }

    private fun describeProbe(probe: ProbeResult?, isHealth: Boolean): String {
        return when (val error = probe?.error) {
            is ProbeError.Timeout -> getString(
                if (isHealth) R.string.conn_health_timeout else R.string.conn_status_timeout,
                error.millis,
            )

            is ProbeError.Network -> getString(
                when (error.kind) {
                    GatewayErrorKind.DNS -> R.string.conn_error_dns
                    GatewayErrorKind.CONNECTION_REFUSED -> R.string.conn_error_refused
                    GatewayErrorKind.TLS -> R.string.conn_error_tls
                    else -> if (isHealth) R.string.conn_health_network else R.string.conn_status_network
                },
            )

            // 两个模板都用 %1$s 接收状态码：
            // health 那条后面紧跟英文单词（"instead of 200"），用 %d 会让翻译时语序错位
            is ProbeError.HttpStatus -> when (GatewayErrorClassifier.fromHttpStatus(error.code, error.serverCode)) {
                GatewayErrorKind.STORAGE -> getString(R.string.conn_error_storage)
                GatewayErrorKind.SERVER -> getString(R.string.conn_error_server, error.code)
                GatewayErrorKind.TIMEOUT -> getString(R.string.conn_error_timeout)
                else -> getString(
                    if (isHealth) R.string.conn_health_status else R.string.conn_status_status,
                    error.code.toString(),
                )
            }

            is ProbeError.Unauthorized -> getString(R.string.conn_unauthorized, error.code)
            is ProbeError.Malformed -> getString(R.string.conn_health_malformed)
            null -> getString(
                if (isHealth) R.string.conn_health_status else R.string.conn_status_status,
                probe?.httpStatus ?: 0,
            )
        }
    }

    // ---------- 其他动作 ----------

    private fun confirmResetHistory() {
        AlertDialog.Builder(this)
            .setTitle(getString(R.string.action_reset_history))
            .setMessage(getString(R.string.msg_reset_history_confirm))
            .setPositiveButton(getString(R.string.action_reset_history)) { _, _ ->
                container.delivered.clear()
                lastConnectionTestText = null
            }
            .setNegativeButton(getString(R.string.action_cancel), null)
            .show()
    }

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
        val checked = tags.indexOf(LanguageManager.currentTag()).coerceAtLeast(0)

        AlertDialog.Builder(this)
            .setTitle(getString(R.string.dialog_language_title))
            .setSingleChoiceItems(labels, checked) { dialog, which ->
                LanguageManager.select(this, container.settings, tags[which])
                dialog.dismiss()
            }
            .show()
    }

    private fun showMessage(message: String) {
        AlertDialog.Builder(this)
            .setMessage(message)
            .setPositiveButton(android.R.string.ok, null)
            .show()
    }

    private fun warnIfTokenWasReset() {
        if (tokenResetWarningShown) return
        if (!container.settings.tokenWasReset()) return
        tokenResetWarningShown = true
        showMessage(getString(R.string.msg_token_reset))
    }

    /**
     * 用户从通知栏点进来 → 记一次 read。
     * Android 10+ 禁止后台启动界面，在 Activity 启动时补记最可靠；extra 用完就删，防重复。
     */
    private fun handleNotificationIntent(intent: Intent?) {
        val id = intent?.getStringExtra(NotificationDispatcher.EXTRA_NOTIFICATION_ID)
        if (id.isNullOrBlank()) return
        val presentedAuth = intent.getStringExtra(NotificationDispatcher.EXTRA_NOTIFICATION_AUTH)
        intent.removeExtra(NotificationDispatcher.EXTRA_NOTIFICATION_ID)
        intent.removeExtra(NotificationDispatcher.EXTRA_NOTIFICATION_AUTH)
        if (!NotificationIntentTokens.matches(container.settings.notificationIntentSecret, id, presentedAuth)) {
            Log.w(TAG, "ignoring notification read without valid auth: $id")
            return
        }

        val now = System.currentTimeMillis()
        val ack = NotificationAck(
            notificationId = id,
            deviceId = container.settings.deviceId,
            action = AckAction.READ,
            at = Rfc3339.fromMillis(now),
        )
        container.delivered.markUserHandled(id, AckAction.READ)
        container.outbox.use {
            it.enqueueAck(ack.toJson(), dedupeKey = "ack:$id:${AckAction.READ.wire}", nowMillis = now)
        }
        container.dispatcher.cancel(id)
        Log.d(TAG, "已记录 read: $id")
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
            seconds < 5 -> getString(R.string.time_just_now)
            seconds < 60 -> getString(R.string.time_seconds_ago, seconds)
            seconds < 3600 -> getString(R.string.time_minutes_ago, seconds / 60)
            else -> getString(R.string.time_hours_ago, seconds / 3600)
        }
    }

    private companion object {
        const val TAG = "AgwMain"
    }

}
