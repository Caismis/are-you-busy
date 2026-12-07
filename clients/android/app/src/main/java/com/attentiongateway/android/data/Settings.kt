package com.attentiongateway.android.data

import android.content.Context
import android.content.SharedPreferences
import com.attentiongateway.android.BuildConfig
import java.util.UUID

/**
 * 本地设置与运行统计。全部落在 SharedPreferences 里：
 * 只有几个标量，用不着 Room，也不想为这点数据引一个数据库。
 *
 * 线程安全：SharedPreferences 的单个 put 是原子的，但「读-改-写」不是，
 * 所以所有复合操作都走 [lock]。
 */
class Settings(context: Context) {

    private val prefs: SharedPreferences =
        context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
    private val lock = Any()

    /** 服务器地址，例如 `http://192.168.1.2:8080`。用户可以在设置页改，无需重新打包。 */
    var serverUrl: String
        get() = prefs.getString(KEY_SERVER_URL, BuildConfig.DEFAULT_SERVER_URL).orEmpty()
        set(value) {
            prefs.edit().putString(KEY_SERVER_URL, normalizeBaseUrl(value)).apply()
        }

    /** bearer token，对应 server 的 `AGW_TOKEN`；留空表示 server 未开启鉴权。 */
    var token: String
        get() = prefs.getString(KEY_TOKEN, "").orEmpty()
        set(value) {
            prefs.edit().putString(KEY_TOKEN, value.trim()).apply()
        }

    /** 用户是否开启采集。关掉后前台服务会停。 */
    var collectionEnabled: Boolean
        get() = prefs.getBoolean(KEY_ENABLED, false)
        set(value) {
            prefs.edit().putBoolean(KEY_ENABLED, value).apply()
        }

    /**
     * 设备标识。首次安装生成一次并持久化。
     * 格式 `android-<8位随机>`：server 侧用它区分设备、按 deviceId 拉取待投递通知。
     */
    val deviceId: String
        get() {
            prefs.getString(KEY_DEVICE_ID, null)?.let { return it }
            synchronized(lock) {
                prefs.getString(KEY_DEVICE_ID, null)?.let { return it }
                val generated = "android-" + UUID.randomUUID().toString().replace("-", "").take(8)
                prefs.edit().putString(KEY_DEVICE_ID, generated).apply()
                return generated
            }
        }

    // ---------- 运行统计（给 UI 看，不进协议） ----------

    var lastSignalAtMillis: Long
        get() = prefs.getLong(KEY_LAST_SIGNAL_AT, 0L)
        set(value) {
            prefs.edit().putLong(KEY_LAST_SIGNAL_AT, value).apply()
        }

    var lastUploadAtMillis: Long
        get() = prefs.getLong(KEY_LAST_UPLOAD_AT, 0L)
        set(value) {
            prefs.edit().putLong(KEY_LAST_UPLOAD_AT, value).apply()
        }

    var lastUploadError: String?
        get() = prefs.getString(KEY_LAST_UPLOAD_ERROR, null)
        set(value) {
            prefs.edit().putString(KEY_LAST_UPLOAD_ERROR, value?.take(300)).apply()
        }

    var lastNotificationPollAtMillis: Long
        get() = prefs.getLong(KEY_LAST_POLL_AT, 0L)
        set(value) {
            prefs.edit().putLong(KEY_LAST_POLL_AT, value).apply()
        }

    // ---------- 交互估算 ----------

    /** 最近一次观察到的用户交互时刻（亮屏 / 解锁 / 前台应用切换）。 */
    var lastInteractionAtMillis: Long
        get() = prefs.getLong(KEY_LAST_INTERACTION_AT, 0L)
        set(value) {
            prefs.edit().putLong(KEY_LAST_INTERACTION_AT, value).apply()
        }

    /** 记录一次解锁，并顺手裁掉窗口外的历史。 */
    fun recordUnlock(nowMillis: Long, keepWindowMillis: Long = 24 * 60 * 60 * 1000L) {
        synchronized(lock) {
            val kept = recentUnlockMillis(nowMillis, keepWindowMillis) + nowMillis
            prefs.edit().putString(KEY_UNLOCKS, kept.joinToString(",")).apply()
        }
    }

    /** 指定时间窗口内（含边界）的解锁时刻。 */
    fun recentUnlockMillis(nowMillis: Long, windowMillis: Long): List<Long> {
        val raw = prefs.getString(KEY_UNLOCKS, null).orEmpty()
        if (raw.isBlank()) return emptyList()
        val cutoff = nowMillis - windowMillis
        return raw.split(',')
            .mapNotNull { it.trim().toLongOrNull() }
            .filter { it >= cutoff && it <= nowMillis }
            .sorted()
    }

    fun clearRuntimeStats() {
        prefs.edit()
            .remove(KEY_LAST_UPLOAD_ERROR)
            .apply()
    }

    companion object {
        private const val PREFS_NAME = "agw_settings"
        private const val KEY_SERVER_URL = "server_url"
        private const val KEY_TOKEN = "token"
        private const val KEY_ENABLED = "collection_enabled"
        private const val KEY_DEVICE_ID = "device_id"
        private const val KEY_LAST_SIGNAL_AT = "last_signal_at"
        private const val KEY_LAST_UPLOAD_AT = "last_upload_at"
        private const val KEY_LAST_UPLOAD_ERROR = "last_upload_error"
        private const val KEY_LAST_POLL_AT = "last_poll_at"
        private const val KEY_LAST_INTERACTION_AT = "last_interaction_at"
        private const val KEY_UNLOCKS = "unlock_history"

        /**
         * 补全 scheme、去掉末尾斜杠。
         * 用户经常直接填 `192.168.1.2:8080`，不补 `http://` 的话 OkHttp 会直接抛异常。
         */
        fun normalizeBaseUrl(input: String): String {
            val trimmed = input.trim()
            if (trimmed.isEmpty()) return BuildConfig.DEFAULT_SERVER_URL
            val withScheme = if (trimmed.startsWith("http://") || trimmed.startsWith("https://")) {
                trimmed
            } else {
                "http://$trimmed"
            }
            return withScheme.trimEnd('/')
        }
    }
}