package com.attentiongateway.android.data

import android.content.Context
import com.attentiongateway.core.notify.DeliveredIdCache

/**
 * 已投递通知 id 的本地缓存，用来挡住 server 重发导致的重复弹窗。
 *
 * 存在 SharedPreferences 里（几百个 id，用不着数据库）。容量在 core 的 [DeliveredIdCache] 里控制，
 * 超出就淘汰最旧的——淘汰之后重发会再弹一次，这是可接受的（server 侧也会去重）。
 */
class DeliveredStore(context: Context) {

    private val prefs = context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
    private val lock = Any()
    private val cache = DeliveredIdCache(CAPACITY).also { it.restore(loadIds()) }

    fun contains(id: String): Boolean = synchronized(lock) { cache.contains(id) }

    fun markDelivered(id: String) = synchronized(lock) {
        cache.markDelivered(id)
        persistLocked()
    }

    fun size(): Int = synchronized(lock) { cache.size() }

    /** 当前已投递 id 集合（快照），投递计划用它做幂等。 */
    fun snapshot(): Set<String> = synchronized(lock) { cache.snapshot() }

    fun clear() = synchronized(lock) {
        cache.restore(emptyList())
        prefs.edit().remove(KEY_IDS).apply()
    }

    private fun loadIds(): List<String> {
        val raw = prefs.getString(KEY_IDS, null).orEmpty()
        return if (raw.isBlank()) emptyList() else raw.split('\n').filter { it.isNotBlank() }
    }

    private fun persistLocked() {
        prefs.edit().putString(KEY_IDS, cache.snapshot().joinToString("\n")).apply()
    }

    companion object {
        private const val PREFS_NAME = "agw_delivered"
        private const val KEY_IDS = "ids"
        private const val CAPACITY = 512
    }
}