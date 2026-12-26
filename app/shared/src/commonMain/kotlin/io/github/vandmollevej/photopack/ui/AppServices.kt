package io.github.vandmollevej.photopack.ui

import androidx.compose.ui.graphics.ImageBitmap
import io.github.vandmollevej.photopack.library.LibraryController
import io.github.vandmollevej.photopack.library.ThumbnailLoader
import io.github.vandmollevej.photopack.net.PhotoPackApi

/**
 * What the screens that the burger menu opens get from the app: the PhotoPack server of the logged-in user ([api]), the
 * library read from it (folders and photos) and the thumbnails. It is one object, so that a screen that needs more does not
 * change the signatures of the screens and the shell around it: add the new thing here and where `App` makes this object.
 */
class AppServices(
    val api: PhotoPackApi,
    val library: LibraryController,
    val thumbnails: ThumbnailLoader<ImageBitmap>,
)
