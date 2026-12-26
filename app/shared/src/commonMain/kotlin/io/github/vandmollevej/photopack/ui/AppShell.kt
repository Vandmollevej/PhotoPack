package io.github.vandmollevej.photopack.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.github.vandmollevej.photopack.domain.MenuActions
import io.github.vandmollevej.photopack.domain.MenuState
import io.github.vandmollevej.photopack.domain.Route
import io.github.vandmollevej.photopack.domain.Selection
import io.github.vandmollevej.photopack.domain.ViewMode
import io.github.vandmollevej.photopack.library.LibraryPhase
import io.github.vandmollevej.photopack.library.LibraryState
import io.github.vandmollevej.photopack.net.Problem
import io.github.vandmollevej.photopack.resources.Res
import io.github.vandmollevej.photopack.resources.camera
import io.github.vandmollevej.photopack.resources.empty_screen
import io.github.vandmollevej.photopack.resources.library_empty
import io.github.vandmollevej.photopack.resources.library_loading
import io.github.vandmollevej.photopack.resources.library_no_folders
import io.github.vandmollevej.photopack.resources.library_retry
import io.github.vandmollevej.photopack.resources.menu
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
private val FooterHeight = 280.dp

/** The three footer buttons, from top to bottom: Photos, Albums, Delte. Each is a round button with only its icon. */
private enum class Tab(val title: StringResource, val icon: ImageVector) {
    Photos(Res.string.tab_photos, Symbols.PhotoLibrary),
    Albums(Res.string.tab_albums, Symbols.PhotoAlbum),
    Shared(Res.string.tab_shared, Symbols.Group),
}

/**
 * The shell of the app: a burger button and three round icon buttons stacked at the bottom left, a round camera button at
 * the bottom right, and a plus above the buttons while photos are marked (requirements R38, R44, R65). The burger button
 * opens the menu: a box in the middle of the screen with six round icon buttons ([MenuOverlay]), which closes on a touch
 * outside it. An item of the menu either logs out or opens its own screen ([Route]), which covers the whole app and has a
 * way back.
 */
@Composable
fun AppShell(services: AppServices, onLogout: () -> Unit = {}) {
    val library = services.library
    val thumbnails = services.thumbnails
    var selected by remember { mutableStateOf(Tab.Photos) }
    var menuState by remember { mutableStateOf(MenuState()) }
    var route by remember { mutableStateOf<Route?>(null) }
    var mode by remember { mutableStateOf(ViewMode.Squares) }
    var selection by remember { mutableStateOf(Selection()) }
    val state by library.state.collectAsState()
    val actions = remember(onLogout) { MenuActions(onOpen = { route = it }, onLogOut = onLogout) }

    Box(Modifier.fillMaxSize().background(PhotoPackColors.Cream)) {
        if (selected == Tab.Photos) {
            if (state.photos.isNotEmpty()) {
                PhotoOverview(
                    photos = state.photos,
                    mode = mode,
                    selection = selection,
                    onSelectionChange = { selection = it },
                    thumbnails = thumbnails,
                    bottomPadding = FooterHeight,
                    modifier = Modifier.padding(top = 64.dp),
                )
                ViewModeButton(mode, onClick = { mode = mode.next() }, modifier = Modifier.align(Alignment.TopEnd).padding(EdgePadding))
                // The photos that came before a failure stay, and the failure is said above them.
                if (state.phase == LibraryPhase.Failed) {
                    LibraryMessage(state, onRetry = library::retry, modifier = Modifier.align(Alignment.TopStart).padding(EdgePadding).padding(end = 150.dp))
                }
            } else {
                LibraryMessage(state, onRetry = library::retry, modifier = Modifier.align(Alignment.Center).padding(EdgePadding))
            }
        } else {
            Box(Modifier.align(Alignment.Center)) {
                Text(stringResource(Res.string.empty_screen), color = PhotoPackColors.Brown)
            }
        }

        Column(
            Modifier.align(Alignment.BottomStart).padding(EdgePadding),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            CircleButton(Symbols.Menu, stringResource(Res.string.menu), onClick = { menuState = menuState.toggled() })
            if (selection.isSelecting) {
                PlusButton()
            }
            Tab.entries.forEach { tab ->
                CircleButton(
                    icon = tab.icon,
                    label = stringResource(tab.title),
                    onClick = { selected = tab },
                    selected = tab == selected,
                )
            }
        }

        CameraButton(Modifier.align(Alignment.BottomEnd).padding(EdgePadding), onClick = {})

        // Above the footer and the camera button, so that a touch anywhere outside the box only closes the menu.
        if (menuState.isOpen) {
            MenuOverlay(
                onDismiss = { menuState = menuState.dismissed() },
                onChoose = { item -> menuState = menuState.choose(item, actions) },
            )
        }

        // Last, so that it covers everything, the footer included.
        route?.let { RouteScreen(it, services, onBack = { route = null }) }
    }
}

/** The screen of a [Route]. Each is in its own file, and gets [services] and the way back. */
@Composable
private fun RouteScreen(route: Route, services: AppServices, onBack: () -> Unit) {
    when (route) {
        Route.Sharing -> SharingScreen(services, onBack)
        Route.SharedItems -> SharedItemsScreen(services, onBack)
        Route.Geotags -> GeotagsScreen(services, onBack)
        Route.People -> PeopleScreen(services, onBack)
        Route.FaceTraining -> FaceTrainingScreen(services, onBack)
    }
}

/**
 * What the Photos tab says when there is nothing to show yet, or when something has gone wrong. A failure always says what
 * (the one plain sentence of its [Problem]) and offers to try again: a server that cannot be reached must never look like
 * a library without photos.
 */
@Composable
private fun LibraryMessage(state: LibraryState, onRetry: () -> Unit, modifier: Modifier) {
    Column(
        modifier.widthIn(max = 420.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(16.dp),
    ) {
        val text = when {
            state.phase == LibraryPhase.Failed -> (state.problem ?: Problem.Unexpected).sentence()
            state.phase == LibraryPhase.Loading || !state.complete -> Res.string.library_loading
            state.folders.isEmpty() -> Res.string.library_no_folders
            else -> Res.string.library_empty
        }
        Text(stringResource(text), color = PhotoPackColors.Brown, textAlign = TextAlign.Center)
        if (state.phase == LibraryPhase.Failed) {
            PillButton(Res.string.library_retry, onRetry, Modifier.width(ButtonWidth * 2))
        }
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

/** A bare plus without a background, as big as a round footer button. It has no action yet. */
@Composable
private fun PlusButton() {
    val label = stringResource(Res.string.plus)
    Box(
        Modifier.size(CircleSize).semantics { contentDescription = label },
        contentAlignment = Alignment.Center,
    ) {
        Text("+", color = PhotoPackColors.RoyalBlue, fontSize = 32.sp)
    }
}

/** The camera button (requirement R25): a plain blue circle with the Material Symbols camera in cream, nothing else. */
@Composable
private fun CameraButton(modifier: Modifier, onClick: () -> Unit) {
    val label = stringResource(Res.string.camera)
    Box(
        modifier
            .size(64.dp)
            .clip(CircleShape)
            .background(PhotoPackColors.RoyalBlue)
            .semantics { contentDescription = label }
            .clickable(role = Role.Button, onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        Icon(
            imageVector = Symbols.PhotoCamera,
            contentDescription = null,
            tint = PhotoPackColors.Cream,
            modifier = Modifier.size(28.dp),
        )
    }
}
