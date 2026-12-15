package com.attentiongateway.android.service

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.util.Log
import androidx.core.app.NotificationCompat
import com.attentiongateway.android.R
import com.attentiongateway.android.net.ApiResult
import com.attentiongateway.android.ui.MainActivity
import com.attentiongateway.core.notify.AppImportance
import com.attentiongateway.core.notify.NotificationChannelSpec
import com.attentiongateway.core.notify.NotificationChannels
import com.attentiongateway.core.notify.NotificationIntentTokens
import com.attentiongateway.core.notify.ShowRequest

/**
 * 所有系统通知的构造与投递。
 *
 * 设计要点：
 * 1. 通道重要性只能在创建时定，所以 core 里预先定义好四档（[NotificationChannels]），这里只负责创建；
 * 2. **前台常驻通知**和**待投递通知**用不同的通道——常驻那条必须静默，否则 20 秒响一次；
 * 3. 投递失败（没给通知权限）不算异常，返回 false，由服务回执 failed 给 server。
 *
 * 已知限制：样式只有 BigTextStyle，通知里的按钮只有「打开」。这是刻意的最小实现——
 * 多按钮（稍后提醒 / 直接回复）需要 server 侧的语义支持，现在没有。
 */
class NotificationDispatcher(
    private val context: Context,
    private val intentSecret: () -> String,
) {

    private val manager: NotificationManager? =
        context.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager

    /** 弹一条待投递通知。返回是否成功进入通知栏。 */
    fun show(request: ShowRequest): Boolean {
        val n = request.notification
        val spec = request.channel
        val notificationId = requestCode(n.id)
        val authToken = NotificationIntentTokens.tokenFor(intentSecret(), n.id)
        val contentIntent = PendingIntent.getActivity(
            context,
            notificationId,
            Intent(context, MainActivity::class.java).apply {
                putExtra(EXTRA_NOTIFICATION_ID, n.id)
                if (authToken != null) putExtra(EXTRA_NOTIFICATION_AUTH, authToken)
                flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP
            },
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        val deleteIntent = PendingIntent.getBroadcast(
            context,
            notificationId,
            Intent(context, NotificationActionReceiver::class.java).apply {
                action = NotificationActionReceiver.ACTION_DISMISSED
                putExtra(EXTRA_NOTIFICATION_ID, n.id)
            },
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )

        val builder = NotificationCompat.Builder(context, spec.id)
            .setSmallIcon(R.drawable.ic_stat_gateway)
            .setContentTitle(n.title)
            .setContentText(n.body)
            .setStyle(NotificationCompat.BigTextStyle().bigText(n.body))
            // 认证通过前不能让系统先清掉通知；有效点击在 MainActivity 里手动 cancel。
            .setAutoCancel(false)
            .setOnlyAlertOnce(false)
            .setCategory(NotificationCompat.CATEGORY_MESSAGE)
            .setPriority(preOsPriority(spec))
            .setContentIntent(contentIntent)
            .setDeleteIntent(deleteIntent)
            .setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
            .setPublicVersion(
                NotificationCompat.Builder(context, spec.id)
                    .setSmallIcon(R.drawable.ic_stat_gateway)
                    .setContentTitle(context.getString(R.string.app_name))
                    .setContentText(context.getString(R.string.notif_public_text))
                    .build(),
            )
            // 通知来源要能看见：用户得知道自己收到的是哪个 Agent 的通知
            .setSubText(if (n.sourceAgent.isBlank()) null else n.sourceAgent)

        val notificationManager = manager ?: return false
        if (!notificationManager.areNotificationsEnabled()) {
            Log.w(TAG, "没有通知权限，投递失败")
            return false
        }
        val channel = notificationManager.getNotificationChannel(spec.id)
        if (channel == null) {
            Log.w(TAG, "通知通道不存在，投递失败: ${spec.id}")
            return false
        }
        if (channel.importance == NotificationManager.IMPORTANCE_NONE) {
            Log.w(TAG, "通知通道被用户关闭，投递失败: ${spec.id}")
            return false
        }
        return try {
            notificationManager.notify(n.id, NOTIFICATION_ID_BASE, builder.build())
            true
        } catch (e: SecurityException) {
            Log.w(TAG, "没有通知权限，投递失败", e)
            false
        } catch (e: Exception) {
            Log.e(TAG, "投递通知失败", e)
            false
        }
    }

    fun cancel(notificationId: String) {
        manager?.cancel(notificationId, NOTIFICATION_ID_BASE)
    }

    /**
     * 当前仍在系统通知栏里的本应用通知 tag（tag 就是 server 通知 id）。
     * null 表示读取失败/系统服务不可用；调用方必须把它和「确实没有活通知」区分开。
     */
    fun activeNotificationTags(): Set<String>? {
        val notificationManager = manager ?: return null
        return runCatching {
            notificationManager.activeNotifications?.mapNotNull { it.tag }?.toSet() ?: emptySet()
        }.getOrNull()
    }

    fun cancelAll() {
        manager?.cancelAll()
    }

    // ---------- 前台常驻通知 ----------

    fun buildForegroundNotification(text: String): Notification {
        val stopIntent = PendingIntent.getService(
            context,
            1,
            Intent(context, SignalService::class.java).setAction(SignalService.ACTION_STOP),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        val openIntent = PendingIntent.getActivity(
            context,
            2,
            Intent(context, MainActivity::class.java).apply {
                flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP
            },
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        return NotificationCompat.Builder(context, CHANNEL_SERVICE)
            .setSmallIcon(R.drawable.ic_stat_gateway)
            .setContentTitle(context.getString(R.string.fg_title))
            .setContentText(text)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setSilent(true)
            .setShowWhen(false)
            .setCategory(NotificationCompat.CATEGORY_SERVICE)
            .setPriority(NotificationCompat.PRIORITY_LOW)
            .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
            .setContentIntent(openIntent)
            .addAction(0, context.getString(R.string.fg_action_stop), stopIntent)
            .build()
    }

    fun updateForeground(text: String) {
        runCatching { manager?.notify(FG_NOTIFICATION_ID, buildForegroundNotification(text)) }
    }

    companion object {
        private const val TAG = "AgwNotify"
        const val FG_NOTIFICATION_ID = 1001
        const val CHANNEL_SERVICE = "agw_service"
        const val EXTRA_NOTIFICATION_ID = "agw_notification_id"
        const val EXTRA_NOTIFICATION_AUTH = "agw_notification_auth"

        /** 用 tag=通知 id 隔离，id 位固定；这样 cancel(tag) 能精确取消单条。 */
        private const val NOTIFICATION_ID_BASE = 2001

        /**
         * 创建全部通知通道。必须在 Application.onCreate 里调一次——
         * 通道一旦创建，重要性就不能改了，所以这里要一次建对。
         */
        fun ensureChannels(context: Context) {
            val manager = context.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager
                ?: return

            val serviceChannel = NotificationChannel(
                CHANNEL_SERVICE,
                context.getString(R.string.fg_channel_name),
                NotificationManager.IMPORTANCE_LOW,
            ).apply {
                description = context.getString(R.string.fg_channel_description)
                setShowBadge(false)
                setSound(null, null)
                enableVibration(false)
                lockscreenVisibility = Notification.VISIBILITY_PRIVATE
            }
            manager.createNotificationChannel(serviceChannel)

            for (spec in NotificationChannels.all) {
                manager.createNotificationChannel(spec.toAndroidChannel(context))
            }
        }

        /**
         * 通道名/描述按 id 取本地化资源。
         *
         * 为什么不让 core 直接带文案：core 是纯 JVM 模块，不能引用 R.string；
         * 而通道名会显示在系统设置里，必须跟着应用语言变。
         * 所以 core 只定义 id 与行为（重要性/声音/震动），文案在 app 层映射。
         *
         * **平台事实（API 34 emulator 实证）**：同名重建通道**会**更新名称和描述——
         * 锁定的只是 importance/声音/震动等行为字段（用户改过后系统忽略）。
         * 之前注释声称「名称创建后不可变」是错的，这个错误认知曾导致切语言后
         * 通道名残留旧语言（已在 MainActivity.onCreate 修复：重建时按当前
         * locale 重跑 ensureChannels）。不需要 delete+recreate——那会清掉
         * 用户自定义的通道设置，而同名重建不会。
         */
        private fun NotificationChannelSpec.localizedName(context: Context): String =
            context.getString(channelNameRes(this))

        private fun NotificationChannelSpec.localizedDescription(context: Context): String =
            context.getString(channelDescriptionRes(this))

        private fun channelNameRes(spec: NotificationChannelSpec): Int = when (spec.id) {
            NotificationChannels.URGENT.id -> R.string.channel_urgent_name
            NotificationChannels.HIGH.id -> R.string.channel_high_name
            NotificationChannels.LOW.id -> R.string.channel_low_name
            else -> R.string.channel_normal_name
        }

        private fun channelDescriptionRes(spec: NotificationChannelSpec): Int = when (spec.id) {
            NotificationChannels.URGENT.id -> R.string.channel_urgent_desc
            NotificationChannels.HIGH.id -> R.string.channel_high_desc
            NotificationChannels.LOW.id -> R.string.channel_low_desc
            else -> R.string.channel_normal_desc
        }

        private fun NotificationChannelSpec.toAndroidChannel(context: Context): NotificationChannel =
            NotificationChannel(id, localizedName(context), importance.androidLevel).apply {
                description = localizedDescription(context)
                enableVibration(vibrate)
                setShowBadge(true)
                lockscreenVisibility = Notification.VISIBILITY_PRIVATE
                if (!playSound) {
                    setSound(null, null)
                }
                if (bypassDnd) {
                    // 需要系统单独授予勿扰豁免；没有授权时系统会静默忽略，不会崩
                    setBypassDnd(true)
                }
            }

        private fun preOsPriority(spec: NotificationChannelSpec): Int = when (spec.importance) {
            AppImportance.HIGH -> NotificationCompat.PRIORITY_HIGH
            AppImportance.DEFAULT -> NotificationCompat.PRIORITY_DEFAULT
            AppImportance.LOW -> NotificationCompat.PRIORITY_LOW
            AppImportance.MIN -> NotificationCompat.PRIORITY_MIN
        }

        /** 通知 id 的 hash 可能为负，PendingIntent 的 requestCode 取绝对值避免异常。 */
        fun requestCode(notificationId: String): Int = notificationId.hashCode() and 0x7FFF_FFFF
    }
}

/** ApiResult 的日志描述，服务里多处要用。 */
internal fun ApiResult<*>.describe(): String = when (this) {
    is ApiResult.Ok -> "ok"
    is ApiResult.NetworkError -> "network:$message"
    is ApiResult.HttpError -> "http:$code ${body.take(120)}"
    is ApiResult.ContractError -> "contract:$message"
}