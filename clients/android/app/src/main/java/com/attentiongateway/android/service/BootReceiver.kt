package com.attentiongateway.android.service

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.util.Log
import com.attentiongateway.android.agwContainer
import com.attentiongateway.android.keepalive.KeepAliveJobService

/**
 * 开机 / 应用更新后重启采集。
 *
 * 现实：**这条在国产 ROM 上能不能生效，完全取决于厂商白名单**。
 * 系统会直接丢弃没有自启动权限的应用的 BOOT_COMPLETED 广播，代码层面无解。
 * 所以这个类是「尽力而为」，真正的兜底是 [KeepAliveJobService] 的周期任务。
 *
 * 另一条限制：Android 15 起，从 BOOT_COMPLETED 启动 dataSync 类型前台服务被禁止
 * （这里 targetSdk 34 还没触发，但升级 targetSdk 时必须重新评估，已记录在 docs/KEEP_ALIVE.md）。
 */
class BootReceiver : BroadcastReceiver() {

    override fun onReceive(context: Context, intent: Intent?) {
        val action = intent?.action ?: return
        if (action != Intent.ACTION_BOOT_COMPLETED &&
            action != "android.intent.action.QUICKBOOT_POWERON" &&
            action != Intent.ACTION_MY_PACKAGE_REPLACED
        ) {
            return
        }
        val enabled = runCatching { context.agwContainer.settings.collectionEnabled }.getOrDefault(false)
        Log.i(TAG, "收到 $action，采集开关=$enabled")
        if (enabled) SignalService.start(context)
        // 无论服务能不能起来，都要确认看门狗还在排队
        KeepAliveJobService.schedule(context)
    }

    companion object {
        private const val TAG = "AgwBoot"
    }
}