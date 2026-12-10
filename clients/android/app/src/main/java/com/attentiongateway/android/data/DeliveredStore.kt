package com.attentiongateway.android.data

import android.content.Context
import android.util.Log
import com.attentiongateway.core.notify.DeliveredIdCache

/**
 * 已投递通知 id 的本地缓存，用来识别 server 重发。
 *
 * 存在 SharedPreferences 里（几百个 id，用不着数据库）。容量在 core 的 [DeliveredIdCache] 里控制，
 * 超出就淘汰最旧的——淘汰之后重发会再弹一次，这是可接受的（server 侧也会去重）。
 * SignalService 只会用「缓存命中且系统通知仍活着」的 id suppress 重投；force-stop 已经把通知从
 * 通知栏清掉时，重投必须恢复展示一次，否则 server 认为已确认但用户实际看不到。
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
        if (!prefs.edit().remove(KEY_IDS).commit()) {
            Log.w(TAG, "delivered-id cache clear was not committed")
        }
    }

    private fun loadIds(): List<String> {
        val raw = prefs.getString(KEY_IDS, null).orEmpty()
        return if (raw.isBlank()) emptyList() else raw.split('\n').filter { it.isNotBlank() }
    }

    private fun persistLocked() {
        // 去重缓存是崩溃/force-stop 可靠性的一部分；apply() 的异步落盘在进程突然死亡时可能丢掉最后一次 id。
        // 文件最多几百个 id，调用又在服务后台线程，commit 的开销比重复弹通知小。
        if (!prefs.edit().putString(KEY_IDS, cache.snapshot().joinToString("\n")).commit()) {
            Log.w(TAG, "delivered-id cache update was not committed")
        }
    }

    companion object {
        private const val TAG = "AgwDelivered"
        private const val PREFS_NAME = "agw_delivered"
        private const val KEY_IDS = "ids"
        private const val CAPACITY = 512
    }
}