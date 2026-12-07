package com.attentiongateway.android.collect

import android.app.KeyguardManager
import android.content.Context
import android.os.PowerManager
import android.util.Log
import com.attentiongateway.core.heartbeat.ScreenSnapshot

/**
 * 锁屏 / 亮屏二态采集。
 *
 * 判定顺序：
 * 1. `PowerManager.isInteractive == false` → 熄屏（同时也必然锁着，用户拿不到手机）；
 * 2. 亮屏但 `KeyguardManager.isKeyguardLocked` → 停在锁屏界面；
 * 3. 其余 → 亮屏解锁，人可能在用。
 *
 * 这两个 API 都不需要特殊权限，是所有采集里最稳的一路——所以心跳策略完全建立在它上面。
 */
class ScreenStateReader(private val context: Context) {

    private val powerManager: PowerManager? =
        context.getSystemService(Context.POWER_SERVICE) as? PowerManager
    private val keyguardManager: KeyguardManager? =
        context.getSystemService(Context.KEYGUARD_SERVICE) as? KeyguardManager

    fun read(): ScreenSnapshot {
        val interactive = try {
            powerManager?.isInteractive ?: true
        } catch (e: Exception) {
            Log.w(TAG, "读取 PowerManager 失败，按亮屏处理", e)
            true
        }
        if (!interactive) return ScreenSnapshot.SCREEN_OFF

        val locked = try {
            keyguardManager?.isKeyguardLocked ?: false
        } catch (e: Exception) {
            Log.w(TAG, "读取 KeyguardManager 失败，按未锁屏处理", e)
            false
        }
        return if (locked) ScreenSnapshot.LOCKED_SCREEN_ON else ScreenSnapshot.UNLOCKED
    }

    companion object {
        private const val TAG = "AgwScreen"
    }
}