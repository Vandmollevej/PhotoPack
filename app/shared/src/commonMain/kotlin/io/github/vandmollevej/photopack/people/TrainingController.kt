package io.github.vandmollevej.photopack.people

import io.github.vandmollevej.photopack.net.NameSuggestion
import io.github.vandmollevej.photopack.net.PeopleResult
import io.github.vandmollevej.photopack.net.Problem
import io.github.vandmollevej.photopack.net.TrainingItem
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

enum class TrainingPhase {
    /** Asking the server. */
    Loading,

    /** A group of faces is shown, and the user is asked who it is. */
    Asking,

    /** There is nothing left to ask about. */
    Finished,

    /** Face recognition is switched off. */
    Off,

    /** The server has no face models. */
    NotSetUp,

    /** The server could not be asked: [TrainingState.problem] says why. */
    Failed,
}

data class TrainingState(
    val phase: TrainingPhase = TrainingPhase.Loading,
    /** The group of faces that is asked about. */
    val item: TrainingItem? = null,
    /** How many other groups are waiting after this one (at least this many; the server gives the next few). */
    val waiting: Int = 0,
    /** An answer is on its way to the server. */
    val busy: Boolean = false,
    val problem: Problem? = null,
    /** What the server said was wrong with the last answer, in its own words. */
    val message: String? = null,
)

/**
 * Face training (requirements R24 and R47): the groups of faces that nobody has named are shown one at a time, and the user
 * says who it is. Every answer goes to the server, which learns from it (joins the groups that look like the person, and
 * remembers a "no"), and then the next group is asked for. Asking the server again after every answer is on purpose: the
 * answer may have joined some of the groups that were waiting, and those must not be asked about.
 */
class TrainingController(
    private val source: PeopleSource,
    private val scope: CoroutineScope,
) {
    private val mutableState = MutableStateFlow(TrainingState())
    private var job: Job? = null

    val state: StateFlow<TrainingState> = mutableState.asStateFlow()

    fun start() {
        if (job?.isActive == true) return
        job = scope.launch { first() }
    }

    fun retry() {
        stop()
        mutableState.update { TrainingState() }
        start()
    }

    fun stop() {
        job?.cancel()
        job = null
    }

    private suspend fun first() {
        when (val status = source.status()) {
            is PeopleResult.Ok -> if (!status.value.enabled) {
                mutableState.update { it.copy(phase = TrainingPhase.Off) }
                return
            }
            PeopleResult.NotSetUp -> {
                mutableState.update { it.copy(phase = TrainingPhase.NotSetUp) }
                return
            }
            is PeopleResult.Failed -> return fail(status.problem)
        }
        reload()
    }

    /** Asks the server for the next groups, and shows the first. */
    private suspend fun reload() {
        when (val result = source.training(QUEUE)) {
            is PeopleResult.Ok -> {
                val first = result.value.firstOrNull()
                mutableState.update {
                    it.copy(
                        phase = if (first == null) TrainingPhase.Finished else TrainingPhase.Asking,
                        item = first,
                        waiting = (result.value.size - 1).coerceAtLeast(0),
                        busy = false,
                        problem = null,
                    )
                }
            }
            PeopleResult.NotSetUp -> mutableState.update { it.copy(phase = TrainingPhase.NotSetUp, busy = false) }
            is PeopleResult.Failed -> fail(result.problem)
        }
    }

    private fun fail(problem: Problem) {
        mutableState.update { it.copy(phase = TrainingPhase.Failed, problem = problem, busy = false) }
    }

    /**
     * Runs one answer for the group that is shown. Whatever the server says, the next group is asked for afterwards (the
     * group may be gone, joined with another by the answer of somebody else), unless the server could not be reached at
     * all: then the group stays, and the problem is said.
     */
    private fun answer(send: suspend (TrainingItem) -> PeopleResult<*>) {
        val current = mutableState.value
        val item = current.item ?: return
        if (current.busy || current.phase != TrainingPhase.Asking) return
        mutableState.update { it.copy(busy = true, message = null, problem = null) }
        scope.launch {
            when (val result = send(item)) {
                is PeopleResult.Ok -> reload()
                PeopleResult.NotSetUp -> mutableState.update { it.copy(phase = TrainingPhase.NotSetUp, busy = false) }
                is PeopleResult.Failed -> {
                    if (result.problem == Problem.Unreachable || result.problem == Problem.SessionEnded) {
                        mutableState.update { it.copy(busy = false, problem = result.problem) }
                    } else {
                        mutableState.update { it.copy(message = result.message, problem = if (result.message == null) result.problem else null) }
                        reload()
                    }
                }
            }
        }
    }

    /** "This is [text]": names the group. A name that exists joins the group with that person. */
    fun name(text: String) {
        val clean = text.trim()
        if (clean.isEmpty()) return
        answer { item ->
            val result = source.name(item.personId, clean)
            if (result is PeopleResult.Ok) {
                // Naming it something else than what was suggested says that it is not those people.
                item.suggestions.filter { it.personId != result.value.personId }.forEach { source.reject(item.personId, it.personId) }
            }
            result
        }
    }

    /** "Yes, this is [suggestion]": the group is joined with that person. */
    fun accept(suggestion: NameSuggestion) = answer { item -> source.merge(item.personId, suggestion.personId) }

    /** "No, this is not [suggestion]": the suggestion goes, and the group is not suggested that person again. */
    fun refuse(suggestion: NameSuggestion) {
        val current = mutableState.value
        val item = current.item ?: return
        if (current.busy || item.suggestions.none { it.personId == suggestion.personId }) return
        mutableState.update { s ->
            s.copy(item = item.copy(suggestions = item.suggestions.filter { it.personId != suggestion.personId }), message = null)
        }
        scope.launch { source.reject(item.personId, suggestion.personId) }
    }

    /** "This face is not the same person as the rest": it leaves the group, and the group is asked about again without it. */
    fun takeOut(faceId: String) = answer { source.unassign(faceId) }

    /** "I do not know": the group is left alone for a day. */
    fun skip() = answer { item -> source.skip(item.personId) }

    /** "This is not a face": the clearest face of the group is no longer asked about or shown. */
    fun notAFace() = answer { item ->
        val face = item.faceIds.firstOrNull()
        if (face == null) source.skip(item.personId) else source.ignore(face)
    }

    private companion object {
        /** How many groups are asked for at a time. */
        const val QUEUE = 5
    }
}
