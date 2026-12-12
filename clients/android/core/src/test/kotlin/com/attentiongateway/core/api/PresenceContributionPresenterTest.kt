package com.attentiongateway.core.api

import org.junit.Assert.assertEquals
import org.junit.Test

class PresenceContributionPresenterTest {

    @Test
    fun `waiting unsupported and missing states are distinct`() {
        assertEquals(ContributionDisplayState.WAITING, PresenceContributionPresenter.present(null, null, null).state)
        assertEquals(ContributionDisplayState.UNSUPPORTED, PresenceContributionPresenter.present(false, null, null).state)
        assertEquals(ContributionDisplayState.MISSING, PresenceContributionPresenter.present(true, null, null).state)
    }

    @Test
    fun `positive weight participates and is rounded like the UI`() {
        val display = PresenceContributionPresenter.present(true, 0.734, "supporting_signal")

        assertEquals(ContributionDisplayState.PARTICIPATING, display.state)
        assertEquals(73, display.weightPercent)
        assertEquals("supporting_signal", display.contributionReason)
    }

    @Test
    fun `participation is strict positive weight rather than a local freshness threshold`() {
        assertEquals(
            ContributionDisplayState.PARTICIPATING,
            PresenceContributionPresenter.present(true, 0.0001, "supporting_signal").state,
        )
        assertEquals(
            ContributionDisplayState.NOT_PARTICIPATING,
            PresenceContributionPresenter.present(true, -0.0001, "invalid_signal").state,
        )
    }

    @Test
    fun `zero weight is explicit non participation and preserves the exclusion reason`() {
        val display = PresenceContributionPresenter.present(true, 0.0, "stale_signal")

        assertEquals(ContributionDisplayState.NOT_PARTICIPATING, display.state)
        assertEquals(0, display.weightPercent)
        assertEquals("stale_signal", display.contributionReason)
    }
}
