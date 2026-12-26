package io.github.vandmollevej.photopack.ui

import androidx.compose.runtime.Composable
import io.github.vandmollevej.photopack.resources.Res
import io.github.vandmollevej.photopack.resources.menu_people

/**
 * People (requirement R47), opened from the burger menu. Empty until it is built: only the title and the way back, in
 * [ScreenFrame]. This file is the one of the session that builds people and faces. [services] holds the server, the
 * library and the thumbnails.
 */
@Suppress("UNUSED_PARAMETER")
@Composable
fun PeopleScreen(services: AppServices, onBack: () -> Unit) {
    ScreenFrame(title = Res.string.menu_people, onBack = onBack)
}
