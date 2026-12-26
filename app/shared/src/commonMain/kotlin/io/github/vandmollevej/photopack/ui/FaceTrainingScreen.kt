package io.github.vandmollevej.photopack.ui

import androidx.compose.runtime.Composable
import io.github.vandmollevej.photopack.resources.Res
import io.github.vandmollevej.photopack.resources.menu_face_training

/**
 * Face training (requirements R24 and R47), opened from the burger menu. Empty until it is built: only the title and the
 * way back, in [ScreenFrame]. This file is the one of the session that builds people and faces. [services] holds the
 * server, the library and the thumbnails.
 */
@Suppress("UNUSED_PARAMETER")
@Composable
fun FaceTrainingScreen(services: AppServices, onBack: () -> Unit) {
    ScreenFrame(title = Res.string.menu_face_training, onBack = onBack)
}
