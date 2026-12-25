package io.github.vandmollevej.photopack.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.github.vandmollevej.photopack.domain.FakePhotoRepository
import io.github.vandmollevej.photopack.domain.Photo
import io.github.vandmollevej.photopack.domain.Selection
import io.github.vandmollevej.photopack.domain.ViewMode
import io.github.vandmollevej.photopack.domain.samplePhotos
import io.github.vandmollevej.photopack.resources.Res
import io.github.vandmollevej.photopack.resources.camera
import io.github.vandmollevej.photopack.resources.empty_screen
import io.github.vandmollevej.photopack.resources.menu
import io.github.vandmollevej.photopack.resources.menu_face_training
import io.github.vandmollevej.photopack.resources.menu_geotags
import io.github.vandmollevej.photopack.resources.menu_log_out
import io.github.vandmollevej.photopack.resources.menu_people
import io.github.vandmollevej.photopack.resources.menu_settings
import io.github.vandmollevej.photopack.resources.menu_shared_items
import io.github.vandmollevej.photopack.resources.menu_sharing
import io.github.vandmollevej.photopack.resources.plus
import io.github.vandmollevej.photopack.resources.tab_albums
import io.github.vandmollevej.photopack.resources.tab_photos
import io.github.vandmollevej.photopack.resources.tab_shared
import io.github.vandmollevej.photopack.resources.view_actual_size
import io.github.vandmollevej.photopack.resources.view_adapted
import io.github.vandmollevej.photopack.resources.view_detail
import io.github.vandmollevej.photopack.resources.view_squares
import io.github.vandmollevej.photopack.theme.PhotoPackColors
import org.jetbrains.compose.resources.StringResource
import org.jetbrains.compose.resources.stringResource

// UNSPECIFIED: no sizes have been given yet. These are simple placeholders (see docs/DESIGN.md).
private val ButtonWidth = 96.dp
private val ButtonHeight = 44.dp
private val EdgePadding = 16.dp
private val FooterStrip = ButtonWidth + EdgePadding * 2
private val FooterHeight = 280.dp

/** The three footer buttons, from top to bottom: Photos, Albums, Delte. */
private enum class Tab(val title: StringResource) {
    Photos(Res.string.tab_photos),
    Albums(Res.string.tab_albums),
    Shared(Res.string.tab_shared),
}

/**
 * The shell of the app: three round buttons stacked at the bottom left, a round camera button at the bottom right,
 * a burger button above the stack that opens a window from the right side (the window stops short of the left side
 * so the buttons stay visible), and a plus above the buttons while photos are marked (requirements R38, R44, R65).
 */
@Composable
fun AppShell(onLogout: () -> Unit = {}) {
    var selected by remember { mutableStateOf(Tab.Photos) }
    var menuOpen by remember { mutableStateOf(false) }
    var mode by remember { mutableStateOf(ViewMode.Squares) }
    var selection by remember { mutableStateOf(Selection()) }
    var photos by remember { mutableStateOf(emptyList<Photo>()) }

    // Demo photos until the app talks to a server.
    val repository = remember { FakePhotoRepository(samplePhotos()) }
    LaunchedEffect(repository) { photos = repository.photos() }

    Box(Modifier.fillMaxSize().background(PhotoPackColors.Cream)) {
        if (selected == Tab.Photos) {
            PhotoOverview(
                photos = photos,
                mode = mode,
                selection = selection,
                onSelectionChange = { selection = it },
                bottomPadding = FooterHeight,
                modifier = Modifier.padding(top = 64.dp),
            )
            ViewModeButton(mode, onClick = { mode = mode.next() }, modifier = Modifier.align(Alignment.TopEnd).padding(EdgePadding))
        } else {
            Box(Modifier.align(Alignment.Center)) {
                Text(stringResource(Res.string.empty_screen), color = PhotoPackColors.Brown)
            }
        }

        if (menuOpen) {
            MenuWindow(Modifier.align(Alignment.CenterEnd), onLogout)
        }

        Column(
            Modifier.align(Alignment.BottomStart).padding(EdgePadding),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            BurgerButton(onClick = { menuOpen = !menuOpen })
            if (selection.isSelecting) {
                PlusButton()
            }
            Tab.entries.forEach { tab ->
                TabButton(tab = tab, selected = tab == selected, onClick = { selected = tab })
            }
        }

        CameraButton(Modifier.align(Alignment.BottomEnd).padding(EdgePadding), onClick = {})
    }
}

@Composable
private fun ViewModeButton(mode: ViewMode, onClick: () -> Unit, modifier: Modifier) {
    val label = stringResource(
        when (mode) {
            ViewMode.Squares -> Res.string.view_squares
            ViewMode.ActualSize -> Res.string.view_actual_size
            ViewMode.Adapted -> Res.string.view_adapted
            ViewMode.Detail -> Res.string.view_detail
        },
    )
    Box(
        modifier
            .height(40.dp)
            .clip(CircleShape)
            .border(1.dp, PhotoPackColors.Edge, CircleShape)
            .clickable(onClick = onClick)
            .padding(horizontal = 16.dp),
        contentAlignment = Alignment.Center,
    ) {
        Text(label, color = PhotoPackColors.Brown)
    }
}

/** A bare plus without a background, as wide and high as a footer button. It has no action yet. */
@Composable
private fun PlusButton() {
    val label = stringResource(Res.string.plus)
    Box(
        Modifier.width(ButtonWidth).height(ButtonHeight).semantics { contentDescription = label },
        contentAlignment = Alignment.Center,
    ) {
        Text("+", color = PhotoPackColors.RoyalBlue, fontSize = 32.sp)
    }
}

@Composable
private fun TabButton(tab: Tab, selected: Boolean, onClick: () -> Unit) {
    val shape = CircleShape
    val base = Modifier.width(ButtonWidth).height(ButtonHeight).clip(shape)
    val look = if (selected) {
        base.background(PhotoPackColors.RoyalBlue)
    } else {
        base.background(PhotoPackColors.Cream).border(1.dp, PhotoPackColors.Edge, shape)
    }
    Box(look.clickable(onClick = onClick), contentAlignment = Alignment.Center) {
        Text(
            stringResource(tab.title),
            color = if (selected) PhotoPackColors.Cream else PhotoPackColors.Brown,
        )
    }
}

@Composable
private fun BurgerButton(onClick: () -> Unit) {
    val label = stringResource(Res.string.menu)
    Box(
        Modifier
            .size(ButtonHeight)
            .clip(CircleShape)
            .border(1.dp, PhotoPackColors.Edge, CircleShape)
            .semantics { contentDescription = label }
            .clickable(onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(5.dp)) {
            repeat(3) { Box(Modifier.width(20.dp).height(2.dp).background(PhotoPackColors.Brown)) }
        }
    }
}

@Composable
private fun CameraButton(modifier: Modifier, onClick: () -> Unit) {
    val label = stringResource(Res.string.camera)
    Box(
        modifier
            .size(64.dp)
            .clip(CircleShape)
            .background(PhotoPackColors.RoyalBlue)
            .semantics { contentDescription = label }
            .clickable(onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        Box(Modifier.size(28.dp).border(3.dp, PhotoPackColors.Cream, CircleShape))
    }
}

@Composable
private fun MenuWindow(modifier: Modifier, onLogout: () -> Unit) {
    Box(
        modifier
            .fillMaxSize()
            .padding(start = FooterStrip)
            .background(PhotoPackColors.Cream)
            .border(1.dp, PhotoPackColors.Edge),
    ) {
        Column(
            Modifier.fillMaxHeight().fillMaxWidth().padding(24.dp),
            verticalArrangement = Arrangement.spacedBy(20.dp),
        ) {
            listOf(
                Res.string.menu_sharing,
                Res.string.menu_shared_items,
                Res.string.menu_geotags,
                Res.string.menu_people,
                Res.string.menu_face_training,
            ).forEach { item ->
                Text(stringResource(item), color = PhotoPackColors.Brown)
            }
            // Placeholder until Settings exists (docs/DESIGN.md): a plain line at the end of the list.
            Text(
                stringResource(Res.string.menu_log_out),
                color = PhotoPackColors.Brown,
                modifier = Modifier.clickable(role = Role.Button, onClick = onLogout),
            )
        }
        // Settings has a fixed icon at the bottom right of the window (R65).
        val settings = stringResource(Res.string.menu_settings)
        Box(
            Modifier
                .align(Alignment.BottomEnd)
                .padding(24.dp)
                .size(48.dp)
                .clip(CircleShape)
                .background(PhotoPackColors.RoyalBlue)
                .semantics { contentDescription = settings },
        )
    }
}
