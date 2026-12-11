package com.attentiongateway.core.api

import kotlin.math.roundToInt

enum class ContributionDisplayState {
    WAITING,
    UNSUPPORTED,
    MISSING,
    PARTICIPATING,
    NOT_PARTICIPATING,
}

data class ContributionDisplay(
    val state: ContributionDisplayState,
    val weightPercent: Int? = null,
    val contributionReason: String? = null,
)

object PresenceContributionPresenter {
    fun present(supported: Boolean?, weight: Double?, contributionReason: String?): ContributionDisplay = when {
        supported == null -> ContributionDisplay(ContributionDisplayState.WAITING)
        !supported -> ContributionDisplay(ContributionDisplayState.UNSUPPORTED)
        weight == null -> ContributionDisplay(ContributionDisplayState.MISSING)
        else -> {
            val percent = (weight * 100).roundToInt().coerceIn(0, 100)
            ContributionDisplay(
                state = if (weight <= 0.0) ContributionDisplayState.NOT_PARTICIPATING else ContributionDisplayState.PARTICIPATING,
                weightPercent = percent,
                contributionReason = contributionReason,
            )
        }
    }
}
