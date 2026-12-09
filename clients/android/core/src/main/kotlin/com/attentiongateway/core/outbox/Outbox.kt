package com.attentiongateway.core.outbox

import kotlinx.serialization.Serializable
import kotlin.random.Random

/**
 * 失败退避。
 *
 * 断网时最常见的情况是「一整天都在弱网/飞行模式」，所以退避必须封顶，
 * 否则 2^n 会很快涨到一个永远等不到的间隔。
 */
class Backoff(
    private val baseMillis: Long = 2_000L,
    private val maxMillis: Long = 120_000L,
    private val multiplier: Double = 2.0,
    private val jitterRatio: Double = 0.20,
    private val random: Random = Random.Default,
) {
    init {
        require(baseMillis > 0 && maxMillis >= baseMillis) { "退避区间非法" }
        require(jitterRatio in 0.0..0.9) { "jitterRatio 必须在 0.0..0.9" }
    }

    fun delayForFailures(consecutiveFailures: Int): Long {
        if (consecutiveFailures <= 0) return 0L
        val exponent = (consecutiveFailures - 1).coerceAtMost(20)
        val raw = baseMillis * Math.pow(multiplier, exponent.toDouble())
        val capped = raw.coerceAtMost(maxMillis.toDouble())
        val jittered = if (jitterRatio <= 0.0) capped
        else capped * (1.0 + random.nextDouble(-jitterRatio, jitterRatio))
        return jittered.toLong().coerceIn(baseMillis, maxMillis)
    }
}

/** 队列条目的种类。信号和 ack 共用一条队列，因为它们都需要「断网不丢、顺序大致不乱」的保证。 */
@Serializable
enum class OutboxKind { SIGNAL, ACK }

/**
 * 队列中的一条待发送记录。
 *
 * [payload] 直接存已经序列化好的 JSON 字符串：
 * 这样队列本身完全不需要知道业务对象的字段，schema 变了也不用迁移本地队列。
 */
@Serializable
data class OutboxItem(
    val id: String,
    val kind: OutboxKind,
    /** 入队时刻（epoch millis），用于 TTL 和「数据有多旧」的展示 */
    val createdAtMillis: Long,
    val payload: String,
    /** 去重键：同一个 key 只保留一条（主要用于同一条通知的重复 ack） */
    val dedupeKey: String? = null,
    val attempts: Int = 0,
    val lastError: String? = null,
    val lastAttemptAtMillis: Long? = null,
)

/** 可持久化的队列快照（落盘成 JSON）。 */
@Serializable
data class OutboxSnapshot(
    val version: Int = 1,
    val items: List<OutboxItem> = emptyList(),
    /** 下次允许发送的时间；失败后会被推后 */
    val nextAttemptAtMillis: Long = 0L,
    val consecutiveFailures: Int = 0,
)

/** 一次可以发送的批次。 */
data class OutboxBatch(
    val signals: List<OutboxItem>,
    val acks: List<OutboxItem>,
) {
    val isEmpty: Boolean get() = signals.isEmpty() && acks.isEmpty()
    val allIds: List<String> get() = signals.map { it.id } + acks.map { it.id }
    val size: Int get() = signals.size + acks.size
}

/**
 * 本地缓存 + 断网重传队列（纯逻辑，无 IO、无 Android 依赖）。
 *
 * 设计要点：
 * 1. **先落盘再发**：服务每次采样先 [enqueueSignal]，发送成功才删除；进程被杀也不会丢样本。
 * 2. **有上限**：超过 [maxItems] 丢最旧的。宁可少几条历史信号，也不能无限吃用户存储。
 * 3. **有 TTL**：默认 72 小时。太旧的信号对「现在忙不忙」没有意义，还会浪费流量。
 * 4. **退避**：连续失败时整体推迟（[nextAttemptAtMillis]），不是每条各自算，避免请求风暴。
 * 5. **不保证严格顺序**：重传批次可能乱序到达，server 用 observedAt 排序即可（已经这么做了）。
 *
 * 线程模型：非线程安全，调用方加锁（前台服务里用单线程调度）。
 */
class Outbox(
    private val maxItems: Int = DEFAULT_MAX_ITEMS,
    private val ttlMillis: Long = DEFAULT_TTL_MILLIS,
    private val maxBatchSignals: Int = 20,
    private val maxBatchAcks: Int = 20,
    private val maxBatchBytes: Int = 256 * 1024,
    private val backoff: Backoff = Backoff(),
    snapshot: OutboxSnapshot = OutboxSnapshot(),
    private val idGenerator: () -> String = { java.util.UUID.randomUUID().toString() },
) {
    private val items = ArrayDeque<OutboxItem>(snapshot.items)
    private var nextAttemptAtMillis: Long = snapshot.nextAttemptAtMillis
    private var consecutiveFailures: Int = snapshot.consecutiveFailures

    init {
        require(maxItems > 0) { "maxItems 必须为正" }
        require(ttlMillis > 0) { "ttlMillis 必须为正" }
    }

    fun size(): Int = items.size

    fun pendingSignalCount(): Int = items.count { it.kind == OutboxKind.SIGNAL }

    fun pendingAckCount(): Int = items.count { it.kind == OutboxKind.ACK }

    fun nextAttemptAtMillis(): Long = nextAttemptAtMillis

    fun consecutiveFailures(): Int = consecutiveFailures

    /** 当前所有条目（按入队顺序），UI 展示用。 */
    fun items(): List<OutboxItem> = items.toList()

    fun enqueueSignal(signalJson: String, nowMillis: Long): OutboxItem =
        enqueue(kind = OutboxKind.SIGNAL, payload = signalJson, dedupeKey = null, nowMillis = nowMillis)

    /**
     * 入队一条 ack。[dedupeKey] 建议用 `ack:<notificationId>:<action>`：
     * 同一条通知的同一种动作重复入队会被合并，避免用户收到两次「已读」。
     */
    fun enqueueAck(ackJson: String, dedupeKey: String, nowMillis: Long): OutboxItem =
        enqueue(kind = OutboxKind.ACK, payload = ackJson, dedupeKey = dedupeKey, nowMillis = nowMillis)

    private fun enqueue(
        kind: OutboxKind,
        payload: String,
        dedupeKey: String?,
        nowMillis: Long,
    ): OutboxItem {
        if (dedupeKey != null) {
            val existing = items.firstOrNull { it.dedupeKey == dedupeKey }
            if (existing != null) {
                // 已经在队列里了，直接复用；同时把重试状态清掉，因为它还没发出去
                return existing
            }
        }
        val item = OutboxItem(
            id = idGenerator(),
            kind = kind,
            createdAtMillis = nowMillis,
            payload = payload,
            dedupeKey = dedupeKey,
        )
        items.addLast(item)
        evictOverflow()
        return item
    }

    /**
     * 取出本轮要发送的批次。
     *
     * 返回 null 的几种情况：队列空、还在退避窗口内、所有条目都过期被清掉了。
     * 信号按 FIFO、ack 按 FIFO 分别取，各自受条数和字节数上限约束。
     */
    fun readyBatch(nowMillis: Long): OutboxBatch? {
        purgeExpired(nowMillis)
        if (items.isEmpty()) return null
        if (nowMillis < nextAttemptAtMillis) return null

        val signals = ArrayList<OutboxItem>(maxBatchSignals)
        val acks = ArrayList<OutboxItem>(maxBatchAcks)
        var bytes = 0

        for (item in items) {
            if (item.kind == OutboxKind.SIGNAL) {
                if (signals.size >= maxBatchSignals) continue
                val nextBytes = bytes + item.payload.length
                if (signals.isNotEmpty() && nextBytes > maxBatchBytes) continue
                signals += item
                bytes = nextBytes
            } else {
                if (acks.size >= maxBatchAcks) continue
                acks += item
            }
        }
        if (signals.isEmpty() && acks.isEmpty()) return null
        return OutboxBatch(signals, acks)
    }

    /**
     * 外部恢复事件（例如系统报告网络重新可用）要求立刻重试。
     *
     * 这只提前下一次发送时间，不清 [consecutiveFailures]：如果 server 仍然不可达，
     * 失败会沿原来的退避序列继续增长；如果恢复事件是真的，下一批成功自然会把计数清零。
     */
    fun retryNow(nowMillis: Long) {
        if (items.isNotEmpty()) nextAttemptAtMillis = nowMillis
    }

    /** 发送成功：删除条目并清零失败计数。 */
    fun onSuccess(sentIds: Collection<String>, nowMillis: Long) {
        if (sentIds.isEmpty()) return
        val idSet = sentIds.toSet()
        items.removeAll { idSet.contains(it.id) }
        consecutiveFailures = 0
        nextAttemptAtMillis = nowMillis
    }

    /** 发送失败：保留条目、累计次数、整体退避。 */
    fun onFailure(failedIds: Collection<String>, error: String?, nowMillis: Long) {
        if (failedIds.isEmpty()) return
        val idSet = failedIds.toSet()
        consecutiveFailures += 1
        val retryAt = nowMillis + backoff.delayForFailures(consecutiveFailures)
        nextAttemptAtMillis = retryAt
        for (i in items.indices) {
            val item = items[i]
            if (!idSet.contains(item.id)) continue
            items[i] = item.copy(
                attempts = item.attempts + 1,
                lastError = error?.take(MAX_ERROR_LENGTH),
                lastAttemptAtMillis = nowMillis,
            )
        }
    }

    /** 丢弃超过 TTL 的条目，返回丢弃数量。 */
    fun purgeExpired(nowMillis: Long): Int {
        val cutoff = nowMillis - ttlMillis
        val before = items.size
        items.removeAll { it.createdAtMillis < cutoff }
        return before - items.size
    }

    /** 导出快照落盘。 */
    fun snapshot(): OutboxSnapshot = OutboxSnapshot(
        items = items.toList(),
        nextAttemptAtMillis = nextAttemptAtMillis,
        consecutiveFailures = consecutiveFailures,
    )

    /** 清空（用户在设置页「清除缓存」时用）。 */
    fun clear() {
        items.clear()
        consecutiveFailures = 0
        nextAttemptAtMillis = 0L
    }

    private fun evictOverflow() {
        while (items.size > maxItems) items.removeFirst()
    }

    companion object {
        const val DEFAULT_MAX_ITEMS = 1000
        const val DEFAULT_TTL_MILLIS = 72L * 60L * 60L * 1000L
        private const val MAX_ERROR_LENGTH = 200
    }
}