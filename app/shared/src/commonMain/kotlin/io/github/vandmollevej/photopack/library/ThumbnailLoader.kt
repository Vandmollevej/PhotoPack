package io.github.vandmollevej.photopack.library

import io.github.vandmollevej.photopack.net.PhotoPackApi
import io.github.vandmollevej.photopack.net.ThumbFit
import io.github.vandmollevej.photopack.net.ThumbSize
import io.github.vandmollevej.photopack.net.ThumbnailResult
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.sync.withPermit
import kotlinx.coroutines.withContext

/**
 * Fetches thumbnails from the server for the photo overview and keeps the latest ones, so scrolling back does not ask again.
 *
 * - A few requests run at the same time ([parallel]); the rest wait. A request whose cell has scrolled away is cancelled
 *   with its coroutine, so the queue never fills up with pictures that nobody sees.
 * - What is kept is limited by size ([budgetBytes], measured by [weigh]), and the one that was used longest ago goes first.
 * - A photo that has no thumbnail (a video, a format the server cannot read) is remembered as such. A request that failed
 *   for another reason (no connection, a server error) is not, so the next try asks again.
 *
 * [T] is the decoded picture: an `ImageBitmap` in the app, anything in the tests.
 */
class ThumbnailLoader<T : Any>(
    private val api: PhotoPackApi,
    private val decode: (ByteArray) -> T?,
    private val weigh: (T) -> Int,
    private val budgetBytes: Long = 96L * 1024 * 1024,
    parallel: Int = 6,
) {
    private class Entry<T>(val image: T?, val weight: Int)

    private val gate = Semaphore(parallel)
    private val lock = Mutex()
    private val entries = LinkedHashMap<String, Entry<T>>() // oldest use first
    private var used = 0L

    /** The picture, or null when there is none (yet): the cell keeps its empty frame. */
    suspend fun load(photoId: String, size: ThumbSize, fit: ThumbFit): T? {
        val key = "$photoId|${size.wire}|${fit.wire}"
        lookup(key)?.let { return it.image }
        return gate.withPermit {
            // Another cell may have fetched the same picture while this one waited.
            lookup(key)?.let { return@withPermit it.image }
            when (val result = api.thumbnail(photoId, size, fit)) {
                is ThumbnailResult.Bytes -> {
                    val image = withContext(Dispatchers.Default) { decodeOrNull(result.data) }
                    keep(key, image)
                    image
                }
                ThumbnailResult.None -> {
                    keep(key, null)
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
