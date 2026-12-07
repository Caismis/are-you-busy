package com.attentiongateway.android.collect

import android.content.Context
import android.media.AudioManager
import android.util.Log

/**
 * 麦克风占用采集（会议 / 语音消息）。
 *
 * **不确定点（重要）**：`AudioManager.getActiveRecordingConfigurations()` 在公开文档里
 * 并没有保证普通应用一定能读——部分系统版本会抛 SecurityException（需要 MODIFY_AUDIO_ROUTING
 * 这类签名权限）。所以这里一律 try/catch，读不到就当 false，绝不让它拖垮整个采集。
 *
 * 如果实测在目标机型上都读不到，这个字段就永远是 false；server 侧不能把它当「没开会」的证据，
 * 只能当「没证据」——文档里已经这么写了。
 */
class AudioStateReader(private val context: Context) {

    fun isMicInUse(): Boolean {
        val audioManager = context.getSystemService(Context.AUDIO_SERVICE) as? AudioManager
            ?: return false
        return try {
            audioManager.activeRecordingConfigurations.isNotEmpty()
        } catch (e: SecurityException) {
            Log.d(TAG, "无权限读取录音配置，麦克风状态不可知")
            false
        } catch (e: Exception) {
            Log.d(TAG, "读取录音配置失败", e)
            false
        }
    }

    companion object {
        private const val TAG = "AgwAudio"
    }
}