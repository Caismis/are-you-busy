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
        column.addView(bodyText("检测到设备：${profile.displayName}", muted = true))

        column.addView(sectionTitle("当前状态"))
        tvStatus = rowValue()
        tvPermissions = bodyText("")
        column.addView(tvStatus)
        column.addView(tvPermissions)

        column.addView(sectionTitle("逐项处理"))
        column.addView(
            buttonRow(
                actionButton("① 忽略电池优化") {
                    val intent = KeepAliveManager.ignoreBatteryOptimizationsIntent(this)
                    if (!KeepAliveManager.openIntent(this, intent)) {
                        KeepAliveManager.openIntent(this, KeepAliveManager.batteryOptimizationListIntent())
                    }
                },
                actionButton("② 自启动白名单") { KeepAliveManager.openAutostartSettings(this, profile) },
            ),
        )
        column.addView(
            buttonRow(
                actionButton("③ 通知设置") {
                    KeepAliveManager.openIntent(this, KeepAliveManager.appNotificationSettingsIntent(this))
                },
                actionButton("④ 使用情况访问") {
                    KeepAliveManager.openIntent(this, KeepAliveManager.usageAccessIntent())
                },
            ),
        )

        column.addView(sectionTitle("${profile.displayName} 的具体路径"))
        column.addView(bodyText(stepsText(profile.steps)))
        if (profile.notes.isNotEmpty()) {
            column.addView(sectionTitle("这个 ROM 的坑"))
            column.addView(bodyText(profile.notes.joinToString("\n") { "· $it" }))
        }

        column.addView(sectionTitle("为什么需要手动设置"))
        column.addView(
            bodyText(
                "Android 官方只给了「忽略电池优化」这一个豁免口子；其余的自启动、后台运行、"
                    + "省电策略都是厂商私有的，没有公开 API。前台服务能降低被杀概率，但降不到零。\n\n"
                    + "如果全部设置完仍然被冻结，把「应用详情 → 电池 → 不受限制」也开一遍，"
                    + "并在最近任务里给本应用加锁。",
            ),
        )

        column.addView(spacing(this, 12))
        column.addView(
            bodyText("详细说明见仓库 docs/KEEP_ALIVE.md", muted = true),
        )

        val scroll = ScrollView(this)
        scroll.addView(column)
        return scroll
    }

    private fun refreshStatus() {
        tvStatus.text = KeepAliveManager.statusSummary(this)
        val usage = UsageAccess.isGranted(this)
        val notifications = KeepAliveManager.notificationsEnabled(this)
        val battery = KeepAliveManager.isIgnoringBatteryOptimizations(this)
        val lines = buildList {
            add(if (battery) "✓ 电池优化已豁免" else "✗ 电池优化未豁免：系统会在待机时冻结后台")
            add(if (notifications) "✓ 通知已允许" else "✗ 通知被关闭：server 的投递会全部失败")
            add(if (usage) "✓ 使用情况访问已授予" else "✗ 使用情况访问未授予：拿不到前台应用，判断精度会掉一大截")
            add(
                if (KeepAliveManager.isServiceRunning()) "✓ 采集服务在运行"
                else "✗ 采集服务未运行：回到主界面点「启动采集」",
            )
        }
        tvPermissions.text = lines.joinToString("\n")
    }

    private fun stepsText(steps: List<String>): String =
        steps.mapIndexed { index, step -> "${index + 1}. $step" }.joinToString("\n")
}