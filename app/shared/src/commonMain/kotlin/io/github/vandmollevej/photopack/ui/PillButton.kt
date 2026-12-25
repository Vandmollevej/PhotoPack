package io.github.vandmollevej.photopack.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import io.github.vandmollevej.photopack.theme.PhotoPackColors
import androidx.compose.foundation.layout.Box
import org.jetbrains.compose.resources.StringResource
import org.jetbrains.compose.resources.stringResource

// UNSPECIFIED: no look has been given for buttons yet (see docs/DESIGN.md). This is the pill of the footer buttons.
private val PillHeight = 44.dp

/** The same pill as the footer buttons: blue with cream text. The caller sets its width. */
@Composable
internal fun PillButton(label: StringResource, onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true) {
    Box(
        modifier
            .height(PillHeight)
            .clip(CircleShape)
            .background(PhotoPackColors.RoyalBlue)
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        Text(stringResource(label), color = PhotoPackColors.Cream)
    }
}
