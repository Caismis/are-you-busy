package com.attentiongateway.core.notify

import java.security.MessageDigest
import javax.crypto.Mac
import javax.crypto.spec.SecretKeySpec

/**
 * 通知点击 intent 的本地鉴权 token。
 *
 * MainActivity 必须是 exported launcher，任何应用都能伪造 notification id extra。
 * 因此「点开通知」不能只信 id：token 由本机随机秘密派生、做用途隔离并按通知 id
 * 计算；其他应用不知道这个秘密，无法为一个尚未展示的 id 预先伪造 read。该秘密独立于
 * gateway bearer token，所以轮换 server token 不会让旧通知点击失效。
 */
object NotificationIntentTokens {
    private const val KEY_PURPOSE = "attention-gateway/android/notification-intent-v1"
    private const val HMAC = "HmacSHA256"

    fun tokenFor(secret: String, notificationId: String): String? {
        if (secret.isBlank() || notificationId.isBlank()) return null
        val scopedKey = hmac(secret.toByteArray(Charsets.UTF_8), KEY_PURPOSE)
        return hex(hmac(scopedKey, notificationId))
    }

    fun matches(secret: String, notificationId: String, presentedToken: String?): Boolean {
        if (presentedToken.isNullOrBlank()) return false
        val expected = tokenFor(secret, notificationId) ?: return false
        return MessageDigest.isEqual(
            expected.toByteArray(Charsets.UTF_8),
            presentedToken.toByteArray(Charsets.UTF_8),
        )
    }

    private fun hmac(key: ByteArray, message: String): ByteArray {
        val mac = Mac.getInstance(HMAC)
        mac.init(SecretKeySpec(key, HMAC))
        return mac.doFinal(message.toByteArray(Charsets.UTF_8))
    }

    private fun hex(bytes: ByteArray): String = bytes.joinToString("") { byte ->
        (byte.toInt() and 0xff).toString(16).padStart(2, '0')
    }
}
