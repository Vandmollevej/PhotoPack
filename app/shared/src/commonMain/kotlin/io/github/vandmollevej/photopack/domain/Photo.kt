package io.github.vandmollevej.photopack.domain

/** What kind of media an item is. A Live Photo is one item with a still image and a short video. */
enum class MediaKind { Photo, Live, Video }

/** One photo in the library as the app sees it. */
data class Photo(
    val id: String,
    val takenAtEpochMillis: Long,
    val kind: MediaKind = MediaKind.Photo,
    val width: Int = 0,
    val height: Int = 0,
    val isScreenshot: Boolean = false,
)
