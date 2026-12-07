package com.attentiongateway.android.ui

import android.os.Bundle
import android.widget.ScrollView
import android.widget.TextView
import androidx.appcompat.app.AppCompatActivity
import com.attentiongateway.android.R
import com.attentiongateway.android.collect.UsageAccess
import com.attentiongateway.android.keepalive.KeepAliveManager

/**
 * 保活设置页。
 *
 * 这一页存在的唯一理由：**国产 ROM 上没有一条代码能保证后台存活**。
 * 系统会因为没有自启动白名单、因为省电策略、因为「后台高耗电限制」把进程杀掉，
 * 应用自身没有任何 API 能绕过。所以必须把「要用户手动点什么」讲清楚，
 * 并且每一项都显示当前状态——否则用户会以为已经开好了，然后抱怨收不到通知。
 *
 * 文案全部来自资源文件；厂商步骤与坑来自 [KeepAliveManager] 的 OemProfile（同样是资源 id），
 * 所以切语言后本页会整体跟着变。
 *
 * 每条路径都在 docs/KEEP_ALIVE.md 里有更长的说明。
 */
class KeepAliveActivity : AppCompatActivity() {

    private lateinit var tvStatus: TextView
    private lateinit var tvPermissions: TextView

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(buildContent())
    }

    override fun onResume() {
        super.onResume()
        refreshStatus()
    }

    private fun buildContent(): ScrollView {
        val profile = KeepAliveManager.currentOemProfile()
        val column = pageColumn()

        column.addView(bodyText(getString(R.string.keep_alive_title), muted = false, sizeSp = 22f))
        column.addView(
            bodyText(getString(R.string.keep_alive_detected_device, profile.displayName(this)), muted = true),
        )

        column.addView(sectionTitle(getString(R.string.section_status)))
        tvStatus = rowValue()
        tvPermissions = bodyText("")
        column.addView(tvStatus)
        column.addView(tvPermissions)

        column.addView(sectionTitle(getString(R.string.keep_alive_section_steps)))
        column.addView(
            buttonRow(
                actionButton(getString(R.string.keep_alive_step_battery)) {
                    val intent = KeepAliveManager.ignoreBatteryOptimizationsIntent(this)
                    if (!KeepAliveManager.openIntent(this, intent)) {
                        KeepAliveManager.openIntent(this, KeepAliveManager.batteryOptimizationListIntent())
                    }
                },
                actionButton(getString(R.string.keep_alive_step_autostart)) {
                    KeepAliveManager.openAutostartSettings(this, profile)
                },
            ),
        )
        column.addView(
            buttonRow(
                actionButton(getString(R.string.keep_alive_step_notifications)) {
                    KeepAliveManager.openIntent(this, KeepAliveManager.appNotificationSettingsIntent(this))
                },
                actionButton(getString(R.string.keep_alive_step_usage)) {
                    KeepAliveManager.openIntent(this, KeepAliveManager.usageAccessIntent())
                },
            ),
        )

        column.addView(
            sectionTitle(getString(R.string.keep_alive_section_path, profile.displayName(this))),
        )
        column.addView(bodyText(stepsText(profile.steps(this))))

        val notes = profile.notes(this)
        if (notes.isNotEmpty()) {
            column.addView(sectionTitle(getString(R.string.keep_alive_section_traps)))
            column.addView(bodyText(notes.joinToString("\n") { "· $it" }))
        }

        column.addView(sectionTitle(getString(R.string.keep_alive_section_why)))
        column.addView(bodyText(getString(R.string.keep_alive_why_body)))

        column.addView(spacing(this, 12))
        column.addView(bodyText(getString(R.string.keep_alive_doc_hint), muted = true))

        val scroll = ScrollView(this)
        scroll.addView(column)
        return scroll
    }

    private fun refreshStatus() {
        tvStatus.text = KeepAliveManager.statusSummary(this)

        val usage = UsageAccess.isGranted(this)
        val notifications = KeepAliveManager.notificationsEnabled(this)
        val battery = KeepAliveManager.isIgnoringBatteryOptimizations(this)
        val running = KeepAliveManager.isServiceRunning()
        val lines = listOf(
            getString(if (battery) R.string.keep_alive_status_ok_battery else R.string.keep_alive_status_bad_battery),
            getString(
                if (notifications) R.string.keep_alive_status_ok_notifications
                else R.string.keep_alive_status_bad_notifications,
            ),
            getString(if (usage) R.string.keep_alive_status_ok_usage else R.string.keep_alive_status_bad_usage),
            getString(if (running) R.string.keep_alive_status_ok_service else R.string.keep_alive_status_bad_service),
        )
        tvPermissions.text = lines.joinToString("\n")
    }

    private fun stepsText(steps: List<String>): String =
        steps.mapIndexed { index, step -> "${index + 1}. $step" }.joinToString("\n")
}