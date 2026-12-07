package com.attentiongateway.android.collect

import android.app.AppOpsManager
import android.content.Context
import android.os.Build
import android.os.Process

/**
 * 「使用情况访问」权限的检测与申请入口。
 *
 * 关键事实：`PACKAGE_USAGE_STATS` 是**特殊权限**，不能用 requestPermissions() 弹窗申请，
 * 只能把用户送到系统设置页手动打开。所以这条是整个前台应用采集的前提，
 * 拿不到就必须在 UI 上明确告诉用户「现在只能采锁屏状态」，而不是静默失败。
 */
object UsageAccess {

    /** 是否已授予使用情况访问。 */
    fun isGranted(context: Context): Boolean {
        val appOps = context.getSystemService(Context.APP_OPS_SERVICE) as? AppOpsManager
            ?: return false
        val mode = try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                appOps.unsafeCheckOpNoThrow(
                    AppOpsManager.OPSTR_GET_USAGE_STATS,
                    Process.myUid(),
                    context.packageName,
                )
            } else {
                @Suppress("DEPRECATION")
                appOps.checkOpNoThrow(
                    AppOpsManager.OPSTR_GET_USAGE_STATS,
                    Process.myUid(),
                    context.packageName,
                )
            }
        } catch (e: Exception) {
            return false
        }
        return mode == AppOpsManager.MODE_ALLOWED
    }
}