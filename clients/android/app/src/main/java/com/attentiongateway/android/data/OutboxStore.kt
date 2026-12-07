package com.attentiongateway.android.data

import android.content.Context
import android.util.Log
import com.attentiongateway.core.json.AgwJson
import com.attentiongateway.core.outbox.Outbox
import com.attentiongateway.core.outbox.OutboxSnapshot
import java.io.File

/**
 * 重传队列的持久化。
 *
 * 落盘策略：每次访问后把快照序列化，和上次写入的内容比对，**只有变了才写**（每 20 秒一次心跳
 * 不会把闪存写坏）。写入用「临时文件 + rename」，进程在写盘的瞬间被杀也不会留下半个 JSON。
 *
 * 注意：这里不做任何网络动作，队列只是数据；发不发、什么时候发由 SignalService 决定。
 */
class OutboxStore(context: Context) {

    private val file = File(context.filesDir, OUTBOX_FILE)
    private val lock = Any()
    private var lastPersistedJson: String? = null
    private val outbox: Outbox = load()

    /** 在锁内访问队列，返回后自动落盘（有变化时）。 */
    fun <T> use(block: (Outbox) -> T): T = synchronized(lock) {
        try {
            block(outbox)
        } finally {
            persistIfChangedLocked()
        }
    }

    fun size(): Int = synchronized(lock) { outbox.size() }

    fun pendingSignals(): Int = synchronized(lock) { outbox.pendingSignalCount() }

    fun pendingAcks(): Int = synchronized(lock) { outbox.pendingAckCount() }

    fun clear() = use { it.clear() }

    private fun load(): Outbox {
        if (!file.exists()) return Outbox()
        return try {
            val text = file.readText()
            val snapshot = AgwJson.decodeFromString(OutboxSnapshot.serializer(), text)
            lastPersistedJson = text
            Outbox(snapshot = snapshot)
        } catch (e: Exception) {
            // 坏文件不能拖垮服务：备份一份，然后从空队列开始
            Log.w(TAG, "队列文件损坏，已备份并重建", e)
            runCatching { file.renameTo(File(file.parentFile, "$OUTBOX_FILE.corrupt")) }
            Outbox()
        }
    }

    private fun persistIfChangedLocked() {
        val json = AgwJson.encodeToString(OutboxSnapshot.serializer(), outbox.snapshot())
        if (json == lastPersistedJson) return
        try {
            val tmp = File(file.parentFile, "$OUTBOX_FILE.tmp")
            tmp.writeText(json)
            if (!tmp.renameTo(file)) {
                // rename 失败（少见，例如目标被占用）就退回直接覆盖
                file.writeText(json)
                tmp.delete()
            }
            lastPersistedJson = json
        } catch (e: Exception) {
            Log.e(TAG, "队列落盘失败", e)
        }
    }

    companion object {
        private const val TAG = "AgwOutbox"
        private const val OUTBOX_FILE = "outbox.json"
    }
}