package io.github.vandmollevej.photopack.people

import io.github.vandmollevej.photopack.net.FacePage
import io.github.vandmollevej.photopack.net.NameResult
import io.github.vandmollevej.photopack.net.PeoplePage
import io.github.vandmollevej.photopack.net.PeopleResult
import io.github.vandmollevej.photopack.net.PeopleStatus
import io.github.vandmollevej.photopack.net.PhotoPackApi
import io.github.vandmollevej.photopack.net.PhotoPage
import io.github.vandmollevej.photopack.net.ThumbnailResult
import io.github.vandmollevej.photopack.net.TrainingItem
import io.github.vandmollevej.photopack.net.faceCrop
import io.github.vandmollevej.photopack.net.ignoreFace
import io.github.vandmollevej.photopack.net.mergeGroup
import io.github.vandmollevej.photopack.net.nameGroup
import io.github.vandmollevej.photopack.net.people
import io.github.vandmollevej.photopack.net.personFaces
import io.github.vandmollevej.photopack.net.peopleStatus
import io.github.vandmollevej.photopack.net.personPhotos
import io.github.vandmollevej.photopack.net.rejectGroup
import io.github.vandmollevej.photopack.net.retryFaceModels
import io.github.vandmollevej.photopack.net.skipGroup
import io.github.vandmollevej.photopack.net.switchOnFaces
import io.github.vandmollevej.photopack.net.trainingNext
import io.github.vandmollevej.photopack.net.unassignFace

/**
 * Where the screens of People and Face training get their answers. [ApiPeopleSource] asks the PhotoPack server; the tests
 * use a made-up one. Every answer is only about what the logged-in user may see (the server sees to that).
 */
interface PeopleSource {
    suspend fun status(): PeopleResult<PeopleStatus>

    suspend fun people(cursor: String?): PeopleResult<PeoplePage>

    suspend fun personPhotos(personId: String, cursor: String?): PeopleResult<PhotoPage>

    suspend fun personFaces(personId: String, cursor: String?): PeopleResult<FacePage>

    suspend fun training(limit: Int): PeopleResult<List<TrainingItem>>

    suspend fun name(groupId: String, name: String): PeopleResult<NameResult>

    suspend fun merge(groupId: String, intoId: String): PeopleResult<Unit>

    suspend fun reject(groupId: String, notPersonId: String): PeopleResult<Unit>

    suspend fun skip(groupId: String): PeopleResult<Unit>

    suspend fun unassign(faceId: String): PeopleResult<Unit>

    suspend fun ignore(faceId: String): PeopleResult<Unit>

    /** Switches face recognition on for every folder (administrators only). The first time, the server downloads the face models. */
    suspend fun switchOn(): PeopleResult<Unit>

    /** Asks the server to download the face models again after a failed download (administrators only). */
    suspend fun retryModels(): PeopleResult<Unit>

    suspend fun faceCrop(faceId: String): ThumbnailResult
}

/** The PhotoPack server as a [PeopleSource]. */
class ApiPeopleSource(private val api: PhotoPackApi) : PeopleSource {
    override suspend fun status() = api.peopleStatus()

    override suspend fun people(cursor: String?) = api.people(cursor)

    override suspend fun personPhotos(personId: String, cursor: String?) = api.personPhotos(personId, cursor)

    override suspend fun personFaces(personId: String, cursor: String?) = api.personFaces(personId, cursor)

    override suspend fun training(limit: Int) = api.trainingNext(limit)

    override suspend fun name(groupId: String, name: String) = api.nameGroup(groupId, name)

    override suspend fun merge(groupId: String, intoId: String) = api.mergeGroup(groupId, intoId)

    override suspend fun reject(groupId: String, notPersonId: String) = api.rejectGroup(groupId, notPersonId)

    override suspend fun skip(groupId: String) = api.skipGroup(groupId)

    override suspend fun unassign(faceId: String) = api.unassignFace(faceId)

    override suspend fun ignore(faceId: String) = api.ignoreFace(faceId)

    override suspend fun switchOn(): PeopleResult<Unit> = when (val r = api.switchOnFaces()) {
        is PeopleResult.Ok -> PeopleResult.Ok(Unit)
        PeopleResult.NotSetUp -> PeopleResult.NotSetUp
        is PeopleResult.Failed -> r
    }

    override suspend fun retryModels(): PeopleResult<Unit> = when (val r = api.retryFaceModels()) {
        is PeopleResult.Ok -> PeopleResult.Ok(Unit)
        PeopleResult.NotSetUp -> PeopleResult.NotSetUp
        is PeopleResult.Failed -> r
    }

    override suspend fun faceCrop(faceId: String) = api.faceCrop(faceId)
}
