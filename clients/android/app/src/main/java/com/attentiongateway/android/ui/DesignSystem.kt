package com.attentiongateway.android.ui

import android.content.Context
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.widget.LinearLayout
import android.widget.TextView
import androidx.appcompat.widget.SwitchCompat
import androidx.core.content.ContextCompat
import com.attentiongateway.android.R

/**
 * 设计系统组件（对齐 docs/DESIGN.md）。
 *
 * 为什么仍然用代码拼装而不是 Compose / XML：
 * 这个应用只有两屏，组件种类很少（状态条、卡片、设置行、只读字段、按钮、开关），
 * 代码拼装能让「卡片 → 行 → 控件」的层级在一处看完，改设计语言时改这一个文件即可。
 * 规模变大再迁 Compose。
 *
 * 所有颜色、字号、间距、圆角都来自资源（colors.xml / dimens.xml），
 * 代码里不出现魔法数字——这样深浅色切换和以后调色板只改资源。
 */

// ---------- 尺度 ----------

internal fun Context.dp(value: Int): Int = (value * resources.displayMetrics.density).toInt()

internal fun Context.dimenPx(resId: Int): Int = resources.getDimensionPixelSize(resId)

private fun Context.color(resId: Int): Int = ContextCompat.getColor(this, resId)

/**
 * 取主题属性色（例如 `?attr/colorPrimary`）。
 * Switch 想跟随主题强调色时必须这么取，直接拿 @color 会忽略 DayNight 覆盖。
 */
private fun Context.themeColor(attrRes: Int): Int {
    val typed = TypedValue()
    theme.resolveAttribute(attrRes, typed, true)
    return if (typed.resourceId != 0) color(typed.resourceId) else typed.data
}

// ---------- 文字 ----------

internal fun Context.text(
    content: String,
    sizeRes: Int = R.dimen.agw_text_body,
    colorRes: Int = R.color.agw_text,
    bold: Boolean = false,
): TextView = TextView(this).apply {
    text = content
    setTextColor(color(colorRes))
    setTextSize(TypedValue.COMPLEX_UNIT_PX, dimenPx(sizeRes).toFloat())
    if (bold) setTypeface(typeface, android.graphics.Typeface.BOLD)
    setLineSpacing(dp(2).toFloat(), 1f)
}

/** 分组标题：16sp / 强调色 / 600。DESIGN.md 的「小标题」字号。 */
internal fun Context.groupTitle(content: String): TextView =
    text(content, R.dimen.agw_text_subtitle, R.color.agw_accent, bold = true).apply {
        setPadding(dimenPx(R.dimen.agw_space_s), 0, dimenPx(R.dimen.agw_space_s), dimenPx(R.dimen.agw_space_s))
    }

/** 设置项的标题：14sp / 主文字 / 600。 */
internal fun Context.itemTitle(content: String): TextView =
    text(content, R.dimen.agw_text_body, R.color.agw_text, bold = true)

/** 设置项的说明：12sp / 次文字。写影响，不写实现（DESIGN.md「文案」）。 */
internal fun Context.itemDescription(content: String): TextView =
    text(content, R.dimen.agw_text_caption, R.color.agw_text_secondary).apply {
        setPadding(0, dp(2), 0, 0)
    }

// ---------- 状态色 ----------

/** 状态语义。三端一致，见 DESIGN.md「状态色」。 */
enum class StatusTone { ACCENT, SUCCESS, WARNING, DANGER, NEUTRAL }

@androidx.annotation.ColorRes
internal fun StatusTone.colorRes(): Int = when (this) {
    StatusTone.ACCENT -> R.color.agw_accent
    StatusTone.SUCCESS -> R.color.agw_success
    StatusTone.WARNING -> R.color.agw_warning
    StatusTone.DANGER -> R.color.agw_danger
    StatusTone.NEUTRAL -> R.color.agw_text_secondary
}

/**
 * 状态指示点。
 *
 * DESIGN.md 要求「不用颜色单独传达信息」——所以调用方必须同时给文字（[StatusLine] 保证这点）。
 * 纯装饰的圆点用 tint 上色，不用整块背景铺色。
 */
internal fun Context.statusDot(tone: StatusTone): View = View(this).apply {
    // 纯装饰点不能成为 TalkBack 的无名焦点/播报对象；状态含义由旁边的文字承担。
    importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO
    background = ContextCompat.getDrawable(this@statusDot, R.drawable.agw_dot)?.mutate()?.apply {
        setTint(color(tone.colorRes()))
    }
    layoutParams = LinearLayout.LayoutParams(
        dimenPx(R.dimen.agw_dot_size),
        dimenPx(R.dimen.agw_dot_size),
    ).apply { marginEnd = dp(8) }
}

/** 「● 文字」：指示点 + 状态名，颜色只落在点与文字上。 */
internal fun Context.statusLine(tone: StatusTone, label: String): LinearLayout =
    LinearLayout(this).apply {
        orientation = LinearLayout.HORIZONTAL
        gravity = Gravity.CENTER_VERTICAL
        addView(statusDot(tone))
        addView(text(label, R.dimen.agw_text_subtitle, tone.colorRes(), bold = true))
    }

// ---------- 卡片 ----------

/**
 * 卡片容器：卡片底 + 1dp 描边 + 8dp 圆角 + 16dp 内边距。
 * 内部纵向排列设置行。
 */
internal fun Context.card(): LinearLayout = LinearLayout(this).apply {
    orientation = LinearLayout.VERTICAL
    background = ContextCompat.getDrawable(this@card, R.drawable.agw_card)
    val pad = dimenPx(R.dimen.agw_card_padding)
    setPadding(pad, dimenPx(R.dimen.agw_space_s), pad, dimenPx(R.dimen.agw_space_s))
}

/** 卡片内设置行之间的细分隔线。 */
internal fun Context.divider(): View = View(this).apply {
    setBackgroundColor(color(R.color.agw_stroke))
    layoutParams = LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, dp(1)).apply {
        topMargin = dimenPx(R.dimen.agw_space_s)
        bottomMargin = dimenPx(R.dimen.agw_space_s)
    }
}

/**
 * 设置行：左侧「标题 + 说明」，右侧放控件。
 *
 * Material 3 范式：说明在标题下方单栏堆叠，控件靠右；整行高度至少 48dp。
 * @param trailing 右侧控件；null 表示整行是纯文字
 */
internal fun Context.settingRow(
    title: String,
    description: String? = null,
    trailing: View? = null,
): LinearLayout = LinearLayout(this).apply {
    // 大字体下右侧控件可能占掉整行，把标题挤到不可读；改为上下堆叠，先保证文字完整。
    val stackForLargeText = resources.configuration.fontScale > 1f
    orientation = if (stackForLargeText) LinearLayout.VERTICAL else LinearLayout.HORIZONTAL
    gravity = if (stackForLargeText) Gravity.START else Gravity.CENTER_VERTICAL
    minimumHeight = dimenPx(R.dimen.agw_touch_target)
    setPadding(0, dimenPx(R.dimen.agw_space_s), 0, dimenPx(R.dimen.agw_space_s))

    val labels = LinearLayout(this@settingRow).apply {
        orientation = LinearLayout.VERTICAL
        addView(itemTitle(title))
        if (description != null) addView(itemDescription(description))
    }
    if (stackForLargeText) {
        addView(labels, LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            LinearLayout.LayoutParams.WRAP_CONTENT,
        ))
    } else {
        addView(labels, LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f))
    }
    if (trailing != null) {
        addView(trailing, LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.WRAP_CONTENT,
            LinearLayout.LayoutParams.WRAP_CONTENT,
        ).apply {
            if (stackForLargeText) {
                topMargin = dimenPx(R.dimen.agw_space_s)
                gravity = Gravity.END
            } else {
                marginStart = dimenPx(R.dimen.agw_space_m)
            }
        })
    }
}

/** 只读字段：控件底 + 描边 + 6dp 圆角，等宽显示地址、设备 id 这类不该被编辑的值。 */
internal fun Context.readOnlyField(value: String): TextView =
    text(value, R.dimen.agw_text_body, R.color.agw_text).apply {
        background = ContextCompat.getDrawable(this@readOnlyField, R.drawable.agw_control_bg)
        setPadding(dimenPx(R.dimen.agw_space_m), dimenPx(R.dimen.agw_space_m),
            dimenPx(R.dimen.agw_space_m), dimenPx(R.dimen.agw_space_m))
        // 地址可能很长，允许换行而不是横向溢出
        isSingleLine = false
        setTextIsSelectable(true)
        maxLines = 2
    }

// ---------- 控件 ----------

/** 主按钮：强调色实底。 */
internal fun Context.primaryButton(label: String, onClick: () -> Unit): android.widget.Button =
    android.widget.Button(this, null, 0).apply {
        setText(label)
        setBackgroundResource(R.drawable.agw_button_primary)
        setTextColor(color(R.color.agw_card))
        setTextSize(TypedValue.COMPLEX_UNIT_PX, dimenPx(R.dimen.agw_text_body).toFloat())
        isAllCaps = false
        minHeight = dimenPx(R.dimen.agw_touch_target)
        minWidth = 0
        setPadding(dimenPx(R.dimen.agw_space_l), 0, dimenPx(R.dimen.agw_space_l), 0)
        stateListAnimator = null
        setOnClickListener { onClick() }
    }

/** 次级按钮：描边 + 强调色文字。回调收到按钮本身，便于切换文案（如「显示/隐藏」）。 */
internal fun Context.secondaryButton(
    label: String,
    onClick: (android.widget.Button) -> Unit,
): android.widget.Button =
    android.widget.Button(this, null, 0).apply {
        setText(label)
        setBackgroundResource(R.drawable.agw_button_secondary)
        setTextColor(color(R.color.agw_accent))
        setTextSize(TypedValue.COMPLEX_UNIT_PX, dimenPx(R.dimen.agw_text_body).toFloat())
        isAllCaps = false
        minHeight = dimenPx(R.dimen.agw_touch_target)
        minWidth = 0
        setPadding(dimenPx(R.dimen.agw_space_l), 0, dimenPx(R.dimen.agw_space_l), 0)
        stateListAnimator = null
        setOnClickListener { onClick(this) }
    }

/**
 * 开关：Material 3 范式放在行尾，跟随主题强调色。
 * 触控目标 ≥ 48dp、可键盘/无障碍聚焦（SwitchCompat 自带）。
 */
internal fun Context.toggleSwitch(checked: Boolean, onChange: (Boolean) -> Unit): SwitchCompat =
    SwitchCompat(this).apply {
        isChecked = checked
        // 轨道/滑块跟随主题强调色；未选中时回退到中性色，不能看起来像已开启。
        runCatching {
            val states = arrayOf(intArrayOf(android.R.attr.state_checked), intArrayOf())
            setThumbTintList(android.content.res.ColorStateList(
                states,
                intArrayOf(themeColor(android.R.attr.colorControlActivated), color(R.color.agw_text_secondary)),
            ))
            setTrackTintList(android.content.res.ColorStateList(
                states,
                intArrayOf(color(R.color.agw_accent_subtle), color(R.color.agw_stroke)),
            ))
        }
        minWidth = dimenPx(R.dimen.agw_touch_target)
        minHeight = dimenPx(R.dimen.agw_touch_target)
        setOnCheckedChangeListener { _, isChecked -> onChange(isChecked) }
    }

/**
 * 一排按钮（主 + 次），等宽。
 * 图标按钮的可访问名称由文字本身提供（DESIGN.md：图标按钮要有可访问名称）。
 */
internal fun Context.buttonRow(vararg buttons: android.widget.Button): LinearLayout = LinearLayout(this).apply {
    orientation = LinearLayout.HORIZONTAL
    setPadding(0, dimenPx(R.dimen.agw_space_s), 0, 0)
    buttons.forEachIndexed { index, b ->
        addView(b, LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply {
            if (index > 0) marginStart = dimenPx(R.dimen.agw_space_s)
        })
    }
}

// ---------- 页面 ----------

/**
 * 页面根容器：背景色 + 16dp 左右留白，各分组之间 24dp。
 *
 * 状态条常驻在顶部（`appbar` 语义），其余内容滚动。
 * 这里返回的是 ScrollView，状态条由调用方放在外面固定住。
 */
internal fun Context.pageScroll(content: LinearLayout): android.widget.ScrollView =
    android.widget.ScrollView(this).apply {
        setBackgroundColor(color(R.color.agw_background))
        isFillViewport = true
        addView(content)
    }

/** 分组之间的间距容器。 */
internal fun Context.section(): LinearLayout = LinearLayout(this).apply {
    orientation = LinearLayout.VERTICAL
    setPadding(dimenPx(R.dimen.agw_page_padding), dimenPx(R.dimen.agw_space_m),
        dimenPx(R.dimen.agw_page_padding), 0)
}

/** 小工具：给 View 加外边距。 */
internal fun View.withTopMargin(context: Context, marginDpRes: Int): View = also {
    (layoutParams as? LinearLayout.LayoutParams)?.let { lp ->
        lp.topMargin = context.dimenPx(marginDpRes)
        layoutParams = lp
    }
}