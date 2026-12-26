package io.github.vandmollevej.photopack.people

import io.github.vandmollevej.photopack.net.FaceModels
import io.github.vandmollevej.photopack.net.FacePage
import io.github.vandmollevej.photopack.net.NameResult
import io.github.vandmollevej.photopack.net.NameSuggestion
import io.github.vandmollevej.photopack.net.PeoplePage
import io.github.vandmollevej.photopack.net.PeopleResult
import io.github.vandmollevej.photopack.net.PeopleStatus
import io.github.vandmollevej.photopack.net.Person
import io.github.vandmollevej.photopack.net.PhotoPage
import io.github.vandmollevej.photopack.net.ThumbnailResult
import io.github.vandmollevej.photopack.net.TrainingItem
import kotlinx.coroutines.CompletableDeferred

// Everything here is made up: no real name, face or picture.

internal fun statusOf(
    enabled: Boolean = true,
    state: String = "idle",
    total: Int = 0,
    done: Int = 0,
    faces: Int = 0,
    canSetUp: Boolean = false,
    models: FaceModels = FaceModels.Ready,
) = PeopleStatus(enabled, state, total, done, faces, photosWithFaces = faces, canSetUp = canSetUp, models = models)

/** The face models of a made-up server: [doneMb] of 39 MB have come. */
internal fun modelsOf(state: String, doneMb: Int = 0, error: String? = null) = FaceModels(state, doneMb * 1_000_000, 39_000_000, error)

internal fun person(id: String, name: String?, photos: Int = 3) = Person(id, name, faces = photos, photos = photos, coverFaceId = "face-$id")

internal fun group(id: String, faces: List<String> = listOf("$id-1", "$id-2"), photos: Int = 4, suggestions: List<Pair<String, String>> = emptyList()) =
    TrainingItem(id, faces, faces.size, photos, suggestions.map { (pid, name) -> NameSuggestion(pid, name, 0.5) })

/** A made-up PhotoPack: every answer can be set, and every call is written down in [calls]. */
internal class FakeSource : PeopleSource {
    val calls = mutableListOf<String>()

    var statusReply: () -> PeopleResult<PeopleStatus> = { PeopleResult.Ok(statusOf()) }
    var peopleReply: (String?) -> PeopleResult<PeoplePage> = { PeopleResult.Ok(PeoplePage(emptyList(), null)) }
    var photosReply: (String, String?) -> PeopleResult<PhotoPage> = { _, _ -> PeopleResult.Ok(PhotoPage(emptyList(), null)) }
    var facesReply: (String, String?) -> PeopleResult<FacePage> = { _, _ -> PeopleResult.Ok(FacePage(emptyList(), null)) }
    var switchOnReply: () -> PeopleResult<Unit> = { PeopleResult.Ok(Unit) }
    var retryModelsReply: () -> PeopleResult<Unit> = { PeopleResult.Ok(Unit) }
    var nameReply: (String, String) -> PeopleResult<NameResult> = { id, _ -> PeopleResult.Ok(NameResult(id, null)) }
    var answerReply: () -> PeopleResult<Unit> = { PeopleResult.Ok(Unit) }
    var cropReply: (String) -> ThumbnailResult = { ThumbnailResult.Bytes(it.encodeToByteArray()) }

    /** The groups that are waiting. An answer takes the first one away, as the server does when a group is named. */
    var queue = mutableListOf<TrainingItem>()
    var trainingReply: (() -> PeopleResult<List<TrainingItem>>)? = null

    /** When set, an answer that joins groups waits for it, so a test can ask twice while the first is on its way. */
    var gate: CompletableDeferred<Unit>? = null

    override suspend fun status(): PeopleResult<PeopleStatus> {
        calls += "status"
        return statusReply()
    }

    override suspend fun people(cursor: String?): PeopleResult<PeoplePage> {
        calls += "people:${cursor.orEmpty()}"
        return peopleReply(cursor)
    }

    override suspend fun personPhotos(personId: String, cursor: String?): PeopleResult<PhotoPage> {
        calls += "photos:$personId:${cursor.orEmpty()}"
        return photosReply(personId, cursor)
    }

    override suspend fun personFaces(personId: String, cursor: String?): PeopleResult<FacePage> {
        calls += "faces:$personId:${cursor.orEmpty()}"
        return facesReply(personId, cursor)
    }

    override suspend fun training(limit: Int): PeopleResult<List<TrainingItem>> {
        calls += "training:$limit"
        return trainingReply?.invoke() ?: PeopleResult.Ok(queue.take(limit))
    }

    override suspend fun name(groupId: String, name: String): PeopleResult<NameResult> {
        calls += "name:$groupId:$name"
        val reply = nameReply(groupId, name)
        if (reply is PeopleResult.Ok) queue.removeAll { it.personId == groupId }
        return reply
    }

    override suspend fun merge(groupId: String, intoId: String): PeopleResult<Unit> {
        calls += "merge:$groupId:$intoId"
        gate?.await()
        val reply = answerReply()
        if (reply is PeopleResult.Ok) queue.removeAll { it.personId == groupId }
        return reply
    }

    override suspend fun reject(groupId: String, notPersonId: String): PeopleResult<Unit> {
        calls += "reject:$groupId:$notPersonId"
        return PeopleResult.Ok(Unit)
    }

    override suspend fun skip(groupId: String): PeopleResult<Unit> {
        calls += "skip:$groupId"
        val reply = answerReply()
        if (reply is PeopleResult.Ok) queue.removeAll { it.personId == groupId }
        return reply
    }

    override suspend fun unassign(faceId: String): PeopleResult<Unit> {
        calls += "unassign:$faceId"
        val reply = answerReply()
        if (reply is PeopleResult.Ok) {
            // The face leaves its group, and the group goes on without it.
            queue = queue.map { it.copy(faceIds = it.faceIds - faceId, faces = it.faces - (if (faceId in it.faceIds) 1 else 0)) }.toMutableList()
        }
        return reply
    }

    override suspend fun ignore(faceId: String): PeopleResult<Unit> {
        calls += "ignore:$faceId"
        val reply = answerReply()
        if (reply is PeopleResult.Ok) queue.removeAll { faceId in it.faceIds }
        return reply
    }

    override suspend fun switchOn(): PeopleResult<Unit> {
        calls += "switchOn"
        return switchOnReply()
    }

    override suspend fun retryModels(): PeopleResult<Unit> {
        calls += "retryModels"
        return retryModelsReply()
    }

    override suspend fun faceCrop(faceId: String): ThumbnailResult {
        calls += "crop:$faceId"
        return cropReply(faceId)
    }
}
