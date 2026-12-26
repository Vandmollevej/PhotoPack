package io.github.vandmollevej.photopack.people

import io.github.vandmollevej.photopack.domain.Photo
import io.github.vandmollevej.photopack.net.PeopleResult
import io.github.vandmollevej.photopack.net.PeopleStatus
import io.github.vandmollevej.photopack.net.Person
import io.github.vandmollevej.photopack.net.Problem
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

enum class PeoplePhase {
    /** Asking the server. */
    Loading,

    /** Face recognition is switched off. [PeopleState.status] says whether this user may switch it on. */
    Off,

    /** The server has no face models. */
    NotSetUp,

    /** The people are here (there may be none yet while the photos are being read). */
    Ready,

    /** The server could not be asked, or answered with an error: [PeopleState.problem] says which. */
    Failed,
}

data class PeopleState(
    val phase: PeoplePhase = PeoplePhase.Loading,
    val status: PeopleStatus? = null,
    /** The people with a name first, then the groups of faces that nobody has named. After a failure, those that came before it. */
    val people: List<Person> = emptyList(),
    val problem: Problem? = null,
    /** The administrator has asked to switch face recognition on, and the server has not answered yet. */
    val switchingOn: Boolean = false,
)

/**
 * The people of the photos, for the People screen (requirement R47). It asks the server for the status and the people when
 * it starts, and goes on asking every [pollMillis] while the photos are still being read, so the people appear as the job
 * on the NAS finds them. While the server downloads the face models (the status is "preparing") it asks every
 * [downloadPollMillis], so the progress shown is the progress of the download. Every failure ends in [PeoplePhase.Failed]
 * with the reason, and never in an empty list.
 */
class PeopleController(
    private val source: PeopleSource,
    private val scope: CoroutineScope,
    private val pollMillis: Long = 10_000,
    private val downloadPollMillis: Long = 2_000,
) {
    private val mutableState = MutableStateFlow(PeopleState())
    private var job: Job? = null

    val state: StateFlow<PeopleState> = mutableState.asStateFlow()

    /** Reads the people from the server, and keeps reading while the photos are being read. Does nothing if it already runs. */
    fun start() {
        if (job?.isActive == true) return
        job = scope.launch {
            while (true) delay(refresh() ?: break)
        }
    }

    /** Reads it all again, after a failure. */
    fun retry() {
        stop()
        start()
    }

    /** The screen is gone: stops reading. */
    fun stop() {
        job?.cancel()
        job = null
    }

    /** An administrator switches face recognition on, for every folder. The first time, the server downloads the face models. */
    fun switchOn() = askServer(source::switchOn)

    /** An administrator asks the server to download the face models again, after the download failed. */
    fun retryModels() = askServer(source::retryModels)

    private fun askServer(call: suspend () -> PeopleResult<Unit>) {
        if (mutableState.value.switchingOn) return
        mutableState.update { it.copy(switchingOn = true) }
        scope.launch {
            val result = call()
            mutableState.update { it.copy(switchingOn = false) }
            when (result) {
                is PeopleResult.Ok -> retry()
                PeopleResult.NotSetUp -> mutableState.update { it.copy(phase = PeoplePhase.NotSetUp) }
                is PeopleResult.Failed -> fail(result.problem)
            }
        }
    }

    /**
     * Asks the server once. Returns how long to wait before asking again, or null when there is no need to ask again: not
     * while the photos are being read or the models downloaded, and not at all when something is wrong.
     */
    private suspend fun refresh(): Long? {
        val status = when (val result = source.status()) {
            is PeopleResult.Ok -> result.value
            PeopleResult.NotSetUp -> return notSetUp()
            is PeopleResult.Failed -> return fail(result.problem)
        }
        if (!status.enabled) {
            mutableState.update { PeopleState(phase = PeoplePhase.Off, status = status, switchingOn = it.switchingOn) }
            return null
        }
        val people = mutableListOf<Person>()
        var cursor: String? = null
        var pages = 0
        do {
            val page = when (val result = source.people(cursor)) {
                is PeopleResult.Ok -> result.value
                PeopleResult.NotSetUp -> return notSetUp()
                is PeopleResult.Failed -> return fail(result.problem)
            }
            people += page.people
            val next = page.nextCursor
            // A server that keeps handing out the same cursor must not keep the app asking for ever.
            if (next != null && (next == cursor || ++pages >= MAX_PAGES)) return fail(Problem.ServerFailed)
            cursor = next
        } while (cursor != null)
        mutableState.update { it.copy(phase = PeoplePhase.Ready, status = status, people = people, problem = null) }
        return when {
            status.state == "working" -> pollMillis
            // The models are on their way: the progress is asked for often. When the download failed, an administrator may
            // start it again from another phone, so it is asked for now and then.
            status.state == "preparing" -> if (status.models.state == "downloading") downloadPollMillis else pollMillis
            else -> null
        }
    }

    private fun notSetUp(): Long? {
        mutableState.update { it.copy(phase = PeoplePhase.NotSetUp) }
        return null
    }

    private fun fail(problem: Problem): Long? {
        mutableState.update { it.copy(phase = PeoplePhase.Failed, problem = problem) }
        return null
    }

    private companion object {
        const val MAX_PAGES = 200
    }
}

data class PersonPhotosState(
    val loading: Boolean = true,
    /** Newest first. After a failure these are the photos that came before it. */
    val photos: List<Photo> = emptyList(),
    val problem: Problem? = null,
)

/** The photos that one person is in, for the page of a person: read page by page, and shown as the pages come. */
class PersonPhotosController(
    private val source: PeopleSource,
    private val personId: String,
    private val scope: CoroutineScope,
) {
    private val mutableState = MutableStateFlow(PersonPhotosState())
    private var job: Job? = null

    val state: StateFlow<PersonPhotosState> = mutableState.asStateFlow()

    fun start() {
        if (job?.isActive == true) return
        job = scope.launch { load() }
    }

    fun retry() {
        stop()
        start()
    }

    fun stop() {
        job?.cancel()
        job = null
    }

    private suspend fun load() {
        mutableState.update { it.copy(loading = true, problem = null) }
        var cursor: String? = null
        var first = true
        var pages = 0
        do {
            val page = when (val result = source.personPhotos(personId, cursor)) {
                is PeopleResult.Ok -> result.value
                PeopleResult.NotSetUp -> return failed(Problem.PhotoPackMissing)
                is PeopleResult.Failed -> return failed(result.problem)
            }
            mutableState.update { it.copy(photos = if (first) page.photos else it.photos + page.photos) }
            first = false
            val next = page.nextCursor
            if (next != null && (next == cursor || ++pages >= MAX_PAGES)) return failed(Problem.ServerFailed)
            cursor = next
        } while (cursor != null)
        mutableState.update { it.copy(loading = false, problem = null) }
    }

    private fun failed(problem: Problem) {
        mutableState.update { it.copy(loading = false, problem = problem) }
    }

    private companion object {
        const val MAX_PAGES = 200
    }
}
