package com.attentiongateway.android.data

import android.content.Context
import android.util.Log
import com.attentiongateway.core.model.AckAction
import com.attentiongateway.core.notify.DeliveredIdCache

/**
 * 已投递通知 id 与用户终态动作的本地缓存，用来识别 server 重发。
 *
 * 存在 SharedPreferences 里（几百个 id，用不着数据库）。容量在 core 的 [DeliveredIdCache] 里控制，
 * 超出就淘汰最旧的——淘汰之后重发会再弹一次，这是可接受的（server 侧也会去重）。
 * `read`/`dismissed` 是比「展示过」更强的用户意图证据：它不参与 512 容量淘汰；无论通知栏是否活着、
 * ACK 是否已经送达，都不能因为租约重投再把同一条通知弹给用户。用户动作只能由真实点击/划动产生，
 * 增长天然受用户操作频率限制，因此用持久化换取「绝不重弹已处理通知」。
 */
class DeliveredStore(context: Context) {

    private val prefs = context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
    private val lock = Any()
    private val cache = DeliveredIdCache(CAPACITY)
    private val userActions = mutableMapOf<String, String>()

    init {
        cache.restore(loadIds())
        userActions.putAll(loadUserActions())
    }

    fun contains(id: String): Boolean = synchronized(lock) { cache.contains(id) }

    fun markDelivered(id: String) = synchronized(lock) {
        cache.markDelivered(id)
        persistLocked()
    }

    /** 记录用户已经明确处理过这条通知；即使 ACK 丢失，也不能把同一 id 再弹出来。 */
    fun markUserHandled(id: String, action: AckAction) = synchronized(lock) {
        if (id.isBlank() || (action != AckAction.READ && action != AckAction.DISMISSED)) return@synchronized
        // 用户动作本身证明这条通知确实展示过；同时确保 delivered cache 里有它。
        cache.markDelivered(id)
        userActions[id] = action.wire
        persistLocked()
    }

    fun size(): Int = synchronized(lock) { cache.size() }

    /** 当前已投递 id 集合（快照），投递计划用它做幂等。 */
    fun snapshot(): Set<String> = synchronized(lock) { cache.snapshot() }

    /** 用户终态动作快照；server 重投时既要 suppress，也要用同一个动作补 ACK 修正 server 状态。 */
    fun userActionSnapshot(): Map<String, AckAction> = synchronized(lock) {
        userActions.mapNotNull { (id, wire) ->
            when (wire) {
                AckAction.READ.wire -> id to AckAction.READ
                AckAction.DISMISSED.wire -> id to AckAction.DISMISSED
                else -> null
            }
        }.toMap()
    }

    fun clear() = synchronized(lock) {
        cache.restore(emptyList())
        userActions.clear()
        if (!prefs.edit().remove(KEY_IDS).remove(KEY_USER_ACTIONS).commit()) {
            Log.w(TAG, "delivered-id cache clear was not committed")
        }
    }

    private fun loadIds(): List<String> {
        val raw = prefs.getString(KEY_IDS, null).orEmpty()
        return if (raw.isBlank()) emptyList() else raw.split('\n').filter { it.isNotBlank() }
    }

    private fun loadUserActions(): Map<String, String> {
        val raw = prefs.getString(KEY_USER_ACTIONS, null).orEmpty()
        if (raw.isBlank()) return emptyMap()
        val out = mutableMapOf<String, String>()
        for (line in raw.split('\n')) {
            val separator = line.indexOf('\t')
            if (separator <= 0 || separator == line.lastIndex) continue
            val action = line.substring(separator + 1)
            if (action == AckAction.READ.wire || action == AckAction.DISMISSED.wire) {
                out[line.substring(0, separator)] = action
            }
        }
        return out
    }

    private fun persistLocked() {
        // 去重/用户动作缓存是崩溃、force-stop 与断网可靠性的一部分；apply() 的异步落盘在进程突然死亡时可能丢掉最后一次事实。
        // delivered id 最多几百条；用户动作只由真实点击/划动产生、频率很低。即使偶尔在 UI 线程调用，
        // commit 的开销也比把已处理通知再弹一遍小。
        val actionLines = userActions.map { (id, action) -> "$id\t$action" }
        if (!prefs.edit()
                .putString(KEY_IDS, cache.snapshot().joinToString("\n"))
                .putString(KEY_USER_ACTIONS, actionLines.joinToString("\n"))
                .commit()
        ) {
            Log.w(TAG, "delivered-id cache update was not committed")
        }
    }

    companion object {
        private const val TAG = "AgwDelivered"
        private const val PREFS_NAME = "agw_delivered"
        private const val KEY_IDS = "ids"
        private const val KEY_USER_ACTIONS = "user_actions"
        private const val CAPACITY = 512
    }
}
