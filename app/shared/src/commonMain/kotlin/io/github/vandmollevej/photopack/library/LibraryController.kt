package io.github.vandmollevej.photopack.library

import io.github.vandmollevej.photopack.domain.Photo
import io.github.vandmollevej.photopack.net.ApiResult
import io.github.vandmollevej.photopack.net.LibraryFolder
import io.github.vandmollevej.photopack.net.Me
import io.github.vandmollevej.photopack.net.PhotoPackApi
import io.github.vandmollevej.photopack.net.Problem
import io.github.vandmollevej.photopack.net.problemForApi
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

enum class LibraryPhase {
    /** Asking the server. Nothing can be shown yet. */
    Loading,

    /** The first photos are here. [LibraryState.complete] says whether the rest has come. */
    Ready,

    /**
     * The library cannot be shown as it should: the server could not be asked, answered with an error, or is still
     * reading a folder for the first time and so has only a part of the photos. [LibraryState.problem] says which.
     */
    Failed,
}

data class LibraryState(
    val phase: LibraryPhase = LibraryPhase.Loading,
    /** Newest first. After a failure these are the photos that came before it. */
    val photos: List<Photo> = emptyList(),
    val folders: List<LibraryFolder> = emptyList(),
    val me: Me? = null,
    /** Every page of the photo list has come. */
    val complete: Boolean = false,
    val problem: Problem? = null,
)

/**
 * What the app knows about the library on the server: who is logged in, the folders, and the list of photos. It asks
 * the server when it starts and again after a failure, and it shows the photos as the pages come, so a big library
 * does not keep the person waiting for the last page.
 *
 * Every failure ends in [LibraryPhase.Failed] with the reason, and never in an empty list: an app that cannot reach the
 * server must say so, not look like a library without photos. The same goes for a library that is not whole yet because
 * PhotoPack is still reading a folder for the first time ([Problem.StillReading]): the photos that have come stay, and
 * the sentence is said with them, with "Try again" as the way to load the list again.
 */
class LibraryController(
    private val api: PhotoPackApi,
    private val scope: CoroutineScope,
    /** DSM has ended the login. The app logs in again, which gives a new session and so a new controller. */
    private val onSessionEnded: () -> Unit = {},
) {
    private val mutableState = MutableStateFlow(LibraryState())
    private var job: Job? = null

    val state: StateFlow<LibraryState> = mutableState.asStateFlow()

    /** Reads the library from the server. Does nothing while a read is already running. */
    fun start() {
        if (job?.isActive == true) return
        job = scope.launch { load() }
    }

    /** Reads it all again, after a failure. */
    fun retry() = start()

    /** The screen is gone: stops reading. */
    fun stop() {
        job?.cancel()
        job = null
    }

    private suspend fun load() {
        mutableState.update { it.copy(phase = LibraryPhase.Loading, complete = false, problem = null) }

        when (val info = api.info()) {
            is ApiResult.Failed -> return fail(info.problem)
            is ApiResult.Ok -> {
                if (info.value.name != "PhotoPack") return fail(Problem.PhotoPackMissing)
                problemForApi(info.value.api)?.let { return fail(it) }
            }
        }
        val me = when (val result = api.me()) {
            is ApiResult.Failed -> return fail(result.problem)
            is ApiResult.Ok -> result.value
        }
        val folders = when (val result = api.folders()) {
            is ApiResult.Failed -> return fail(result.problem)
            is ApiResult.Ok -> result.value
        }
        mutableState.update { it.copy(me = me, folders = folders) }

        var cursor: String? = null
        var first = true
        var pages = 0
        do {
            val page = when (val result = api.photos(cursor)) {
                is ApiResult.Failed -> return fail(result.problem)
                is ApiResult.Ok -> result.value
            }
            // The first page replaces what an earlier read left on the screen; the next ones are added below it.
            mutableState.update {
                it.copy(
                    phase = LibraryPhase.Ready,
                    photos = if (first) page.photos else it.photos + page.photos,
                )
            }
            first = false
            val next = page.nextCursor
            // A server that keeps handing out the same cursor must not keep the app asking for ever.
            if (next != null && (next == cursor || ++pages >= MAX_PAGES)) return fail(Problem.ServerFailed)
            cursor = next
        } while (cursor != null)

        // A folder that PhotoPack is still reading for the first time lists its photos as they are found, so what has come
        // is not the whole library, and with nothing yet it is not "no photos". The photos that have come stay.
        if (folders.any { it.reading }) return fail(Problem.StillReading)

        mutableState.update { it.copy(phase = LibraryPhase.Ready, complete = true, problem = null) }
    }

    private fun fail(problem: Problem) {
        mutableState.update { it.copy(phase = LibraryPhase.Failed, problem = problem) }
        if (problem == Problem.SessionEnded) onSessionEnded()
    }

    private companion object {
        // 500 photos a page: this is a million photos, far more than a family library.
        const val MAX_PAGES = 2_000
    }
}
