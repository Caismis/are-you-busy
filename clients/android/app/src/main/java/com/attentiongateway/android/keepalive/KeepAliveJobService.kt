package com.attentiongateway.android.keepalive

import android.app.job.JobInfo
import android.app.job.JobParameters
import android.app.job.JobScheduler
import android.app.job.JobService
import android.content.ComponentName
import android.content.Context
import android.util.Log
import com.attentiongateway.android.agwContainer
import com.attentiongateway.android.service.SignalService
import java.util.concurrent.TimeUnit

/**
 * 看门狗：每 15 分钟检查一次「采集开关还开着、但服务没在跑」，是就重新拉起。
 *
 * 这里直接使用 JobScheduler，不再叠 WorkManager：
 * - minSdk 26 上 JobScheduler 一定存在，简单周期任务不需要 WorkManager 的兼容层；
 * - 少一层内部队列后，`adb shell cmd jobscheduler run -f` 验证的就是生产同一条执行路径；
 * - `setPersisted(true)` 让任务跨重启保留，BOOT/MY_PACKAGE_REPLACED 里仍会幂等补齐。
 *
 * 它不保证准时，也不保证在极致省电/厂商冻结下执行；那些限制仍写在 docs/KEEP_ALIVE.md。
 */
class KeepAliveJobService : JobService() {

    override fun onStartJob(params: JobParameters): Boolean {
        val container = applicationContext.agwContainer
        val enabled = runCatching { container.settings.collectionEnabled }.getOrDefault(false)
        Log.d(TAG, "看门狗执行，采集开关=$enabled")
        if (!enabled) {
            Log.d(TAG, "采集开关关闭，跳过")
            return false
        }
        if (!SignalService.isRunning) {
            Log.i(TAG, "服务不在运行，尝试重新拉起")
            SignalService.start(applicationContext)
        }
        return false
    }

    override fun onStopJob(params: JobParameters): Boolean = false

    companion object {
        private const val TAG = "AgwWatchdog"
        const val JOB_ID = 42001
        private val PERIOD_MILLIS = TimeUnit.MINUTES.toMillis(15)

        /** 幂等排程：已排好的周期任务不因进程每次启动而重置计时。 */
        fun schedule(context: Context) {
            runCatching {
                val scheduler = context.getSystemService(JobScheduler::class.java) ?: return@runCatching
                if (scheduler.allPendingJobs.none { it.id == JOB_ID }) {
                    val job = JobInfo.Builder(
                        JOB_ID,
                        ComponentName(context, KeepAliveJobService::class.java),
                    )
                        .setPeriodic(PERIOD_MILLIS)
                        .setPersisted(true)
                        .build()
                    scheduler.schedule(job)
                }
            }.onFailure { Log.e(TAG, "排程看门狗失败", it) }
        }

        fun cancel(context: Context) {
            runCatching {
                context.getSystemService(JobScheduler::class.java)?.cancel(JOB_ID)
            }
        }
    }
}
