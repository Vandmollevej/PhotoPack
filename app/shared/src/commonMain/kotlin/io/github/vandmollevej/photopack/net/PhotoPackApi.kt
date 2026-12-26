package io.github.vandmollevej.photopack.net

import io.github.vandmollevej.photopack.domain.MediaKind
import io.github.vandmollevej.photopack.domain.Photo
import io.ktor.client.HttpClient
import io.ktor.client.call.body
import io.ktor.client.request.get
import io.ktor.client.request.header
import io.ktor.client.request.parameter
import io.ktor.client.request.post
import io.ktor.client.request.request
import io.ktor.client.request.setBody
import io.ktor.http.ContentType
import io.ktor.http.HttpHeaders
import io.ktor.http.HttpMethod
import io.ktor.http.contentType
import io.ktor.http.encodeURLPathPart
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive

/** What the server says about itself. */
data class ServerInfo(val name: String, val version: String, val api: String)

/** The logged-in user as PhotoPack knows it. [isAdmin] decides whether the setup of PhotoPack is shown. */
data class Me(val id: String, val name: String, val isAdmin: Boolean, val groups: List<String>)

/** What the user may do in a folder, as DSM says. */
data class FolderRights(val read: Boolean, val upload: Boolean, val delete: Boolean, val share: Boolean)

/**
 * A folder the user may see. [reading] is the server saying that the first reading of the folder is not done: the photos
 * come as they are found, so the list of them is not whole yet.
 */
data class LibraryFolder(val id: String, val name: String, val kind: String, val rights: FolderRights, val reading: Boolean = false)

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

    /**
     * Who answers at `/photopack`. Needs no login, which makes it the test for "is PhotoPack there at all": whatever
     * comes back that is not PhotoPack's own answer says that it is not there (or not running), never "unexpected".
     */
    suspend fun info(): ApiResult<ServerInfo> = getJson("/info", probe = true) { element ->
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

    /**
     * One page of photos from all folders the user may read. [cursor] is the `nextCursor` of the page before. [filter] asks
     * for the photos in a country or a place, or the ones with no place, in a period.
     */
    suspend fun photos(cursor: String?, limit: Int = PAGE_SIZE, filter: PhotoFilter = PhotoFilter()): ApiResult<PhotoPage> = getJson(
        "/photos",
        query = listOfNotNull("limit" to limit.toString(), cursor?.let { "cursor" to it }) + filter.query(),
    ) { element ->
        val o = element as? JsonObject ?: return@getJson null
        val items = o["items"] as? JsonArray ?: return@getJson null
        PhotoPage(items.mapNotNull(::parsePhoto), o["next_cursor"].asText()?.takeIf { it.isNotEmpty() })
    }

    /** Where the photos are: how many in each country and each place of it, and from when to when (requirement R61). */
    suspend fun places(): ApiResult<PlacesSummary> = getJson("/places") { parsePlaces(it) }

    /**
     * Cities found by the beginning of their name, with where they are (requirement R66), the biggest first. The text is looked
     * up on the NAS, in data inside PhotoPack, and goes nowhere else.
     */
    suspend fun cities(text: String, limit: Int = 20): ApiResult<List<CityMatch>> = getJson(
        "/cities",
        query = listOf("q" to text, "limit" to limit.toString()),
    ) { element -> (element as? JsonArray)?.mapNotNull(::parseCity) }

    /** The countries that a place can be given in, by name (requirement R66). */
    suspend fun countries(): ApiResult<List<CountryName>> = getJson("/countries") { element ->
        (element as? JsonArray)?.mapNotNull(::parseCountryName)
    }

    /**
     * Gives photos a place, takes it away, or gives them back the place of their files (requirement R66). The place is kept by
     * PhotoPack; the files are only changed when [writeFiles] is asked for (and then only JPEG files, and only with a
     * [position]): the server then writes the position into them and says which files it could not write. The server says
     * which photos it changed and which it did not, and names the change, so that [undoPlaces] can take it back, files
     * included. [country] is a code from [countries] or from [cities], and [place] is optional; they, [position] and
     * [writeFiles] are only for [PlaceAction.Set].
     */
    suspend fun changePlaces(
        photoIds: List<String>,
        action: PlaceAction,
        country: String? = null,
        place: String? = null,
        position: PlacePosition? = null,
        writeFiles: Boolean = false,
    ): ApiResult<PlaceChange> {
        val fields = mutableMapOf<String, JsonElement>(
            "photo_ids" to JsonArray(photoIds.map { JsonPrimitive(it) }),
            "action" to JsonPrimitive(action.wire),
        )
        if (action == PlaceAction.Set) {
            fields["country"] = JsonPrimitive(country.orEmpty())
            if (!place.isNullOrBlank()) fields["place"] = JsonPrimitive(place.trim())
            if (position != null) {
                fields["latitude"] = JsonPrimitive(position.latitude)
                fields["longitude"] = JsonPrimitive(position.longitude)
                // Writing the position into the files of the photos needs a position, and is only asked for with one.
                if (writeFiles) fields["write_files"] = JsonPrimitive(true)
            }
        }
        return postJson("/geotags", JsonObject(fields).toString()) { parsePlaceChange(it) }
    }

    /** Takes back a change of places that was made with [changePlaces]. A change that has been undone already gives nothing back. */
    suspend fun undoPlaces(batchId: String): ApiResult<UndoResult> = postJson(
        "/geotags/${batchId.encodeURLPathPart()}/undo",
        "{}",
        onStatus = { status -> if (status == 409) UndoResult(0, 0) else null },
    ) { parseUndoResult(it) }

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

    private suspend fun post(path: String, body: String): Fetched = try {
        val response = http.post(base + path) {
            header(HttpHeaders.Cookie, "id=${session.sid}")
            session.synoToken?.let { header("X-SYNO-TOKEN", it) }
            header(HttpHeaders.Accept, "application/json")
            contentType(ContentType.Application.Json)
            setBody(body)
        }
        Fetched.Reply(response.status.value, response.body<ByteArray>())
    } catch (e: CancellationException) {
        currentCoroutineContext().ensureActive()
        Fetched.Failed(Problem.Unreachable)
    } catch (e: Exception) {
        Fetched.Failed(e.toProblem())
    }

    /**
     * Posts a JSON text and reads the JSON answer. [onStatus] may turn a status that is not a success into a result of its
     * own (a change that has been undone already is not a failure).
     */
    private suspend fun <T> postJson(
        path: String,
        body: String,
        onStatus: (Int) -> T? = { null },
        read: (JsonElement) -> T?,
    ): ApiResult<T> {
        val reply = when (val fetched = post(path, body)) {
            is Fetched.Failed -> return ApiResult.Failed(fetched.problem)
            is Fetched.Reply -> fetched
        }
        onStatus(reply.status)?.let { return ApiResult.Ok(it) }
        problemForStatus(reply.status)?.let { return ApiResult.Failed(it) }
        val parsed = try {
            Json.parseToJsonElement(reply.body.decodeToString())
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            return ApiResult.Failed(Problem.PhotoPackMissing) // not JSON at all: DSM answering for a path it does not know
        }
        if (parsed !is JsonObject && parsed !is JsonArray) return ApiResult.Failed(Problem.PhotoPackMissing)
        val value = read(parsed)
        return if (value != null) ApiResult.Ok(value) else ApiResult.Failed(Problem.ServerVersion)
    }

    /**
     * [probe] is for the one call that asks whether PhotoPack is there at all. Everything that comes back from it and is
     * not PhotoPack's own answer says "not there"; for the other calls PhotoPack has been seen to answer already, so
     * the same thing says that the app and the package do not fit together.
     */
    private suspend fun <T> getJson(
        path: String,
        query: List<Pair<String, String>> = emptyList(),
        probe: Boolean = false,
        read: (JsonElement) -> T?,
    ): ApiResult<T> {
        val reply = when (val fetched = fetch(path, query, accept = "application/json")) {
            is Fetched.Failed -> return ApiResult.Failed(fetched.problem)
            is Fetched.Reply -> fetched
        }
        problemForStatus(reply.status, probe)?.let { return ApiResult.Failed(it) }
        val parsed = try {
            Json.parseToJsonElement(reply.body.decodeToString())
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            // Not JSON at all. DSM's own page for a path it does not know is HTML, and a package that is stopped answers nothing.
            return ApiResult.Failed(Problem.PhotoPackMissing)
        }
        // A bare word or number is not what a PhotoPack answers either: a page of HTML without a space in it reads as one.
        if (parsed !is JsonObject && parsed !is JsonArray) return ApiResult.Failed(Problem.PhotoPackMissing)
        val value = read(parsed)
        return if (value != null) {
            ApiResult.Ok(value)
        } else {
            ApiResult.Failed(if (probe) Problem.PhotoPackMissing else Problem.ServerVersion)
        }
    }

    /** A request of any method with the session, for the other parts of the API (sharing). The body is JSON. */
    internal suspend fun send(
        method: HttpMethod,
        path: String,
        query: List<Pair<String, String>> = emptyList(),
        body: String? = null,
    ): Pair<Int, ByteArray>? = try {
        val response = http.request(base + path) {
            this.method = method
            header(HttpHeaders.Cookie, "id=${session.sid}")
            session.synoToken?.let { header("X-SYNO-TOKEN", it) }
            query.forEach { (name, value) -> parameter(name, value) }
            if (body != null) {
                contentType(ContentType.Application.Json)
                setBody(body)
            }
        }
        response.status.value to response.body<ByteArray>()
    } catch (e: CancellationException) {
        currentCoroutineContext().ensureActive()
        null
    } catch (e: Exception) {
        null
    }

    companion object {
        /** The most the server gives in one page. */
        const val PAGE_SIZE = 500
    }
}

/**
 * What an answer's status means for the person using the app. DSM's web server answers for PhotoPack, so a 404 or a
 * redirect means the path is not PhotoPack's, 502 and 504 mean the package is not running, 503 is PhotoPack saying that
 * it could not ask DSM about the login, and 403 is the web server turning a phone away that is not on the home network
 * (`spk/package/nginx/photopack-dsm.conf`; a path that DSM does not know may be answered the same way, which the sentence
 * for it says too). Only what nothing above stands for is [Problem.Unexpected].
 *
 * The [probe] (`/info`) needs no login and is only asked to find out whether PhotoPack is there: an answer to it that is
 * not PhotoPack's own is DSM answering for a path it does not know, so it never means "session ended" or "unexpected".
 */
internal fun problemForStatus(status: Int, probe: Boolean = false): Problem? = when (status) {
    in 200..299 -> null
    401 -> if (probe) Problem.PhotoPackMissing else Problem.SessionEnded
    403 -> Problem.HomeNetworkOnly
    404, in 300..399 -> Problem.PhotoPackMissing
    502, 504 -> Problem.PhotoPackDown
    503 -> if (probe) Problem.PhotoPackDown else Problem.LoginCheckFailed
    in 500..599 -> Problem.ServerFailed
    else -> if (probe) Problem.PhotoPackMissing else Problem.Unexpected
}

/** The version of the PhotoPack API that this app speaks: `api` in the answer of `/info` is "v1". */
private const val SUPPORTED_API = 1

private val ApiVersion = Regex("v([0-9]{1,6})")

/**
 * Whether the server speaks the API that this app speaks (`api` in the answer of `/info`). Null when it does; otherwise
 * which of the two is the older, or [Problem.ServerVersion] when the version is not one that can be compared.
 */
internal fun problemForApi(api: String): Problem? {
    val number = ApiVersion.matchEntire(api)?.groupValues?.get(1)?.toIntOrNull() ?: return Problem.ServerVersion
    return when {
        number > SUPPORTED_API -> Problem.ServerTooNew
        number < SUPPORTED_API -> Problem.ServerTooOld
        else -> null
    }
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
        // The server leaves it out when it is false.
        reading = o["reading"].asBool() == true,
    )
}

/** A photo that is missing what the overview needs (id, time, kind) is left out rather than failing the whole page. */
internal fun parsePhoto(e: JsonElement): Photo? {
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
