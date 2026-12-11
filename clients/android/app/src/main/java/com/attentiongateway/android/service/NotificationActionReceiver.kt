package com.attentiongateway.android.service

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.util.Log
import com.attentiongateway.android.agwContainer
import com.attentiongateway.core.model.AckAction
import com.attentiongateway.core.model.NotificationAck
import com.attentiongateway.core.time.Rfc3339

/**
 * 处理用户**划掉**通知的动作。
 *
 * 为什么不用「点开」来记 read：Android 10+ 禁止后台启动 Activity，
 * 从广播里拉起界面极可能失败。点开的动作改成由 MainActivity 自己在启动时补记（见 MainActivity）。
 * 划掉则是纯粹的广播语义，这里处理最稳。
 */
class NotificationActionReceiver : BroadcastReceiver() {

    override fun onReceive(context: Context, intent: Intent?) {
        if (intent?.action != ACTION_DISMISSED) return
        val notificationId = intent.getStringExtra(NotificationDispatcher.EXTRA_NOTIFICATION_ID)
        if (notificationId.isNullOrBlank()) return

        val now = System.currentTimeMillis()
        val container = context.agwContainer
        val ack = NotificationAck(
            notificationId = notificationId,
            deviceId = container.settings.deviceId,
            action = AckAction.DISMISSED,
            at = Rfc3339.fromMillis(now),
        )
        container.delivered.markUserHandled(notificationId, AckAction.DISMISSED)
        container.outbox.use {
            it.enqueueAck(ack.toJson(), dedupeKey = "ack:$notificationId:${AckAction.DISMISSED.wire}", nowMillis = now)
        }
        container.dispatcher.cancel(notificationId)

        // 服务在跑就顺带催一次上报；不在跑且采集仍开着就拉起。
        // 用户已经关掉采集时不能借一条旧通知的划掉动作把采集重新打开。
        if (container.settings.collectionEnabled) {
            if (SignalService.isRunning) SignalService.flushNow(context) else SignalService.start(context)
        }
        Log.d(TAG, "已记录 dismissed: $notificationId")
    }

    companion object {
        private const val TAG = "AgwNotifAction"
        const val ACTION_DISMISSED = "com.attentiongateway.android.action.NOTIFICATION_DISMISSED"
    }
}