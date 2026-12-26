package io.github.vandmollevej.photopack.net

import io.ktor.http.HttpMethod
import io.ktor.http.encodeURLPathPart
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject

/** A share as the server describes it. [url] is only there in the answer that made a link. */
data class Share(
    val id: String,
    val kind: String,
    val title: String,
    val itemCount: Int,
    val url: String?,
    val expiresAt: String,
    val live: Boolean,
    val deadReason: String?,
    val passwordProtected: Boolean,
    val recipients: List<String>,
    val userIds: List<String>,
    val groups: List<String>,
    val ownerName: String,
    val downloads: Int,
)

/** What is to be shared and how. Exactly one of [folderId] and [photoIds] is given. */
data class NewShare(
    val kind: String,
    val folderId: String? = null,
    val photoIds: List<String> = emptyList(),
    val expiresInHours: Int,
    val password: String = "",
    val oneTime: Boolean = false,
    val recipients: List<String> = emptyList(),
    val userIds: List<String> = emptyList(),
    val group: String? = null,
)

data class FolderGrant(val folderId: String, val name: String, val users: List<String>, val groups: List<String>)

data class SharingSettings(val publicUrl: String, val folders: List<FolderGrant>)

/** The answer to a request of sharing. [message] is what the server said was wrong, when it said so. */
sealed interface SharingResult<out T> {
    data class Ok<T>(val value: T) : SharingResult<T>

    data class Failed(val problem: Problem, val message: String? = null) : SharingResult<Nothing>
}

/** The names typed into one field, separated by commas. */
fun splitNames(text: String): List<String> = text.split(',').map { it.trim() }.filter { it.isNotEmpty() }.distinct()

private fun names(values: List<String>) = JsonArray(values.map { JsonPrimitive(it) })

private fun JsonElement?.asNames(): List<String> = (this as? JsonArray)?.mapNotNull { it.asText() }.orEmpty()

private fun parseShare(e: JsonElement): Share? {
    val o = e as? JsonObject ?: return null
    return Share(
        id = o["id"].asText() ?: return null,
        kind = o["kind"].asText() ?: return null,
        title = o["title"].asText().orEmpty(),
        itemCount = o["item_count"].asInt() ?: 0,
        url = o["url"].asText(),
        expiresAt = o["expires_at"].asText().orEmpty(),
        live = o["state"].asText() == "live",
        deadReason = o["dead_reason"].asText(),
        passwordProtected = o["password_protected"].asBool() == true,
        recipients = o["recipients"].asNames(),
        userIds = o["user_ids"].asNames(),
        groups = o["groups"].asNames(),
        ownerName = (o["owner"] as? JsonObject)?.get("name").asText().orEmpty(),
        downloads = o["downloads"].asInt() ?: 0,
    )
}

private suspend fun <T> PhotoPackApi.call(
    method: HttpMethod,
    path: String,
    query: List<Pair<String, String>> = emptyList(),
    body: JsonObject? = null,
    read: (JsonElement?) -> T?,
): SharingResult<T> {
    val (status, bytes) = send(method, path, query, body?.toString()) ?: return SharingResult.Failed(Problem.Unreachable)
    val json = try {
        Json.parseToJsonElement(bytes.decodeToString())
    } catch (e: IllegalArgumentException) {
        null // no body, or not JSON
    }
    if (status !in 200..299) {
        val message = (json as? JsonObject)?.get("error").asText()
        // 400, 403, 404 and 409 with a sentence are PhotoPack saying no to this request.
        if (message != null && status in listOf(400, 403, 404, 409, 429)) {
            return SharingResult.Failed(Problem.Unexpected, message)
        }
        return SharingResult.Failed(problemForStatus(status) ?: Problem.Unexpected)
    }
    return read(json)?.let { SharingResult.Ok(it) } ?: SharingResult.Failed(Problem.Unexpected)
}

/** The shares the user made, or with [withMe] those that others share with the user. */
suspend fun PhotoPackApi.shares(withMe: Boolean): SharingResult<List<Share>> =
    call(HttpMethod.Get, "/shares", listOf("scope" to if (withMe) "with_me" else "mine")) { e ->
        (e as? JsonArray)?.mapNotNull(::parseShare)
    }

suspend fun PhotoPackApi.createShare(new: NewShare): SharingResult<Share> {
    val body = buildJsonObject {
        put("kind", JsonPrimitive(new.kind))
        if (new.folderId != null) put("folder_id", JsonPrimitive(new.folderId)) else put("photo_ids", names(new.photoIds))
        put("expires_in_hours", JsonPrimitive(new.expiresInHours))
        if (new.kind == "link") {
            if (new.password.isNotEmpty()) put("password", JsonPrimitive(new.password))
            if (new.oneTime) put("one_time_download", JsonPrimitive(true))
            if (new.recipients.isNotEmpty()) put("recipients", names(new.recipients))
        }
        if (new.kind == "users") put("user_ids", names(new.userIds))
        if (new.kind == "group") new.group?.let { put("group", JsonPrimitive(it)) }
    }
    return call(HttpMethod.Post, "/shares", body = body) { e -> e?.let(::parseShare) }
}

suspend fun PhotoPackApi.changeShare(id: String, expiresInHours: Int? = null, password: String? = null): SharingResult<Share> {
    val body = buildJsonObject {
        expiresInHours?.let { put("expires_in_hours", JsonPrimitive(it)) }
        password?.let { put("password", JsonPrimitive(it)) }
    }
    return call(HttpMethod.Patch, "/shares/${id.encodeURLPathPart()}", body = body) { e -> e?.let(::parseShare) }
}

/** Stops a live share; removes a dead one from the list. */
suspend fun PhotoPackApi.endShare(id: String): SharingResult<Unit> =
    call(HttpMethod.Delete, "/shares/${id.encodeURLPathPart()}") { }

/** The ids of the photos of a share (the first 500). */
suspend fun PhotoPackApi.sharePhotoIds(id: String): SharingResult<List<String>> =
    call(HttpMethod.Get, "/shares/${id.encodeURLPathPart()}/photos", listOf("limit" to "500")) { e ->
        ((e as? JsonObject)?.get("items") as? JsonArray)?.mapNotNull { (it as? JsonObject)?.get("id").asText() }
    }

/** A square thumbnail of a shared photo, or null when there is none. */
suspend fun PhotoPackApi.shareThumbnail(shareId: String, photoId: String, size: ThumbSize): ByteArray? {
    val path = "/shares/${shareId.encodeURLPathPart()}/photos/${photoId.encodeURLPathPart()}/thumbnail"
    val (status, bytes) = send(HttpMethod.Get, path, listOf("size" to size.wire, "fit" to "square")) ?: return null
    return bytes.takeIf { status == 200 && it.isNotEmpty() }
}

suspend fun PhotoPackApi.sharingSettings(): SharingResult<SharingSettings> = call(HttpMethod.Get, "/admin/sharing") { e ->
    val o = e as? JsonObject ?: return@call null
    val folders = (o["folders"] as? JsonArray)?.mapNotNull { item ->
        val f = item as? JsonObject ?: return@mapNotNull null
        FolderGrant(
            folderId = f["folder_id"].asText() ?: return@mapNotNull null,
            name = f["folder_name"].asText().orEmpty(),
            users = f["users"].asNames(),
            groups = f["groups"].asNames(),
        )
    } ?: return@call null
    SharingSettings(o["public_url"].asText().orEmpty(), folders)
}

suspend fun PhotoPackApi.setPublicUrl(url: String): SharingResult<Unit> =
    call(HttpMethod.Put, "/admin/sharing", body = buildJsonObject { put("public_url", JsonPrimitive(url)) }) { }

suspend fun PhotoPackApi.setFolderGrant(folderId: String, users: List<String>, groups: List<String>): SharingResult<Unit> {
    val body = buildJsonObject {
        put("users", names(users))
        put("groups", names(groups))
    }
    return call(HttpMethod.Put, "/admin/sharing/folders/${folderId.encodeURLPathPart()}", body = body) { }
}
