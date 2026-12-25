package io.github.vandmollevej.photopack.net

import io.github.vandmollevej.photopack.domain.MediaKind
import io.github.vandmollevej.photopack.domain.Photo
import io.ktor.client.HttpClient
import io.ktor.client.call.body
import io.ktor.client.request.get
import io.ktor.client.request.header
import io.ktor.client.request.parameter
import io.ktor.http.HttpHeaders
import io.ktor.http.encodeURLPathPart
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject

/** What the server says about itself. */
data class ServerInfo(val name: String, val version: String, val api: String)

/** The logged-in user as PhotoPack knows it. [isAdmin] decides whether the setup of PhotoPack is shown. */
data class Me(val id: String, val name: String, val isAdmin: Boolean, val groups: List<String>)

/** What the user may do in a folder, as DSM says. */
data class FolderRights(val read: Boolean, val upload: Boolean, val delete: Boolean, val share: Boolean)

data class LibraryFolder(val id: String, val name: String, val kind: String, val rights: FolderRights)

/** One page of the photo list, newest first. [nextCursor] is null on the last page. */
data class PhotoPage(val photos: List<Photo>, val nextCursor: String?)

sealed interface ApiResult<out T> {
    data class Ok<T>(val value: T) : ApiResult<T>

    data class Failed(val problem: Problem) : ApiResult<Nothing>
}

enum class ThumbSize(val wire: String) { Small("small"), Medium("medium"), Large("large") }

/** Square crops the picture on the server; Original keeps its shape. */
enum class ThumbFit(val wire: String) { Square("square"), Original("original") }

sealed interface ThumbnailResult {
    class Bytes(val data: ByteArray) : ThumbnailResult

    /** The server has no thumbnail for this file (a video, a format it cannot read) or cannot make one. Asking again does not help. */
    data object None : ThumbnailResult

    data class Failed(val problem: Problem) : ThumbnailResult
}

private sealed interface Fetched {
    class Reply(val status: Int, val body: ByteArray) : Fetched

    class Failed(val problem: Problem) : Fetched
}

/**
 * The PhotoPack server, reached through DSM's own address (`<DSM>/photopack/api/v1`, see docs/OPEN-DECISIONS.md). The
 * DSM session goes with every request as the cookie `id` and the header `X-SYNO-TOKEN`, never in an address. PhotoPack has
 * no login of its own: DSM says who the session belongs to, and what that user may see.
 */
class PhotoPackApi(private val http: HttpClient, private val session: Session) {
    private val base = session.baseUrl.trimEnd('/') + "/photopack/api/v1"

    /** Who answers at `/photopack`. Needs no login, which makes it the test for "is PhotoPack there at all". */
    suspend fun info(): ApiResult<ServerInfo> = getJson("/info", notPhotoPack = Problem.PhotoPackMissing) { element ->
        val o = element as? JsonObject ?: return@getJson null
        val name = o["name"].asText()
        val version = o["version"].asText()
        val api = o["api"].asText()
        if (name == null || version == null || api == null) null else ServerInfo(name, version, api)
    }

    suspend fun me(): ApiResult<Me> = getJson("/me") { element ->
        val o = element as? JsonObject ?: return@getJson null
        val id = o["id"].asText()
        val name = o["name"].asText()
        if (id == null || name == null) {
            null
        } else {
            Me(id, name, o["is_admin"].asBool() == true, (o["groups"] as? JsonArray).orEmpty().mapNotNull { it.asText() })
        }
    }

    /** The folders the user may see, with what the user may do in each. */
    suspend fun folders(): ApiResult<List<LibraryFolder>> = getJson("/folders") { element ->
        (element as? JsonArray)?.mapNotNull(::parseFolder)
    }

    /** One page of photos from all folders the user may read. [cursor] is the `nextCursor` of the page before. */
    suspend fun photos(cursor: String?, limit: Int = PAGE_SIZE): ApiResult<PhotoPage> = getJson(
        "/photos",
        query = listOfNotNull("limit" to limit.toString(), cursor?.let { "cursor" to it }),
    ) { element ->
        val o = element as? JsonObject ?: return@getJson null
        val items = o["items"] as? JsonArray ?: return@getJson null
        PhotoPage(items.mapNotNull(::parsePhoto), o["next_cursor"].asText()?.takeIf { it.isNotEmpty() })
    }

    suspend fun thumbnail(photoId: String, size: ThumbSize, fit: ThumbFit): ThumbnailResult {
        val reply = when (
            val fetched = fetch(
                "/photos/${photoId.encodeURLPathPart()}/thumbnail",
                listOf("size" to size.wire, "fit" to fit.wire),
                accept = "image/*",
            )
        ) {
            is Fetched.Failed -> return ThumbnailResult.Failed(fetched.problem)
            is Fetched.Reply -> fetched
        }
        return when (reply.status) {
            200 -> if (reply.body.isEmpty()) ThumbnailResult.None else ThumbnailResult.Bytes(reply.body)
            // Not found (or not allowed: the server does not tell them apart), no thumbnail for this type, cannot be decoded.
            404, 415, 422 -> ThumbnailResult.None
            else -> ThumbnailResult.Failed(problemForStatus(reply.status) ?: Problem.Unexpected)
        }
    }

    private suspend fun fetch(path: String, query: List<Pair<String, String>>, accept: String): Fetched = try {
        val response = http.get(base + path) {
            header(HttpHeaders.Cookie, "id=${session.sid}")
            session.synoToken?.let { header("X-SYNO-TOKEN", it) }
            header(HttpHeaders.Accept, accept)
            query.forEach { (name, value) -> parameter(name, value) }
        }
        Fetched.Reply(response.status.value, response.body<ByteArray>())
    } catch (e: CancellationException) {
        // Either the caller gave up (then this throws, and the cancellation goes on), or Ktor's time limit ran out.
        currentCoroutineContext().ensureActive()
        Fetched.Failed(Problem.Unreachable)
    } catch (e: Exception) {
        Fetched.Failed(e.toProblem())
    }

    private suspend fun <T> getJson(
        path: String,
        query: List<Pair<String, String>> = emptyList(),
        notPhotoPack: Problem = Problem.Unexpected,
        read: (JsonElement) -> T?,
    ): ApiResult<T> {
        val reply = when (val fetched = fetch(path, query, accept = "application/json")) {
            is Fetched.Failed -> return ApiResult.Failed(fetched.problem)
            is Fetched.Reply -> fetched
        }
        problemForStatus(reply.status)?.let { return ApiResult.Failed(it) }
        val parsed = try {
            Json.parseToJsonElement(reply.body.decodeToString())
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            null // DSM's own page for a path it does not know is HTML, not JSON
        }
        val value = parsed?.let(read)
        return if (value != null) ApiResult.Ok(value) else ApiResult.Failed(notPhotoPack)
    }

    companion object {
        /** The most the server gives in one page. */
        const val PAGE_SIZE = 500
    }
}

/**
 * What an answer's status means for the person using the app. DSM's web server answers for PhotoPack, so a 404 or a
 * redirect means the path is not PhotoPack's, 502 and 504 mean the package is not running, and 503 is PhotoPack saying
 * that it could not ask DSM about the login.
 */
internal fun problemForStatus(status: Int): Problem? = when (status) {
    in 200..299 -> null
    401 -> Problem.SessionEnded
    404, in 300..399 -> Problem.PhotoPackMissing
    502, 504 -> Problem.PhotoPackDown
    503 -> Problem.LoginCheckFailed
    in 500..599 -> Problem.ServerFailed
    else -> Problem.Unexpected
}

private fun parseFolder(e: JsonElement): LibraryFolder? {
    val o = e as? JsonObject ?: return null
    val id = o["id"].asText() ?: return null
    val name = o["name"].asText() ?: return null
    val rights = o["rights"] as? JsonObject
    return LibraryFolder(
        id = id,
        name = name,
        kind = o["kind"].asText().orEmpty(),
        rights = FolderRights(
            read = rights?.get("read").asBool() == true,
            upload = rights?.get("upload").asBool() == true,
            delete = rights?.get("delete").asBool() == true,
            share = rights?.get("share").asBool() == true,
        ),
    )
}

/** A photo that is missing what the overview needs (id, time, kind) is left out rather than failing the whole page. */
private fun parsePhoto(e: JsonElement): Photo? {
    val o = e as? JsonObject ?: return null
    val id = o["id"].asText() ?: return null
    val takenAt = o["taken_at"].asText()?.let(::parseRfc3339Millis) ?: return null
    val kind = when (o["media"].asText()) {
        "photo" -> MediaKind.Photo
        "live" -> MediaKind.Live
        "video" -> MediaKind.Video
        else -> return null
    }
    return Photo(
        id = id,
        takenAtEpochMillis = takenAt,
        kind = kind,
        width = o["width"].asInt() ?: 0,
        height = o["height"].asInt() ?: 0,
        isScreenshot = o["screenshot"].asBool() == true,
    )
}
