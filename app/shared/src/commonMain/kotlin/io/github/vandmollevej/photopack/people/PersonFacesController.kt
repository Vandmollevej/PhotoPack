package io.github.vandmollevej.photopack.people

import io.github.vandmollevej.photopack.net.FaceRef
import io.github.vandmollevej.photopack.net.NameResult
import io.github.vandmollevej.photopack.net.PeopleResult
import io.github.vandmollevej.photopack.net.Problem
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class PersonFacesState(
    val loading: Boolean = true,
    /** The faces of the person that the user may see, the confirmed and the clearest first. */
    val faces: List<FaceRef> = emptyList(),
    val problem: Problem? = null,
    /** What the server said was wrong with the last answer, in its own words. */
    val message: String? = null,
    /** An answer is on its way to the server. */
    val busy: Boolean = false,
    /** Set when the person was given a new name: the person may now be another one (a person with that name was joined). */
    val renamed: NameResult? = null,
)

/**
 * The faces of one person, so that a wrong one can be taken out (requirement R47: the user corrects), and the person can be
 * given another name. A name that another person already has joins the two, which is how two people that are the same are
 * made one.
 */
class PersonFacesController(
    private val source: PeopleSource,
    private val personId: String,
    private val scope: CoroutineScope,
) {
    private val mutableState = MutableStateFlow(PersonFacesState())
    private var job: Job? = null

    val state: StateFlow<PersonFacesState> = mutableState.asStateFlow()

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
        val all = mutableListOf<FaceRef>()
        var cursor: String? = null
        var pages = 0
        do {
            val page = when (val result = source.personFaces(personId, cursor)) {
                is PeopleResult.Ok -> result.value
                PeopleResult.NotSetUp -> return failed(Problem.PhotoPackMissing)
                is PeopleResult.Failed -> return failed(result.problem)
            }
            all += page.faces
            val next = page.nextCursor
            if (next != null && (next == cursor || ++pages >= MAX_PAGES)) return failed(Problem.ServerFailed)
            cursor = next
        } while (cursor != null)
        mutableState.update { it.copy(loading = false, faces = all, problem = null, busy = false) }
    }

    private fun failed(problem: Problem) {
        mutableState.update { it.copy(loading = false, problem = problem, busy = false) }
    }

    /** "This face is not this person": it leaves the person, and the list is read again. */
    fun takeOut(faceId: String) = answer { source.unassign(faceId) }

    /** "This is not a face": it is gone from every list, and the list is read again. */
    fun notAFace(faceId: String) = answer { source.ignore(faceId) }

    private fun answer(send: suspend () -> PeopleResult<*>) {
        if (mutableState.value.busy) return
        mutableState.update { it.copy(busy = true, message = null) }
        scope.launch {
            when (val result = send()) {
                is PeopleResult.Ok -> load()
                PeopleResult.NotSetUp -> failed(Problem.PhotoPackMissing)
                is PeopleResult.Failed -> {
                    mutableState.update { it.copy(busy = false, message = result.message, problem = if (result.message == null) result.problem else it.problem) }
                }
            }
        }
    }

    /** Gives the person another name. [PersonFacesState.renamed] is set when it is done. */
    fun rename(text: String) {
        val clean = text.trim()
        if (clean.isEmpty() || mutableState.value.busy) return
        mutableState.update { it.copy(busy = true, message = null) }
        scope.launch {
            when (val result = source.name(personId, clean)) {
                is PeopleResult.Ok -> mutableState.update { it.copy(busy = false, renamed = result.value) }
                PeopleResult.NotSetUp -> failed(Problem.PhotoPackMissing)
                is PeopleResult.Failed -> mutableState.update { it.copy(busy = false, message = result.message, problem = if (result.message == null) result.problem else it.problem) }
            }
        }
    }

    private companion object {
        const val MAX_PAGES = 200
    }
}
