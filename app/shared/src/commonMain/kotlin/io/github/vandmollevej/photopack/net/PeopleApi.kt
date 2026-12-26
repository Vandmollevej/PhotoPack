package io.github.vandmollevej.photopack.net

import io.ktor.http.HttpMethod
import io.ktor.http.encodeURLPathPart
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.doubleOrNull

// People and Face training (requirement R47): the part of the PhotoPack API that finds people in the photos. The server
// answers only from the folders that the logged-in user may read in DSM, so nothing here has to check that.

/** A person, or a group of faces that nobody has named yet ([name] is then null). The counts are those of what the user may see. */
data class Person(val id: String, val name: String?, val faces: Int, val photos: Int, val coverFaceId: String?)

data class PeoplePage(val people: List<Person>, val nextCursor: String?)

/**
 * How far the two face models are. The PhotoPack package does not carry them (it has to stay small): the server downloads them
 * once, the first time an administrator switches face recognition on. [state] is ready, missing, downloading or failed;
 * [doneBytes] of [totalBytes] have come; [error] is why the last try did not work, in the server's own plain words.
 */
data class FaceModels(val state: String, val doneBytes: Int, val totalBytes: Int, val error: String? = null) {
    companion object {
        /** What an older server, which does not say anything about its models, is taken to have. */
        val Ready = FaceModels(state = "ready", doneBytes = 0, totalBytes = 0)
    }
}

/**
 * Whether face recognition is on, and how far the reading of the photos has come. [state] is off, paused, preparing (it is
 * on, but the models are not here yet: see [models]), working or idle.
 */
data class PeopleStatus(
    val enabled: Boolean,
    val state: String,
    val photosTotal: Int,
    val photosDone: Int,
    val faces: Int,
    val photosWithFaces: Int,
    val canSetUp: Boolean,
    val models: FaceModels = FaceModels.Ready,
)

/** A named person that a group of faces looks like. */
data class NameSuggestion(val personId: String, val name: String, val similarity: Double)

/** A group of faces that nobody has named, to ask the user about: up to five of its faces, and who it may be. */
data class TrainingItem(
    val personId: String,
    val faceIds: List<String>,
    val faces: Int,
    val photos: Int,
    val suggestions: List<NameSuggestion>,
)

/** One face of a person, as the user sees it. [confirmed] means that a user has said that the face is this person. */
data class FaceRef(val id: String, val photoId: String, val confirmed: Boolean)

data class FacePage(val faces: List<FaceRef>, val nextCursor: String?)

/** What naming did. [mergedInto] is set when a person with that name already existed and the two became one. */
data class NameResult(val personId: String, val mergedInto: String?)

data class FaceFolder(val folderId: String, val name: String, val mode: String, val photosTotal: Int, val photosDone: Int)

/** The settings of face recognition, which only an administrator may read and change. */
data class FaceSettings(
    val enabled: Boolean,
    val paused: Boolean,
    val state: String,
    val folders: List<FaceFolder>,
    val models: FaceModels = FaceModels.Ready,
)

/** The answer to a request about people. */
sealed interface PeopleResult<out T> {
    data class Ok<T>(val value: T) : PeopleResult<T>

    /** Face recognition could not be started on the server (it says so with a 503), so it is not available on it. */
    data object NotSetUp : PeopleResult<Nothing>

    /** [message] is what the server said was wrong with the request (a name that is not valid, for example), when it said so. */
    data class Failed(val problem: Problem, val message: String? = null) : PeopleResult<Nothing>
}

private fun parsePerson(e: JsonElement): Person? {
    val o = e as? JsonObject ?: return null
    return Person(
        id = o["id"].asText() ?: return null,
        name = o["name"].asText()?.takeIf { it.isNotBlank() },
        faces = o["faces"].asInt() ?: 0,
        photos = o["photos"].asInt() ?: 0,
        coverFaceId = o["cover_face_id"].asText(),
    )
}

private fun JsonElement?.asIds(): List<String> = (this as? JsonArray)?.mapNotNull { it.asText() }.orEmpty()

private fun parseModels(e: JsonElement?): FaceModels {
    val o = e as? JsonObject ?: return FaceModels.Ready // an older server does not say, and has the models in its package
    return FaceModels(
        state = o["state"].asText() ?: "ready",
        doneBytes = o["done"].asInt() ?: 0,
        totalBytes = o["total"].asInt() ?: 0,
        error = o["error"].asText()?.takeIf { it.isNotBlank() },
    )
}

private fun parseStatus(e: JsonElement?): PeopleStatus? {
    val o = e as? JsonObject ?: return null
    return PeopleStatus(
        enabled = o["enabled"].asBool() ?: return null,
        state = o["state"].asText() ?: "off",
        photosTotal = o["photos_total"].asInt() ?: 0,
        photosDone = o["photos_done"].asInt() ?: 0,
        faces = o["faces"].asInt() ?: 0,
        photosWithFaces = o["photos_with_faces"].asInt() ?: 0,
        canSetUp = o["can_set_up"].asBool() == true,
        models = parseModels(o["models"]),
    )
}

private fun parseTraining(e: JsonElement): TrainingItem? {
    val o = e as? JsonObject ?: return null
    val suggestions = (o["suggestions"] as? JsonArray).orEmpty().mapNotNull { s ->
        val so = s as? JsonObject ?: return@mapNotNull null
        NameSuggestion(
            personId = so["person_id"].asText() ?: return@mapNotNull null,
            name = so["name"].asText().orEmpty(),
            similarity = (so["similarity"] as? JsonPrimitive)?.doubleOrNull ?: 0.0,
        )
    }
    return TrainingItem(
        personId = o["person_id"].asText() ?: return null,
        faceIds = o["face_ids"].asIds(),
        faces = o["faces"].asInt() ?: 0,
        photos = o["photos"].asInt() ?: 0,
        suggestions = suggestions,
    )
}

private fun parseSettings(e: JsonElement?): FaceSettings? {
    val o = e as? JsonObject ?: return null
    val folders = (o["folders"] as? JsonArray).orEmpty().mapNotNull { f ->
        val fo = f as? JsonObject ?: return@mapNotNull null
        FaceFolder(
            folderId = fo["folder_id"].asText() ?: return@mapNotNull null,
            name = fo["name"].asText().orEmpty(),
            mode = fo["mode"].asText() ?: "off",
            photosTotal = fo["photos_total"].asInt() ?: 0,
            photosDone = fo["photos_done"].asInt() ?: 0,
        )
    }
    return FaceSettings(
        enabled = o["enabled"].asBool() ?: return null,
        paused = o["paused"].asBool() == true,
        state = o["state"].asText() ?: "off",
        folders = folders,
        models = parseModels(o["models"]),
    )
}

private suspend fun <T> PhotoPackApi.peopleCall(
    method: HttpMethod,
    path: String,
    query: List<Pair<String, String>> = emptyList(),
    body: JsonObject? = null,
    read: (JsonElement?) -> T?,
): PeopleResult<T> {
    val (status, bytes) = send(method, path, query, body?.toString()) ?: return PeopleResult.Failed(Problem.Unreachable)
    val json = try {
        Json.parseToJsonElement(bytes.decodeToString())
    } catch (e: IllegalArgumentException) {
        null // no body, or not JSON
    }
    if (status !in 200..299) {
        val message = (json as? JsonObject)?.get("error").asText()
        // PhotoPack says that it has no face models: not a login problem, although it is answered 503 too.
        if (status == 503 && message != null && message.contains("face recognition")) return PeopleResult.NotSetUp
        // 400, 403, 404 and 409 with a sentence are PhotoPack saying no to this request.
        if (message != null && status in listOf(400, 403, 404, 409)) return PeopleResult.Failed(Problem.Unexpected, message)
        return PeopleResult.Failed(problemForStatus(status) ?: Problem.Unexpected)
    }
    return read(json)?.let { PeopleResult.Ok(it) } ?: PeopleResult.Failed(Problem.ServerVersion)
}

/** Whether face recognition is on, and how far it has come, as far as the folders of the user go. */
suspend fun PhotoPackApi.peopleStatus(): PeopleResult<PeopleStatus> =
    peopleCall(HttpMethod.Get, "/people/status") { e -> parseStatus(e) }

/**
 * One page of people: the people with a name first, then groups of faces that nobody has named and that hold at least
 * [minPhotos] photos. [cursor] is the `nextCursor` of the page before.
 */
suspend fun PhotoPackApi.people(cursor: String?, limit: Int = 100, minPhotos: Int = 3): PeopleResult<PeoplePage> =
    peopleCall(
        HttpMethod.Get,
        "/people",
        listOfNotNull("limit" to limit.toString(), "min_photos" to minPhotos.toString(), cursor?.let { "cursor" to it }),
    ) { e ->
        val o = e as? JsonObject ?: return@peopleCall null
        val items = o["items"] as? JsonArray ?: return@peopleCall null
        PeoplePage(items.mapNotNull(::parsePerson), o["next_cursor"].asText()?.takeIf { it.isNotEmpty() })
    }

/** One page of the photos that a person is in, newest first. */
suspend fun PhotoPackApi.personPhotos(personId: String, cursor: String?, limit: Int = 100): PeopleResult<PhotoPage> =
    peopleCall(
        HttpMethod.Get,
        "/people/${personId.encodeURLPathPart()}/photos",
        listOfNotNull("limit" to limit.toString(), cursor?.let { "cursor" to it }),
    ) { e ->
        val o = e as? JsonObject ?: return@peopleCall null
        val items = o["items"] as? JsonArray ?: return@peopleCall null
        PhotoPage(items.mapNotNull(::parsePhoto), o["next_cursor"].asText()?.takeIf { it.isNotEmpty() })
    }

/** One page of the faces of a person that the user may see, the confirmed and the clearest first. */
suspend fun PhotoPackApi.personFaces(personId: String, cursor: String?, limit: Int = 100): PeopleResult<FacePage> =
    peopleCall(
        HttpMethod.Get,
        "/people/${personId.encodeURLPathPart()}/faces",
        listOfNotNull("limit" to limit.toString(), cursor?.let { "cursor" to it }),
    ) { e ->
        val o = e as? JsonObject ?: return@peopleCall null
        val items = o["items"] as? JsonArray ?: return@peopleCall null
        val faces = items.mapNotNull { item ->
            val f = item as? JsonObject ?: return@mapNotNull null
            FaceRef(f["id"].asText() ?: return@mapNotNull null, f["photo_id"].asText().orEmpty(), f["confirmed"].asBool() == true)
        }
        FacePage(faces, o["next_cursor"].asText()?.takeIf { it.isNotEmpty() })
    }

/** The next groups of faces to ask the user about, the biggest first. */
suspend fun PhotoPackApi.trainingNext(limit: Int = 5): PeopleResult<List<TrainingItem>> =
    peopleCall(HttpMethod.Get, "/people/training/next", listOf("limit" to limit.toString())) { e ->
        ((e as? JsonObject)?.get("items") as? JsonArray)?.mapNotNull(::parseTraining)
    }

/** Gives a group of faces (or a person) a name. When a person with that name exists, the two become one. */
suspend fun PhotoPackApi.nameGroup(personId: String, name: String): PeopleResult<NameResult> =
    peopleCall(
        HttpMethod.Post,
        "/people/${personId.encodeURLPathPart()}/name",
        body = buildJsonObject { put("name", JsonPrimitive(name)) },
    ) { e ->
        val o = e as? JsonObject ?: return@peopleCall null
        NameResult(o["person_id"].asText() ?: return@peopleCall null, o["merged_into"].asText())
    }

/** Says that a group of faces is the same person as [intoId]. */
suspend fun PhotoPackApi.mergeGroup(personId: String, intoId: String): PeopleResult<Unit> =
    peopleCall(
        HttpMethod.Post,
        "/people/${personId.encodeURLPathPart()}/merge",
        body = buildJsonObject { put("into", JsonPrimitive(intoId)) },
    ) { }

/** Says that a group of faces is not [notPersonId]. */
suspend fun PhotoPackApi.rejectGroup(personId: String, notPersonId: String): PeopleResult<Unit> =
    peopleCall(
        HttpMethod.Post,
        "/people/${personId.encodeURLPathPart()}/reject",
        body = buildJsonObject { put("person_id", JsonPrimitive(notPersonId)) },
    ) { }

/** Leaves a group of faces alone for a day. */
suspend fun PhotoPackApi.skipGroup(personId: String): PeopleResult<Unit> =
    peopleCall(HttpMethod.Post, "/people/${personId.encodeURLPathPart()}/skip") { }

/** Says that a face is not the person that it is placed in. */
suspend fun PhotoPackApi.unassignFace(faceId: String): PeopleResult<Unit> =
    peopleCall(HttpMethod.Post, "/faces/${faceId.encodeURLPathPart()}/unassign") { }

/** Says that this is not a face. */
suspend fun PhotoPackApi.ignoreFace(faceId: String): PeopleResult<Unit> =
    peopleCall(HttpMethod.Post, "/faces/${faceId.encodeURLPathPart()}/ignore") { }

/** The small picture of a face, or none (the face is not there for this user, or its picture is gone). */
suspend fun PhotoPackApi.faceCrop(faceId: String): ThumbnailResult {
    val (status, bytes) = send(HttpMethod.Get, "/faces/${faceId.encodeURLPathPart()}/crop") ?: return ThumbnailResult.Failed(Problem.Unreachable)
    return when {
        status == 200 && bytes.isNotEmpty() -> ThumbnailResult.Bytes(bytes)
        status == 200 || status == 404 -> ThumbnailResult.None
        else -> ThumbnailResult.Failed(problemForStatus(status) ?: Problem.Unexpected)
    }
}

/** The settings of face recognition (administrators only). */
suspend fun PhotoPackApi.faceSettings(): PeopleResult<FaceSettings> =
    peopleCall(HttpMethod.Get, "/admin/people") { e -> parseSettings(e) }

/**
 * Switches face recognition on for every folder, with the people shared between them (administrators only). The first time,
 * the server starts to download the face models.
 */
suspend fun PhotoPackApi.switchOnFaces(): PeopleResult<FaceSettings> =
    peopleCall(
        HttpMethod.Put,
        "/admin/people",
        body = buildJsonObject {
            put("enabled", JsonPrimitive(true))
            put("all_folders", JsonPrimitive("global"))
        },
    ) { e -> parseSettings(e) }

/**
 * Asks the server to download the face models again, after the download failed (administrators only). It is "on" once more
 * and nothing else: the modes of the folders are left as they are.
 */
suspend fun PhotoPackApi.retryFaceModels(): PeopleResult<FaceSettings> =
    peopleCall(
        HttpMethod.Put,
        "/admin/people",
        body = buildJsonObject { put("enabled", JsonPrimitive(true)) },
    ) { e -> parseSettings(e) }
