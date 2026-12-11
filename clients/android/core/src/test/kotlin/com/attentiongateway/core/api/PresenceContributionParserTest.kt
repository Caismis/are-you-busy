package com.attentiongateway.core.api

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class PresenceContributionParserTest {

    @Test
    fun `parses this device contribution and ignores unrelated additive fields`() {
        val parsed = PresenceContributionParser.parseForDevice(
            """
            {
              "state":"working",
              "serverTime":"2026-12-11T12:00:00Z",
              "futureField":{"nested":true},
              "deviceContributions":[
                {"deviceId":"win-1","observedAt":"2026-12-11T11:59:00Z","weight":1,"inferredState":"working","contributionReason":"primary_state"},
                {"deviceId":"android-1","observedAt":"2026-12-11T11:58:00Z","weight":0.73,"inferredState":"idle","contributionReason":"supporting_signal"}
              ]
            }
            """.trimIndent(),
            "android-1",
        )

        assertTrue(parsed.supported)
        assertEquals("android-1", parsed.contribution?.deviceId)
        assertEquals(0.73, parsed.contribution?.weight ?: 0.0, 0.0001)
        assertEquals("idle", parsed.contribution?.inferredState)
        assertEquals("supporting_signal", parsed.contribution?.contributionReason)
    }

    @Test
    fun `old server without deviceContributions is unsupported rather than an error`() {
        val parsed = PresenceContributionParser.parseForDevice(
            """{"state":"working","serverTime":"2026-12-11T12:00:00Z"}""",
            "android-1",
        )

        assertFalse(parsed.supported)
        assertNull(parsed.contribution)
    }

    @Test
    fun `new server empty contribution list is supported with no contribution`() {
        val parsed = PresenceContributionParser.parseForDevice(
            """{"state":"idle","deviceContributions":[]}""",
            "android-1",
        )

        assertTrue(parsed.supported)
        assertNull(parsed.contribution)
    }

    @Test
    fun `zero weight contribution preserves exclusion reason`() {
        val parsed = PresenceContributionParser.parseForDevice(
            """
            {"deviceContributions":[{"deviceId":"android-1","observedAt":"2026-12-11T11:00:00Z","weight":0,"contributionReason":"stale_signal"}]}
            """.trimIndent(),
            "android-1",
        )

        assertTrue(parsed.supported)
        assertEquals(0.0, parsed.contribution?.weight ?: -1.0, 0.0001)
        assertNull(parsed.contribution?.inferredState)
        assertEquals("stale_signal", parsed.contribution?.contributionReason)
    }

    @Test
    fun `future contribution enums stay raw strings instead of crashing old clients`() {
        val parsed = PresenceContributionParser.parseForDevice(
            """
            {"deviceContributions":[{"deviceId":"android-1","observedAt":"2026-12-11T11:59:00Z","weight":0.5,"inferredState":"future_state","contributionReason":"future_reason_v2"}]}
            """.trimIndent(),
            "android-1",
        )

        assertTrue(parsed.supported)
        assertEquals("future_state", parsed.contribution?.inferredState)
        assertEquals("future_reason_v2", parsed.contribution?.contributionReason)
    }

    @Test(expected = AgwContractException::class)
    fun `malformed status response is a contract error`() {
        PresenceContributionParser.parseForDevice("""{"deviceContributions":[broken""", "android-1")
    }
}
