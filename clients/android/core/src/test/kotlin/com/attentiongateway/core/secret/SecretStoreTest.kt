package com.attentiongateway.core.secret

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** 假后端：可以模拟「值存在」「值不存在」「读抛异常」「写抛异常」。 */
private class FakeBackend(
    val map: MutableMap<String, String> = mutableMapOf(),
    var failRead: Boolean = false,
    var failWrite: Boolean = false,
    var failClear: Boolean = false,
) : SecretBackend {
    var readCount = 0
    var clearCount = 0

    override fun read(key: String): String? {
        readCount++
        if (failRead) throw IllegalStateException("keystore unavailable")
        return map[key]
    }

    override fun write(key: String, value: String) {
        if (failWrite) throw IllegalStateException("keystore unavailable")
        map[key] = value
    }

    override fun clear(key: String) {
        clearCount++
        if (failClear) throw IllegalStateException("keystore unavailable")
        map.remove(key)
    }
}

class SecretStoreTest {

    @Test
    fun `写入后能读回`() {
        val backend = FakeBackend()
        val store = SecretStore(backend)

        assertTrue(store.writeToken("secret-123"))
        assertEquals("secret-123", store.readToken())
        assertEquals("secret-123", backend.map[SecretStore.KEY_TOKEN])
    }

    @Test
    fun `写入时去掉首尾空白`() {
        val store = SecretStore(FakeBackend())
        store.writeToken("  token-abc  ")
        assertEquals("token-abc", store.readToken())
    }

    @Test
    fun `没有值时返回空串而不是崩`() {
        val store = SecretStore(FakeBackend())
        assertEquals("", store.readToken())
        assertFalse(store.lastReadWasBroken)
    }

    @Test
    fun `空值写入等同于清除`() {
        val backend = FakeBackend(mutableMapOf(SecretStore.KEY_TOKEN to "old"))
        val store = SecretStore(backend)

        assertTrue(store.writeToken("   "))
        assertEquals("", store.readToken())
        assertNull(backend.map[SecretStore.KEY_TOKEN])
    }

    @Test
    fun `读取抛异常时返回空串并清掉坏数据`() {
        val backend = FakeBackend(mutableMapOf(SecretStore.KEY_TOKEN to "corrupted"), failRead = true)
        val store = SecretStore(backend)

        assertEquals("", store.readToken())
        assertTrue("应该标记为损坏，UI 才能提示用户重填", store.lastReadWasBroken)
        assertEquals("必须清掉坏值，否则每次启动都会再失败一次", 1, backend.clearCount)
    }

    @Test
    fun `清除本身抛异常也不崩`() {
        val backend = FakeBackend(mutableMapOf(SecretStore.KEY_TOKEN to "x"), failRead = true, failClear = true)
        val store = SecretStore(backend)

        assertEquals("", store.readToken())
        assertTrue(store.lastReadWasBroken)
    }

    @Test
    fun `写入失败返回 false 而不是假装成功`() {
        val backend = FakeBackend(failWrite = true)
        val store = SecretStore(backend)

        assertFalse(store.writeToken("secret"))
        assertEquals("", store.readToken())
    }

    @Test
    fun `清除后读不到`() {
        val store = SecretStore(FakeBackend())
        store.writeToken("secret")
        store.clearToken()

        assertEquals("", store.readToken())
        assertFalse(store.lastReadWasBroken)
    }

    // ---------- 旧明文迁移 ----------

    @Test
    fun `加密存储为空时迁移旧明文`() {
        val encrypted = FakeBackend()
        val legacy = FakeBackend(mutableMapOf(SecretStore.KEY_TOKEN to "old-plaintext"))
        val store = SecretStore(encrypted, legacy)

        assertEquals("old-plaintext", store.readToken())
        assertEquals("应写进加密存储", "old-plaintext", encrypted.map[SecretStore.KEY_TOKEN])
        assertNull("迁移后必须删掉明文，否则加密形同虚设", legacy.map[SecretStore.KEY_TOKEN])
    }

    @Test
    fun `加密存储已有值时忽略旧明文`() {
        val encrypted = FakeBackend(mutableMapOf(SecretStore.KEY_TOKEN to "new-encrypted"))
        val legacy = FakeBackend(mutableMapOf(SecretStore.KEY_TOKEN to "stale-plaintext"))
        val store = SecretStore(encrypted, legacy)

        assertEquals("new-encrypted", store.readToken())
        assertEquals("stale-plaintext", legacy.map[SecretStore.KEY_TOKEN])
    }

    @Test
    fun `迁移写入失败时保留明文，不丢用户 token`() {
        val encrypted = FakeBackend(failWrite = true)
        val legacy = FakeBackend(mutableMapOf(SecretStore.KEY_TOKEN to "old-plaintext"))
        val store = SecretStore(encrypted, legacy)

        assertEquals("old-plaintext", store.readToken())
        assertEquals("写失败不能删明文", "old-plaintext", legacy.map[SecretStore.KEY_TOKEN])
    }

    @Test
    fun `旧明文为空时直接清掉`() {
        val legacy = FakeBackend(mutableMapOf(SecretStore.KEY_TOKEN to ""))
        val store = SecretStore(FakeBackend(), legacy)

        assertEquals("", store.readToken())
        assertNull(legacy.map[SecretStore.KEY_TOKEN])
    }

    @Test
    fun `禁止迁移时不去碰旧明文`() {
        val legacy = FakeBackend(mutableMapOf(SecretStore.KEY_TOKEN to "old-plaintext"))
        val store = SecretStore(FakeBackend(), legacy)

        assertEquals("", store.readToken(allowLegacyMigration = false))
        assertEquals("old-plaintext", legacy.map[SecretStore.KEY_TOKEN])
    }

    @Test
    fun `迁移成功后再次写入会清掉遗留明文`() {
        val encrypted = FakeBackend()
        val legacy = FakeBackend(mutableMapOf(SecretStore.KEY_TOKEN to "old"))
        val store = SecretStore(encrypted, legacy)

        store.writeToken("brand-new")
        assertEquals("brand-new", store.readToken())
        assertNull(legacy.map[SecretStore.KEY_TOKEN])
    }

    @Test
    fun `没有旧后端时一切照常`() {
        val store = SecretStore(FakeBackend())
        assertTrue(store.writeToken("only"))
        assertEquals("only", store.readToken())
    }

    @Test
    fun `损坏标记不会因为清理后的空读被吞掉`() {
        val backend = FakeBackend(failRead = true)
        val store = SecretStore(backend)

        assertEquals("", store.readToken())
        assertTrue(store.lastReadWasBroken)

        backend.failRead = false
        assertEquals("坏值已经在第一次读取时清掉，第二次读到的是空", "", store.readToken())
        assertTrue("UI 还没机会提示前，空读不能把损坏标记复位", store.lastReadWasBroken)
    }

    @Test
    fun `损坏标记在用户成功重写后复位`() {
        val backend = FakeBackend(failRead = true)
        val store = SecretStore(backend)
        store.readToken()
        assertTrue(store.lastReadWasBroken)

        backend.failRead = false
        store.writeToken("recovered")
        assertEquals("recovered", store.readToken())
        assertFalse(store.lastReadWasBroken)
    }
}