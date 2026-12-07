package com.attentiongateway.android.keepalive

import android.content.Context
import android.util.Log
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.Worker
import androidx.work.WorkerParameters
import com.attentiongateway.android.agwContainer
import com.attentiongateway.android.service.SignalService
import java.util.concurrent.TimeUnit

/**
 * 看门狗：每 15 分钟检查一次「采集开关还开着、但服务没在跑」，是就重新拉起。
 *
 * 为什么用 WorkManager 而不是 AlarmManager：
 * - AlarmManager 在国产 ROM 上被冻结得更彻底，而且 `setExactAndAllowWhileIdle` 需要精确闹钟权限；
 * - WorkManager 由系统 JobScheduler 托管，被杀的进程会随任务重新创建，是「最不容易被针对」的路径；
 * - 15 分钟是周期任务的最短间隔，已经是能做的最小周期。
 *
 * 它**不保证准时**，也不保证在「极致省电 / 深度睡眠」下能跑。这就是为什么 UI 上必须让用户
 * 去开厂商白名单——看门狗只能兜底，不能代替白名单。详见 docs/KEEP_ALIVE.md。
 */
class KeepAliveWorker(
    context: Context,
    params: WorkerParameters,
) : Worker(context, params) {

    override fun doWork(): Result {
        val container = applicationContext.agwContainer
        val enabled = runCatching { container.settings.collectionEnabled }.getOrDefault(false)
        if (!enabled) {
            Log.d(TAG, "采集开关关闭，跳过")
            return Result.success()
        }
        if (!SignalService.isRunning) {
            Log.i(TAG, "服务不在运行，尝试重新拉起")
            SignalService.start(applicationContext)
        }
        return Result.success()
    }

    companion object {
        private const val TAG = "AgwWatchdog"
        const val NAME = "agw-keepalive"

        /** 幂等排程：同一时刻只会有一个看门狗任务。 */
        fun schedule(context: Context) {
            runCatching {
                val request = PeriodicWorkRequestBuilder<KeepAliveWorker>(15, TimeUnit.MINUTES).build()
                WorkManager.getInstance(context).enqueueUniquePeriodicWork(
                    NAME,
                    ExistingPeriodicWorkPolicy.KEEP,
                    request,
                )
            }.onFailure { Log.e(TAG, "排程看门狗失败", it) }
        }

        fun cancel(context: Context) {
            runCatching { WorkManager.getInstance(context).cancelUniqueWork(NAME) }
        }
    }
}