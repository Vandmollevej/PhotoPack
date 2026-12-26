package io.github.vandmollevej.photopack.library

import io.github.vandmollevej.photopack.domain.Photo
import io.github.vandmollevej.photopack.net.ApiResult
import io.github.vandmollevej.photopack.net.CountryName
import io.github.vandmollevej.photopack.net.PhotoFilter
import io.github.vandmollevej.photopack.net.PhotoPackApi
import io.github.vandmollevej.photopack.net.PlaceAction
import io.github.vandmollevej.photopack.net.PlacesSummary
import io.github.vandmollevej.photopack.net.Problem
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

enum class GeotagsPhase {
    /** Asking the server. */
    Loading,

    /** The answer is here. */
    Ready,

    /** The server could not be asked, or answered with an error: the state says which. */
    Failed,
}

/**
 * The photos of one place that are listed: a country, or a place (a city) in it, or the photos that have no place
 * ([country] is null). [first] and [last] are when the oldest and the newest photo of it were taken, as the server writes it.
 */
data class OpenPlace(
    val country: String?,
    val name: String,
    val place: String?,
    val first: String,
    val last: String,
) {
    /** The years that photos of this place were taken in, the newest first, as far as [first] and [last] say. */
    val years: List<Int>
        get() {
            val from = first.take(4).toIntOrNull() ?: return emptyList()
            val to = last.take(4).toIntOrNull() ?: return emptyList()
            return if (to < from || to - from > 150) emptyList() else (to downTo from).toList()
        }
}

/** What the last change of places did: it is what the line that says so shows, and what [GeotagsController.undo] takes back. */
data class ChangeNote(val batchIds: List<String>, val changed: Int, val failed: Int, val action: PlaceAction)

data class GeotagsState(
    /** Of the list of places. */
    val phase: GeotagsPhase = GeotagsPhase.Loading,
    val problem: Problem? = null,
    val summary: PlacesSummary? = null,
    /** The place whose photos are listed, or null while the list of places is shown. */
    val open: OpenPlace? = null,
    /** The year that the photos are of, or null for every year. */
    val year: Int? = null,
    val photos: List<Photo> = emptyList(),
    val photosPhase: GeotagsPhase = GeotagsPhase.Ready,
    val photosProblem: Problem? = null,
    /** Every page of the photos of the open place has come. */
    val photosComplete: Boolean = false,
    /** The countries that a place can be given in, once they have been asked for. */
    val countries: List<CountryName> = emptyList(),
    /** A change of places, or the undoing of one, is on its way. */
    val working: Boolean = false,
    val change: ChangeNote? = null,
)

/**
 * The places of the photos (requirement R61) and the changing of them (requirement R66): the list of countries with how
 * many photos are in each, the photos of one place in a year (or in every year), and giving photos a place, taking it away or
 * giving it back what the file says, which can be undone. Everything is asked of the server, which makes the places from the
 * position in the pictures, on the NAS.
 *
 * Every failure is said, with the reason, and never looks like a library without places.
 */
class GeotagsController(
    private val api: PhotoPackApi,
    private val scope: CoroutineScope,
    /** DSM has ended the login: the app logs in again, which gives a new session and so a new controller. */
    private val onSessionEnded: () -> Unit = {},
) {
    private val mutableState = MutableStateFlow(GeotagsState())
    private var summaryJob: Job? = null
    private var photosJob: Job? = null
    private var countriesJob: Job? = null

    val state: StateFlow<GeotagsState> = mutableState.asStateFlow()

    /** Reads the list of places. */
    fun start() {
        loadSummary()
    }

    /** Reads again what failed: the photos of the open place, or else the list of places. */
    fun retry() {
        if (mutableState.value.open == null) loadSummary() else loadPhotos()
    }

    /** The screen is gone: stops reading. */
    fun stop() {
        summaryJob?.cancel()
        photosJob?.cancel()
        countriesJob?.cancel()
    }

    /** Lists the photos of a place, in every year. */
    fun open(place: OpenPlace) {
        photosJob?.cancel()
        mutableState.update {
            it.copy(
                open = place,
                year = null,
                photos = emptyList(),
                photosPhase = GeotagsPhase.Loading,
                photosProblem = null,
                photosComplete = false,
                change = null,
            )
        }
        loadPhotos()
    }

    /** Lists the photos of the open place in a year, or in every year (null). */
    fun chooseYear(year: Int?) {
        if (mutableState.value.open == null) return
        photosJob?.cancel()
        mutableState.update {
            it.copy(year = year, photos = emptyList(), photosPhase = GeotagsPhase.Loading, photosProblem = null, photosComplete = false)
        }
        loadPhotos()
    }

    /**
     * Goes back from the photos of a place to the list of places, which is read again (the places may have changed). It
     * returns false when the list of places is what is shown: the screen is then to be closed.
     */
    fun back(): Boolean {
        if (mutableState.value.open == null) return false
        photosJob?.cancel()
        mutableState.update {
            it.copy(open = null, year = null, photos = emptyList(), photosPhase = GeotagsPhase.Ready, photosProblem = null, photosComplete = false, change = null)
        }
        loadSummary()
        return true
    }

    /** Asks for the countries that a place can be given in, if that has not been done. */
    fun loadCountries() {
        if (mutableState.value.countries.isNotEmpty() || countriesJob?.isActive == true) return
        countriesJob = scope.launch {
            when (val result = api.countries()) {
                is ApiResult.Failed -> failPhotos(result.problem)
                is ApiResult.Ok -> mutableState.update { it.copy(countries = result.value) }
            }
        }
    }

    /**
     * Gives the photos a place ([PlaceAction.Set], with the code of a country and, if wanted, the name of a place in it),
     * takes their place away ([PlaceAction.Clear]) or gives them back the place of their files ([PlaceAction.Reset]). The
     * server keeps the place; the files are never changed. Afterwards the places and the photos are read again, and [GeotagsState.change]
     * says what happened, so that it can be undone.
     */
    fun change(photoIds: List<String>, action: PlaceAction, country: String? = null, place: String? = null) {
        if (photoIds.isEmpty() || mutableState.value.working) return
        scope.launch {
            mutableState.update { it.copy(working = true, change = null, photosProblem = null) }
            var changed = 0
            var failed = 0
            val batches = mutableListOf<String>()
            var problem: Problem? = null
            for (chunk in photoIds.distinct().chunked(MAX_PER_CHANGE)) {
                when (val result = api.changePlaces(chunk, action, country, place)) {
                    is ApiResult.Failed -> {
                        problem = result.problem
                        break
                    }
                    is ApiResult.Ok -> {
                        changed += result.value.changed
                        failed += result.value.failed.size
                        result.value.batchId?.let { batches.add(it) }
                    }
                }
            }
            mutableState.update {
                it.copy(
                    change = if (batches.isEmpty() && failed == 0) null else ChangeNote(batches, changed, failed, action),
                )
            }
            if (problem == Problem.SessionEnded) onSessionEnded()
            reload() // the lists are read again, also after a failure: part of the photos may have been changed
            mutableState.update { it.copy(working = false, photosProblem = problem ?: it.photosProblem) }
        }
    }

    /** Takes back the last change of places. */
    fun undo() {
        val note = mutableState.value.change ?: return
        if (mutableState.value.working || note.batchIds.isEmpty()) return
        scope.launch {
            mutableState.update { it.copy(working = true, photosProblem = null) }
            var problem: Problem? = null
            for (batch in note.batchIds.asReversed()) {
                val result = api.undoPlaces(batch)
                if (result is ApiResult.Failed) {
                    problem = result.problem
                    break
                }
            }
            mutableState.update { it.copy(change = if (problem == null) null else it.change) }
            if (problem == Problem.SessionEnded) onSessionEnded()
            reload()
            mutableState.update { it.copy(working = false, photosProblem = problem ?: it.photosProblem) }
        }
    }

    // Reads the places and the photos of the open place again, and returns when that is done.
    private suspend fun reload() {
        loadSummary().join()
        loadPhotos()?.join()
    }

    private fun loadSummary(): Job {
        summaryJob?.cancel()
        val job = scope.launch {
            mutableState.update { it.copy(phase = GeotagsPhase.Loading, problem = null) }
            when (val result = api.places()) {
                is ApiResult.Failed -> {
                    mutableState.update { it.copy(phase = GeotagsPhase.Failed, problem = result.problem) }
                    if (result.problem == Problem.SessionEnded) onSessionEnded()
                }
                is ApiResult.Ok -> mutableState.update { it.copy(phase = GeotagsPhase.Ready, summary = result.value) }
            }
        }
        summaryJob = job
        return job
    }

    private fun loadPhotos(): Job? {
        val open = mutableState.value.open ?: return null
        val year = mutableState.value.year
        photosJob?.cancel()
        val job = scope.launch {
            mutableState.update { it.copy(photosPhase = GeotagsPhase.Loading, photosProblem = null, photosComplete = false) }
            var cursor: String? = null
            var first = true
            var pages = 0
            do {
                val page = when (val result = api.photos(cursor, filter = filterFor(open, year))) {
                    is ApiResult.Failed -> return@launch failPhotos(result.problem)
                    is ApiResult.Ok -> result.value
                }
                // The first page replaces what an earlier read left on the screen; the next ones are added below it.
                mutableState.update {
                    it.copy(photosPhase = GeotagsPhase.Ready, photos = if (first) page.photos else it.photos + page.photos)
                }
                first = false
                val next = page.nextCursor
                // A server that keeps handing out the same cursor must not keep the app asking for ever.
                if (next != null && (next == cursor || ++pages >= MAX_PAGES)) return@launch failPhotos(Problem.ServerFailed)
                cursor = next
            } while (cursor != null)
            mutableState.update { it.copy(photosPhase = GeotagsPhase.Ready, photosComplete = true) }
        }
        photosJob = job
        return job
    }

    private fun failPhotos(problem: Problem) {
        mutableState.update { it.copy(photosPhase = GeotagsPhase.Failed, photosProblem = problem) }
        if (problem == Problem.SessionEnded) onSessionEnded()
    }

    private fun filterFor(open: OpenPlace, year: Int?): PhotoFilter {
        val from = year?.let { "${yearText(it)}-01-01T00:00:00Z" }
        val to = year?.let { "${yearText(it + 1)}-01-01T00:00:00Z" }
        return PhotoFilter(country = open.country, place = open.place, noPlace = open.country == null, from = from, to = to)
    }

    private fun yearText(year: Int) = year.toString().padStart(4, '0')

    private companion object {
        // The server takes up to 10,000 photos in one change.
        const val MAX_PER_CHANGE = 10_000

        // 500 photos a page: this is a million photos, far more than a family library.
        const val MAX_PAGES = 2_000
    }
}
