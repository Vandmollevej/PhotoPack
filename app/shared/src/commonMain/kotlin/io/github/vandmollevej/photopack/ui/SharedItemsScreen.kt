package io.github.vandmollevej.photopack.ui

import androidx.compose.runtime.Composable
import io.github.vandmollevej.photopack.resources.Res
import io.github.vandmollevej.photopack.resources.menu_shared_items

/**
 * Shared items (requirement R16), opened from the burger menu: the overview of the shares that are alive and dead. Empty
 * until it is built: only the title and the way back, in [ScreenFrame]. This file is the one of the session that builds
 * sharing. [services] holds the server, the library and the thumbnails.
 */
@Suppress("UNUSED_PARAMETER")
@Composable
fun SharedItemsScreen(services: AppServices, onBack: () -> Unit) {
    ScreenFrame(title = Res.string.menu_shared_items, onBack = onBack)
}
