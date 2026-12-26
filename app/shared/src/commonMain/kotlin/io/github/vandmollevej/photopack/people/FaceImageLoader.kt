package io.github.vandmollevej.photopack.people

import io.github.vandmollevej.photopack.net.ThumbnailResult
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.sync.withPermit
import kotlinx.coroutines.withContext

/**
 * Fetches the small pictures of faces from the server and keeps the latest ones, as the loader of the thumbnails does (see
 * `library/ThumbnailLoader.kt`): a few requests at a time, what is kept is limited by size, and a face that has no picture
 * is remembered as such, while a request that failed for another reason (no connection) is tried again the next time.
 *
 * [T] is the decoded picture: an `ImageBitmap` in the app, anything in the tests.
 */
class FaceImageLoader<T : Any>(
    private val source: PeopleSource,
    private val decode: (ByteArray) -> T?,
    private val weigh: (T) -> Int,
    private val budgetBytes: Long = 32L * 1024 * 1024,
    parallel: Int = 6,
) {
    private class Entry<T>(val image: T?, val weight: Int)

    private val gate = Semaphore(parallel)
    private val lock = Mutex()
    private val entries = LinkedHashMap<String, Entry<T>>() // oldest use first
    private var used = 0L

    /** The picture of the face, or null when there is none (yet): the frame stays empty. */
    suspend fun load(faceId: String): T? {
        lookup(faceId)?.let { return it.image }
        return gate.withPermit {
            // Another frame may have fetched the same picture while this one waited.
            lookup(faceId)?.let { return@withPermit it.image }
            when (val result = source.faceCrop(faceId)) {
                is ThumbnailResult.Bytes -> {
                    val image = withContext(Dispatchers.Default) { decodeOrNull(result.data) }
                    keep(faceId, image)
                    image
                }
                ThumbnailResult.None -> {
                    keep(faceId, null)
                    null
                }
                is ThumbnailResult.Failed -> null
            }
        }
    }

    private fun decodeOrNull(bytes: ByteArray): T? = try {
        decode(bytes)
    } catch (e: CancellationException) {
        throw e
    } catch (e: Exception) {
        null
    }

    private suspend fun lookup(key: String): Entry<T>? = lock.withLock {
        val entry = entries.remove(key) ?: return@withLock null
        entries[key] = entry // used now: last in line to go
        entry
    }

    private suspend fun keep(key: String, image: T?) {
        val weight = if (image == null) 0 else weigh(image)
        lock.withLock {
            entries.remove(key)?.let { used -= it.weight }
            entries[key] = Entry(image, weight)
            used += weight
            // The newest stays even when it alone is over the budget.
            while (used > budgetBytes && entries.size > 1) {
                val oldest = entries.entries.iterator()
                val gone = oldest.next()
                oldest.remove()
                used -= gone.value.weight
            }
        }
    }
}
