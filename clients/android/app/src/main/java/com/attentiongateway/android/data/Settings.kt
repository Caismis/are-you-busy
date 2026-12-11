package com.attentiongateway.android.data

import android.content.Context
import android.content.SharedPreferences
import android.util.Log
import androidx.security.crypto.EncryptedSharedPreferences
import androidx.security.crypto.MasterKey
import com.attentiongateway.android.BuildConfig
import com.attentiongateway.core.api.ServerUrl
import com.attentiongateway.core.secret.SecretBackend
import com.attentiongateway.core.secret.SecretStore
import java.util.UUID

/**
 * 本地设置与运行统计。
 *
 * 存储分两处：
 * - **普通 SharedPreferences**：服务器地址、设备 id、开关、运行统计，以及只用于本机通知点击鉴权的随机秘密。
 * - **EncryptedSharedPreferences**（AES256_GCM + Keystore 主密钥）：只有 bearer token。
 *   token 能直接冒充用户操作整台 server，明文躺在 /data/data 里不合适。
 *
 * 降级策略见 [SecretStore]：读不出来就清掉、返回空串，绝不把异常抛给 UI 或前台服务。
 * 这样旧版本残留的明文、Keystore 被系统重置、备份恢复后密钥不匹配等情况都不会导致崩溃。
 *
 * 线程安全：SharedPreferences 的单个 put 是原子的，但「读-改-写」不是，
 * 所以所有复合操作都走 [lock]。
 */
class Settings(context: Context) {

    private val appContext = context.applicationContext
    private val prefs: SharedPreferences =
        appContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
    private val lock = Any()

    /** token 的加密存储。懒加载：只有真正读写 token 时才碰 Keystore。 */
    private val secretStore: SecretStore by lazy { buildSecretStore() }

    /** 服务器地址，例如 `http://192.168.1.2:8080`。用户可以在设置页改，无需重新打包。 */
    var serverUrl: String
        get() = prefs.getString(KEY_SERVER_URL, BuildConfig.DEFAULT_SERVER_URL).orEmpty()
        set(value) {
            prefs.edit().putString(KEY_SERVER_URL, ServerUrl.normalize(value, BuildConfig.DEFAULT_SERVER_URL)).apply()
        }

    /**
     * bearer token，对应 server 的 `AGW_TOKEN`；server 强制要求非空 token；留空会在连接测试和上报时得到 401。
     *
     * 读写都走加密存储。**写入失败会返回 false**（见 [saveToken]），
     * 因为静默失败会让用户以为存上了，实际一直在用旧 token。
     */
    var token: String
        get() = secretStore.readToken()
        set(value) {
            if (!saveToken(value)) {
                Log.w(TAG, "token 写入加密存储失败")
            }
        }

    /** 保存 token，返回是否成功。UI 用它决定要不要提示「保存失败」。 */
    fun saveToken(value: String): Boolean = secretStore.writeToken(value)

    /** 上次读取 token 时是否遇到解密失败（UI 可提示用户重填）。 */
    fun tokenWasReset(): Boolean = secretStore.lastReadWasBroken

    fun clearToken() = secretStore.clearToken()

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

    /**
     * 通知点击 intent 的本地签名秘密。它只证明「这个点击来自本应用真实创建的通知」，
     * 不能操作 server，所以保存在普通私有 SharedPreferences；关键是必须独立于 bearer token，
     * 否则用户轮换 gateway token 后，旧通知的点击会被误判成伪造并丢掉 read。
     */
    val notificationIntentSecret: String
        get() {
            prefs.getString(KEY_NOTIFICATION_INTENT_SECRET, null)?.let { return it }
            synchronized(lock) {
                prefs.getString(KEY_NOTIFICATION_INTENT_SECRET, null)?.let { return it }
                val generated = UUID.randomUUID().toString()
                if (prefs.edit().putString(KEY_NOTIFICATION_INTENT_SECRET, generated).commit()) {
                    return generated
                }
                Log.w(TAG, "notification intent secret 写入失败，通知点击将按不可信处理")
                return ""
            }
        }

    // ---------- 语言 ----------

    /**
     * 用户手动选的语言。空串表示跟随系统。
     * 存的是语言 tag（`en` / `zh`），不存索引——以后加语言不用迁移数据。
     */
    var languageTag: String
        get() = prefs.getString(KEY_LANGUAGE, "").orEmpty()
        set(value) {
            prefs.edit().putString(KEY_LANGUAGE, value.trim()).apply()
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

    var lastStatusPollAtMillis: Long
        get() = prefs.getLong(KEY_LAST_STATUS_POLL_AT, 0L)
        set(value) {
            prefs.edit().putLong(KEY_LAST_STATUS_POLL_AT, value).apply()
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

    // ---------- 加密存储装配 ----------

    /**
     * 构造 token 的加密存储。
     *
     * 三层降级，任何一层失败都不能让应用起不来：
     * 1. 正常：EncryptedSharedPreferences（AES256_GCM，主密钥在 Keystore 里）；
     * 2. 主密钥损坏（系统重置 / 备份恢复）：删掉旧文件重建一次；
     * 3. 仍然失败（例如 Keystore 完全不可用）：退回「内存存储」——本次运行能填能读，
     *    重启后需要重填。**比崩溃或静默丢 token 好**，而且会让用户看到 token 没保存住。
     *
     * 旧版本把 token 明文存在普通 SharedPreferences 的 `token` 键里，
     * 通过 legacyBackend 做一次性迁移（迁移后立刻删明文）。
     */
    private fun buildSecretStore(): SecretStore {
        val legacy = object : SecretBackend {
            override fun read(key: String): String? = prefs.getString(key, null)
            override fun write(key: String, value: String) {
                prefs.edit().putString(key, value).apply()
            }

            override fun clear(key: String) {
                prefs.edit().remove(key).apply()
            }
        }

        val encrypted = createEncryptedPrefs(wipeOnFailure = false) ?: run {
            Log.w(TAG, "加密存储不可用，尝试清掉旧文件重建")
            createEncryptedPrefs(wipeOnFailure = true)
        }

        val backend = if (encrypted != null) {
            SharedPrefsBackend(encrypted)
        } else {
            Log.e(TAG, "加密存储彻底不可用，token 降级为内存存储（重启后需重填）")
            InMemoryBackend()
        }
        return SecretStore(backend, legacyBackend = legacy)
    }

    private fun createEncryptedPrefs(wipeOnFailure: Boolean): SharedPreferences? = try {
        val masterKey = MasterKey.Builder(appContext)
            .setKeyScheme(MasterKey.KeyScheme.AES256_GCM)
            .build()
        EncryptedSharedPreferences.create(
            appContext,
            ENCRYPTED_PREFS_NAME,
            masterKey,
            EncryptedSharedPreferences.PrefKeyEncryptionScheme.AES256_SIV,
            EncryptedSharedPreferences.PrefValueEncryptionScheme.AES256_GCM,
        )
    } catch (e: Exception) {
        if (wipeOnFailure) {
            // 密钥和数据不匹配时，唯一能恢复的办法就是丢掉旧文件重新生成
            appContext.deleteSharedPreferences(ENCRYPTED_PREFS_NAME)
            try {
                val masterKey = MasterKey.Builder(appContext)
                    .setKeyScheme(MasterKey.KeyScheme.AES256_GCM)
                    .build()
                EncryptedSharedPreferences.create(
                    appContext,
                    ENCRYPTED_PREFS_NAME,
                    masterKey,
                    EncryptedSharedPreferences.PrefKeyEncryptionScheme.AES256_SIV,
                    EncryptedSharedPreferences.PrefValueEncryptionScheme.AES256_GCM,
                )
            } catch (retry: Exception) {
                Log.e(TAG, "重建加密存储仍然失败", retry)
                null
            }
        } else {
            Log.w(TAG, "创建加密存储失败", e)
            null
        }
    }

    /** 把 SharedPreferences 适配成 core 的 SecretBackend。 */
    private class SharedPrefsBackend(private val prefs: SharedPreferences) : SecretBackend {
        override fun read(key: String): String? = prefs.getString(key, null)

        @Suppress("ApplySharedPref")
        override fun write(key: String, value: String) {
            // 刻意用 commit 而不是 apply：token 必须立刻落盘，否则进程紧接着被杀会丢。
            // 这是极低频操作（用户手动点保存），阻塞代价可以接受。
            // lint 的 ApplySharedPref 建议在这里不适用，已就地抑制并说明原因。
            if (!prefs.edit().putString(key, value).commit()) {
                throw IllegalStateException("encrypted write failed")
            }
        }

        @Suppress("ApplySharedPref")
        override fun clear(key: String) {
            // 同 write：清 secret 也要立刻生效，避免「以为清掉了其实还在」
            prefs.edit().remove(key).commit()
        }
    }

    /** 最后兜底：Keystore 完全不可用时的内存存储。 */
    private class InMemoryBackend : SecretBackend {
        private val map = mutableMapOf<String, String>()

        @Synchronized
        override fun read(key: String): String? = map[key]

        @Synchronized
        override fun write(key: String, value: String) {
            map[key] = value
        }

        @Synchronized
        override fun clear(key: String) {
            map.remove(key)
        }
    }

    companion object {
        private const val TAG = "AgwSettings"
        private const val PREFS_NAME = "agw_settings"

        /** 加密存储用独立文件：普通设置和秘密数据分开，出问题时好单独清理。 */
        private const val ENCRYPTED_PREFS_NAME = "agw_secrets"

        private const val KEY_SERVER_URL = "server_url"

        /** 旧版本明文 token 的键名，只用于迁移。 */
        private const val KEY_TOKEN = "token"
        private const val KEY_ENABLED = "collection_enabled"
        private const val KEY_DEVICE_ID = "device_id"
        private const val KEY_NOTIFICATION_INTENT_SECRET = "notification_intent_secret"
        private const val KEY_LANGUAGE = "language_tag"
        private const val KEY_LAST_SIGNAL_AT = "last_signal_at"
        private const val KEY_LAST_UPLOAD_AT = "last_upload_at"
        private const val KEY_LAST_UPLOAD_ERROR = "last_upload_error"
        private const val KEY_LAST_POLL_AT = "last_poll_at"
        private const val KEY_LAST_STATUS_POLL_AT = "last_status_poll_at"
        private const val KEY_LAST_INTERACTION_AT = "last_interaction_at"
        private const val KEY_UNLOCKS = "unlock_history"

        /**
         * 补全 scheme、去掉末尾斜杠。
         * 用户经常直接填 `192.168.1.2:8080`，不补 `http://` 的话 OkHttp 会直接抛异常。
         *
         * 具体实现在 core 的 [ServerUrl]，那里有完整的单测覆盖（含 `http://` 这类边界）。
         */
        fun normalizeBaseUrl(input: String): String = ServerUrl.normalize(input, BuildConfig.DEFAULT_SERVER_URL)
    }
}