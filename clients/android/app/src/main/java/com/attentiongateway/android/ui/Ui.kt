package com.attentiongateway.android.ui

import android.content.Context
import android.view.Gravity
import android.view.View
import android.widget.Button
import android.widget.LinearLayout
import android.widget.TextView
import androidx.core.content.ContextCompat
import com.attentiongateway.android.R

/**
 * 极简的界面拼装工具。
 *
 * 这个应用只有两屏、十几行字，没必要上 Compose 或 XML 布局：
 * 用代码搭 UI 反而更清楚每个控件在哪儿设置、也少一堆 layout 文件。
 * 如果以后 UI 复杂起来，再迁到 Compose 不迟。
 */
internal fun Context.dp(value: Int): Int = (value * resources.displayMetrics.density).toInt()

internal fun Context.pageColumn(): LinearLayout = LinearLayout(this).apply {
    orientation = LinearLayout.VERTICAL
    setPadding(dp(20), dp(20), dp(20), dp(28))
}

internal fun Context.sectionTitle(text: String): TextView = TextView(this).apply {
    this.text = text
    setTextColor(ContextCompat.getColor(this@sectionTitle, R.color.agw_accent))
    textSize = 13f
    letterSpacing = 0.08f
    setPadding(0, dp(18), 0, dp(6))
}

internal fun Context.rowLabel(text: String): TextView = TextView(this).apply {
    this.text = text
    setTextColor(ContextCompat.getColor(this@rowLabel, R.color.agw_text_muted))
    textSize = 14f
}

internal fun Context.rowValue(text: String = "—"): TextView = TextView(this).apply {
    this.text = text
    setTextColor(ContextCompat.getColor(this@rowValue, R.color.agw_text))
    textSize = 14f
    gravity = Gravity.END
}

/** 一行「左侧标签 + 右侧值」。 */
internal fun Context.valueRow(label: TextView, value: TextView): LinearLayout = LinearLayout(this).apply {
    orientation = LinearLayout.HORIZONTAL
    gravity = Gravity.CENTER_VERTICAL
    setPadding(0, dp(7), 0, dp(7))
    addView(label, LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f))
    addView(value, LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT))
}

internal fun Context.bodyText(text: String, muted: Boolean = true, sizeSp: Float = 13f): TextView =
    TextView(this).apply {
        this.text = text
        setTextColor(ContextCompat.getColor(this@bodyText, if (muted) R.color.agw_text_muted else R.color.agw_text))
        textSize = sizeSp
        setLineSpacing(dp(3).toFloat(), 1f)
    }

internal fun Context.actionButton(text: String, onClick: () -> Unit): Button = Button(this).apply {
    this.text = text
    textSize = 14f
    setOnClickListener { onClick() }
}

/** 一排按钮，自动等分。 */
internal fun Context.buttonRow(vararg buttons: Button): LinearLayout = LinearLayout(this).apply {
    orientation = LinearLayout.HORIZONTAL
    setPadding(0, dp(10), 0, 0)
    for (b in buttons) {
        addView(b, LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply {
            marginEnd = dp(8)
        })
    }
}

internal fun spacing(context: Context, heightDp: Int): View = View(context).apply {
    layoutParams = LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, context.dp(heightDp))
}