package com.attentiongateway.android.ui

import android.os.Bundle
import android.view.View
import android.widget.LinearLayout
import androidx.appcompat.app.AppCompatActivity
import androidx.core.content.ContextCompat
import com.attentiongateway.android.R
import com.attentiongateway.android.collect.UsageAccess
import com.attentiongateway.android.keepalive.KeepAliveManager

/**
 * 保活设置页，与主界面同一套设计语言（docs/DESIGN.md）：
 *
 *   状态条（常驻）
 *   ├ 当前状态：四项检查，每项「✓/✗ + 一句话影响 + 操作按钮」
 *   ├ 本机 ROM 的逐步路径
 *   └ 为什么必须手动设置
 *
 * 为什么这一页值得单独存在：**国产 ROM 上没有一条代码能保证后台存活**。
 * 系统会因为没有自启动白名单、因为省电策略把进程杀掉，应用自身没有任何 API 能绕过。
 * 所以设计目标不是「好看」，而是让用户一眼看出「哪一项还没开、不开会怎样、点哪儿开」。
 */
class KeepAliveActivity : AppCompatActivity() {

    private lateinit var cardStatus: LinearLayout

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(buildContent())
    }

    override fun onResume() {
        super.onResume()
        // 从系统设置返回后状态可能变了，重建状态卡片
        rebuildStatusCard()
    }

    // ======================= 布局 =======================

    private fun buildContent(): LinearLayout {
        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(ContextCompat.getColor(this@KeepAliveActivity, R.color.agw_background))
        }

        root.addView(buildTopBar())

        val page = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        root.addView(pageScroll(page), LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            0,
            1f,
        ))

        page.addView(buildStatusSection())
        page.addView(buildStepsSection())
        page.addView(buildPathSection())
        page.addView(buildWhySection())

        page.addView(View(this).apply {
            layoutParams = LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, dp(24))
        })
        return root
    }

    /** 标题条：返回 + 标题，背景与页面一致，不抢状态条的位置。 */
    private fun buildTopBar(): LinearLayout {
        val bar = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = android.view.Gravity.CENTER_VERTICAL
            setPadding(dimenPx(R.dimen.agw_space_s), dimenPx(R.dimen.agw_space_s),
                dimenPx(R.dimen.agw_space_l), dimenPx(R.dimen.agw_space_s))
        }
        bar.addView(secondaryButton("←") { finish() }.apply {
            contentDescription = getString(R.string.action_back)
            minWidth = dimenPx(R.dimen.agw_touch_target)
        })
        bar.addView(
            text(getString(R.string.keep_alive_title), R.dimen.agw_text_title, R.color.agw_text, bold = true).apply {
                setPadding(dimenPx(R.dimen.agw_space_m), 0, 0, 0)
            },
        )
        return bar
    }

    /** 状态分组：卡片内容在 onResume 时整张重建，保证从系统设置返回后立刻反映真实状态。 */
    private fun buildStatusSection(): LinearLayout {
        val section = section()
        section.addView(groupTitle(getString(R.string.group_keepalive)))
        cardStatus = card()
        section.addView(cardStatus)
        return section
    }

    private fun rebuildStatusCard() {
        cardStatus.removeAllViews()
        val profile = KeepAliveManager.currentOemProfile()

        cardStatus.addView(itemDescription(getString(R.string.keep_alive_detected_device, profile.displayName(this))))

        val battery = KeepAliveManager.isIgnoringBatteryOptimizations(this)
        val notifications = KeepAliveManager.notificationsEnabled(this)
        val usage = UsageAccess.isGranted(this)
        val running = KeepAliveManager.isServiceRunning()

        cardStatus.addView(divider())
        cardStatus.addView(statusItem(
            ok = battery,
            title = getString(R.string.keepalive_battery_title),
            okDesc = getString(R.string.keepalive_battery_desc_on),
            badDesc = getString(R.string.keepalive_battery_desc_off),
            actionLabel = getString(R.string.keepalive_battery_action),
        ) {
            if (!KeepAliveManager.openIntent(this, KeepAliveManager.ignoreBatteryOptimizationsIntent(this))) {
                KeepAliveManager.openIntent(this, KeepAliveManager.batteryOptimizationListIntent())
            }
        })

        cardStatus.addView(divider())
        cardStatus.addView(statusItem(
            ok = notifications,
            title = getString(R.string.keepalive_notif_title),
            okDesc = getString(R.string.keepalive_notif_desc_on),
            badDesc = getString(R.string.keepalive_notif_desc_off),
            actionLabel = getString(R.string.keepalive_notif_action),
        ) {
            KeepAliveManager.openIntent(this, KeepAliveManager.appNotificationSettingsIntent(this))
        })

        cardStatus.addView(divider())
        cardStatus.addView(statusItem(
            ok = usage,
            title = getString(R.string.keepalive_usage_title),
            okDesc = getString(R.string.keepalive_usage_desc_on),
            badDesc = getString(R.string.keepalive_usage_desc_off),
            actionLabel = getString(R.string.keepalive_usage_action),
        ) {
            KeepAliveManager.openIntent(this, KeepAliveManager.usageAccessIntent())
        })

        cardStatus.addView(divider())
        cardStatus.addView(statusItem(
            ok = running,
            title = getString(R.string.status_collecting),
            okDesc = getString(R.string.keep_alive_status_ok_service),
            badDesc = getString(R.string.keep_alive_status_bad_service),
            actionLabel = null,
        ))
    }

    /**
     * 一个保活检查项：状态点 + 标题 + 「影响」说明 + 未满足时的操作按钮。
     *
     * 已满足时隐藏按钮——少一个可点目标，用户一眼就知道这项不用管了。
     * 颜色只是辅助，标题旁的状态词（✓/✗）和说明文字本身表达了结论。
     */
    private fun statusItem(
        ok: Boolean,
        title: String,
        okDesc: String,
        badDesc: String,
        actionLabel: String?,
        onAction: (() -> Unit)? = null,
    ): LinearLayout {
        val block = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(0, dimenPx(R.dimen.agw_space_s), 0, dimenPx(R.dimen.agw_space_s))
        }
        val tone = if (ok) StatusTone.SUCCESS else StatusTone.WARNING
        val stateText = getString(if (ok) R.string.keep_alive_state_ok else R.string.keep_alive_state_needs_attention)
        block.addView(statusLine(tone, "$title · $stateText"))
        block.addView(itemDescription(if (ok) okDesc else badDesc))
        if (!ok && actionLabel != null && onAction != null) {
            block.addView(secondaryButton(actionLabel) { onAction() }, LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.WRAP_CONTENT,
                LinearLayout.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dimenPx(R.dimen.agw_space_s) })
        }
        return block
    }

    /** 逐项处理：四个入口按钮，对照状态卡片用。 */
    private fun buildStepsSection(): LinearLayout {
        val section = section()
        section.addView(groupTitle(getString(R.string.keep_alive_section_steps)))

        val card = card()
        val profile = KeepAliveManager.currentOemProfile()

        card.addView(settingRow(
            getString(R.string.keep_alive_step_battery),
            null,
            secondaryButton(getString(R.string.action_change)) {
                val intent = KeepAliveManager.ignoreBatteryOptimizationsIntent(this)
                if (!KeepAliveManager.openIntent(this, intent)) {
                    KeepAliveManager.openIntent(this, KeepAliveManager.batteryOptimizationListIntent())
                }
            },
        ))
        card.addView(divider())
        card.addView(settingRow(
            getString(R.string.keep_alive_step_autostart),
            null,
            secondaryButton(getString(R.string.action_change)) {
                KeepAliveManager.openAutostartSettings(this, profile)
            },
        ))
        card.addView(divider())
        card.addView(settingRow(
            getString(R.string.keep_alive_step_notifications),
            null,
            secondaryButton(getString(R.string.action_change)) {
                KeepAliveManager.openIntent(this, KeepAliveManager.appNotificationSettingsIntent(this))
            },
        ))
        card.addView(divider())
        card.addView(settingRow(
            getString(R.string.keep_alive_step_usage),
            null,
            secondaryButton(getString(R.string.action_change)) {
                KeepAliveManager.openIntent(this, KeepAliveManager.usageAccessIntent())
            },
        ))

        section.addView(card)
        return section
    }

    /** 本机 ROM 的具体菜单路径——页面直跳失败时这里是唯一可用的兜底。 */
    private fun buildPathSection(): LinearLayout {
        val section = section()
        val profile = KeepAliveManager.currentOemProfile()
        section.addView(groupTitle(getString(R.string.keep_alive_section_path, profile.displayName(this))))

        val card = card()
        val steps = profile.steps(this)
        steps.forEachIndexed { index, step ->
            if (index > 0) card.addView(divider())
            card.addView(itemDescription(step).apply {
                setTextColor(ContextCompat.getColor(this@KeepAliveActivity, R.color.agw_text))
                setTextSize(android.util.TypedValue.COMPLEX_UNIT_PX, dimenPx(R.dimen.agw_text_body).toFloat())
            })
        }
        section.addView(card)

        val notes = profile.notes(this)
        if (notes.isNotEmpty()) {
            section.addView(groupTitle(getString(R.string.keep_alive_section_traps)))
            val noteCard = card()
            notes.forEachIndexed { index, note ->
                if (index > 0) noteCard.addView(divider())
                noteCard.addView(itemDescription("· $note"))
            }
            section.addView(noteCard)
        }
        return section
    }

    private fun buildWhySection(): LinearLayout {
        val section = section()
        section.addView(groupTitle(getString(R.string.keep_alive_section_why)))

        val card = card()
        card.addView(itemDescription(getString(R.string.keep_alive_why_body)).apply {
            setTextSize(android.util.TypedValue.COMPLEX_UNIT_PX, dimenPx(R.dimen.agw_text_body).toFloat())
        })
        card.addView(divider())
        card.addView(itemDescription(getString(R.string.keep_alive_doc_hint)))
        section.addView(card)
        return section
    }
}