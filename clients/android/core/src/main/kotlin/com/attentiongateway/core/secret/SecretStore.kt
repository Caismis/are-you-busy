package com.attentiongateway.core.secret

/**
 * 加密存储的抽象后端。
 *
 * 为什么抽一层：真正的实现是 EncryptedSharedPreferences（依赖 Android Keystore），
 * 在 JVM 单测里跑不了；而降级逻辑（读失败怎么办、旧明文怎么迁移）恰恰是最容易写错、
 * 也最需要测试的部分。把后端抽象成接口后，就能用假实现把每条失败路径都走一遍。
 */
interface SecretBackend {
    /**
     * 读一个密钥值。返回 null 表示「没有值」。
     *
     * **可以抛异常**：加密库在密钥丢失、数据被篡改、Keystore 被重置时都会抛。
     * 调用方必须把异常当作「读不出来」，而不是崩掉整个应用。
     */
    fun read(key: String): String?

    /** 写一个值。可以抛异常（例如 Keystore 不可用）。 */
    fun write(key: String, value: String)

    /** 删除一个值。可以抛异常。 */
    fun clear(key: String)
}

/** 一次读取的结局，用于决定后续动作。 */
sealed class SecretRead {
    /** 读到了非空值 */
    data class Found(val value: String) : SecretRead()

    /** 键不存在（首次使用，或已被清掉） */
    object Absent : SecretRead()

    /** 读取过程抛了异常：加密数据损坏 / 密钥丢失 / Keystore 被重置 */
    data class Broken(val reason: String) : SecretRead()
}

/**
 * 敏感值（当前只有 bearer token）的存取，带**优雅降级**。
 *
 * 设计目标（对应任务里那句「不能崩」）：
 * 1. 任何加密异常都吞掉，返回「没有 token」，让用户重新填——绝不把异常抛给 UI 或服务；
 * 2. 读失败时**主动清掉**损坏的值，否则每次启动都会再失败一次，永远恢复不了；
 * 3. 支持一次性迁移旧版本的明文值：迁移成功立刻删掉明文，避免加密形同虚设；
 * 4. 写入失败不静默：返回 false，UI 可以提示「保存失败」，而不是假装存上了。
 *
 * 线程安全：内部加锁，因为服务线程和 UI 线程都会读写。
 */
class SecretStore(
    private val backend: SecretBackend,
    /** 旧版本的明文存储；仅用于一次性迁移，迁移后会被清空。 */
    private val legacyBackend: SecretBackend? = null,
) {
    private val lock = Any()

    /** 上次读取是否发生过损坏（UI 可据此提示「token 已失效，请重新填写」）。 */
    @Volatile
    var lastReadWasBroken: Boolean = false
        private set

    /**
     * 读 token。读不到、读坏了都返回空串。
     *
     * @param allowLegacyMigration 允许在加密存储为空时去旧明文里找一次（迁移用）。
     *        默认 true；一旦迁移完成，旧值会被删掉，后续调用不会再命中。
     */
    fun readToken(allowLegacyMigration: Boolean = true): String = synchronized(lock) {
        when (val result = safeRead(backend, KEY_TOKEN)) {
            is SecretRead.Found -> {
                // Found 证明加密后端这次确实可读；只有 Absent 不能复位，
                // 因为损坏值被清掉后的空读并不代表用户已经知情或重写。
                lastReadWasBroken = false
                result.value
            }

            SecretRead.Absent -> {
                if (!allowLegacyMigration) return@synchronized ""
                migrateLegacyLocked()
            }

            is SecretRead.Broken -> {
                // 关键：清掉坏数据，否则下次启动还是坏，用户永远好不了
                lastReadWasBroken = true
                safeClear(backend, KEY_TOKEN)
                ""
            }
        }
    }

    /** 写 token。返回 false 表示没存上（调用方应提示用户）。空串等同于清除。 */
    fun writeToken(value: String): Boolean = synchronized(lock) {
        val trimmed = value.trim()
        if (trimmed.isEmpty()) {
            safeClear(backend, KEY_TOKEN)
            lastReadWasBroken = false
            return@synchronized true
        }
        val ok = safeWrite(backend, KEY_TOKEN, trimmed)
        if (ok) {
            lastReadWasBroken = false
            // 写入成功后旧明文就没必要留着了
            legacyBackend?.let { safeClear(it, KEY_TOKEN) }
        }
        ok
    }

    /** 清空 token（用户主动清除，或损坏后重置）。 */
    fun clearToken() = synchronized(lock) {
        safeClear(backend, KEY_TOKEN)
        legacyBackend?.let { safeClear(it, KEY_TOKEN) }
        lastReadWasBroken = false
        Unit
    }

    /** 旧明文 → 加密存储的一次性迁移。 */
    private fun migrateLegacyLocked(): String {
        val legacy = legacyBackend ?: return ""
        val old = when (val result = safeRead(legacy, KEY_TOKEN)) {
            is SecretRead.Found -> result.value
            SecretRead.Absent -> {
                // 没有值（或残留了空串）也要清一次：空串同样是残留，
                // 留着会让每次启动都白读一遍旧存储。
                safeClear(legacy, KEY_TOKEN)
                return ""
            }
            is SecretRead.Broken -> {
                // 旧明文读坏了也照样清掉，避免残留
                safeClear(legacy, KEY_TOKEN)
                return ""
            }
        }
        if (old.isBlank()) {
            safeClear(legacy, KEY_TOKEN)
            return ""
        }
        val migrated = safeWrite(backend, KEY_TOKEN, old)
        // 只有确实写进加密存储才删明文；写失败就保留明文，用户至少这次还能用，
        // 下次启动会再试一次迁移——宁可多试，不能把用户的 token 弄丢。
        if (migrated) safeClear(legacy, KEY_TOKEN)
        return old
    }

    private fun safeRead(target: SecretBackend, key: String): SecretRead = try {
        val value = target.read(key)
        if (value.isNullOrEmpty()) SecretRead.Absent else SecretRead.Found(value)
    } catch (e: Exception) {
        SecretRead.Broken(e.message ?: e.javaClass.simpleName)
    }

    private fun safeWrite(target: SecretBackend, key: String, value: String): Boolean = try {
        target.write(key, value)
        true
    } catch (e: Exception) {
        false
    }

    private fun safeClear(target: SecretBackend, key: String) {
        try {
            target.clear(key)
        } catch (e: Exception) {
            // 清不掉也不能崩：下次读取还会走 Broken 分支再清一次
        }
    }

    companion object {
        const val KEY_TOKEN = "token"
    }
}
