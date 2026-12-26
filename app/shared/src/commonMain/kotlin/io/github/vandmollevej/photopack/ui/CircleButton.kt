package io.github.vandmollevej.photopack.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Icon
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import io.github.vandmollevej.photopack.theme.PhotoPackColors

// UNSPECIFIED: no sizes have been given yet (see docs/DESIGN.md). A round button is as big as the burger button was, and the
// icon in it is the 24 dp that Material Symbols are drawn for.
internal val CircleSize = 44.dp
internal val EdgePadding = 16.dp
private val IconSize = 24.dp

/**
 * A round button with only an icon, as the burger button and the footer buttons are (requirements R38 and R65). [selected]
 * is the blue circle with a cream icon; otherwise it is a ring in the edge colour with a brown icon. Nothing is written on
 * the button: [label] is only what a screen reader says.
 */
@Composable
internal fun CircleButton(
    icon: ImageVector,
    label: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    selected: Boolean = false,
) {
    val look = if (selected) {
        Modifier.background(PhotoPackColors.RoyalBlue)
    } else {
        Modifier.background(PhotoPackColors.Cream).border(1.dp, PhotoPackColors.Edge, CircleShape)
    }
    Box(
        modifier
            .size(CircleSize)
            .clip(CircleShape)
            .then(look)
            .semantics {
                contentDescription = label
                this.selected = selected
            }
            .clickable(role = Role.Button, onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        Icon(
            imageVector = icon,
            contentDescription = null,
            tint = if (selected) PhotoPackColors.Cream else PhotoPackColors.Brown,
            modifier = Modifier.size(IconSize),
        )
    }
}
