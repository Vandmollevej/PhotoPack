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

/** Where the app gets its photos from. The server client implements this; tests and previews use a fake. */
interface PhotoRepository {
    suspend fun photos(): List<Photo>
}

class FakePhotoRepository(private val items: List<Photo>) : PhotoRepository {
    override suspend fun photos(): List<Photo> = items
}
