package io.github.vandmollevej.photopack.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import io.github.vandmollevej.photopack.domain.MenuItem
import io.github.vandmollevej.photopack.resources.Res
import io.github.vandmollevej.photopack.resources.menu_close
import io.github.vandmollevej.photopack.resources.menu_face_training
import io.github.vandmollevej.photopack.resources.menu_geotags
import io.github.vandmollevej.photopack.resources.menu_log_out
import io.github.vandmollevej.photopack.resources.menu_people
import io.github.vandmollevej.photopack.resources.menu_shared_items
import io.github.vandmollevej.photopack.resources.menu_sharing
import io.github.vandmollevej.photopack.theme.PhotoPackColors
import org.jetbrains.compose.resources.StringResource
import org.jetbrains.compose.resources.stringResource

// UNSPECIFIED: no sizes have been given yet (see docs/DESIGN.md). These are numbers that were already in the app: 24 dp round
// the buttons (the padding of the old menu window) and 12 dp between them (as in the footer).
private val BoxPadding = 24.dp
private val ButtonGap = 12.dp
private const val ButtonsPerRow = 2

/**
 * The burger menu (requirement R65): a box in the middle of the screen, inside the safe area, with the six items as round icon
 * buttons, two in each of three rows, and nothing written on them. A touch anywhere outside the box, the footer included,
 * calls [onDismiss]; choosing an item calls [onChoose]. The layer behind the box that catches those touches is invisible,
 * because no colour or transparency for a dimmed one has been given.
 */
@Composable
internal fun MenuOverlay(onDismiss: () -> Unit, onChoose: (MenuItem) -> Unit) {
    val close = stringResource(Res.string.menu_close)
    Box(Modifier.fillMaxSize()) {
        Box(
            Modifier
                .fillMaxSize()
                .semantics { contentDescription = close }
                .clickable(
                    interactionSource = remember { MutableInteractionSource() },
                    indication = null,
                    role = Role.Button,
                    onClick = onDismiss,
                ),
        )
        Box(Modifier.fillMaxSize().safeDrawingPadding(), contentAlignment = Alignment.Center) {
            MenuBox(onChoose)
        }
    }
}

@Composable
private fun MenuBox(onChoose: (MenuItem) -> Unit) {
    Column(
        Modifier
            .background(PhotoPackColors.Cream)
            .border(1.dp, PhotoPackColors.Edge)
            // A touch in the box, between the buttons, must not reach the layer behind it that closes the menu.
            .pointerInput(Unit) { detectTapGestures { } }
            .padding(BoxPadding),
        verticalArrangement = Arrangement.spacedBy(ButtonGap),
    ) {
        MenuItem.entries.chunked(ButtonsPerRow).forEach { row ->
            Row(horizontalArrangement = Arrangement.spacedBy(ButtonGap)) {
                row.forEach { item ->
                    CircleButton(item.icon(), stringResource(item.title()), onClick = { onChoose(item) })
                }
            }
        }
    }
}

/** The symbol of a menu item. */
private fun MenuItem.icon(): ImageVector = when (this) {
    MenuItem.Sharing -> Symbols.Share
    MenuItem.SharedItems -> Symbols.FolderShared
    MenuItem.Geotags -> Symbols.LocationOn
    MenuItem.People -> Symbols.Person
    MenuItem.FaceTraining -> Symbols.Face
    MenuItem.LogOut -> Symbols.Logout
}

/** The words of a menu item. They are not written on the button, only said by a screen reader. */
private fun MenuItem.title(): StringResource = when (this) {
    MenuItem.Sharing -> Res.string.menu_sharing
    MenuItem.SharedItems -> Res.string.menu_shared_items
    MenuItem.Geotags -> Res.string.menu_geotags
    MenuItem.People -> Res.string.menu_people
    MenuItem.FaceTraining -> Res.string.menu_face_training
    MenuItem.LogOut -> Res.string.menu_log_out
}
