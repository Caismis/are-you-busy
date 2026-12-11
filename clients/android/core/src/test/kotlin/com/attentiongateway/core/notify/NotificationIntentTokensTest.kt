package com.attentiongateway.core.notify

import kotlin.test.Test
import kotlin.test.assertFalse
import kotlin.test.assertNotNull
import kotlin.test.assertTrue

class NotificationIntentTokensTest {
    @Test
    fun `同一个 secret 和通知 id 的 token 可验证`() {
        val token = NotificationIntentTokens.tokenFor("server-token", "notification-1")
        assertNotNull(token)
        assertTrue(NotificationIntentTokens.matches("server-token", "notification-1", token))
    }

    @Test
    fun `其他通知 id 或错误 secret 不能复用 token`() {
        val token = NotificationIntentTokens.tokenFor("server-token", "notification-1")
        assertFalse(NotificationIntentTokens.matches("server-token", "notification-2", token))
        assertFalse(NotificationIntentTokens.matches("wrong-token", "notification-1", token))
    }

    @Test
    fun `空 secret 或空 token 永远不可信`() {
        assertFalse(NotificationIntentTokens.matches("", "notification-1", "00"))
        assertFalse(NotificationIntentTokens.matches("server-token", "notification-1", null))
        assertFalse(NotificationIntentTokens.matches("server-token", "notification-1", ""))
    }
}
