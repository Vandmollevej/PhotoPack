package io.github.vandmollevej.photopack.net

import io.github.vandmollevej.photopack.domain.MediaKind
import io.ktor.client.HttpClient
import io.ktor.client.engine.mock.MockEngine
import io.ktor.client.engine.mock.MockRequestHandleScope
import io.ktor.client.engine.mock.MockRequestHandler
import io.ktor.client.engine.mock.respond
import io.ktor.client.plugins.HttpTimeout
import io.ktor.client.request.HttpRequestData
import io.ktor.http.ContentType
import io.ktor.http.HttpHeaders
import io.ktor.http.HttpStatusCode
import io.ktor.http.headersOf
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.test.runTest
import kotlin.test.Test
import kotlin.test.assertContentEquals
import kotlin.test.assertEquals
import kotlin.test.assertIs
import kotlin.test.assertNull
import kotlin.test.assertTrue

private fun htmlHeaders() = headersOf(HttpHeaders.ContentType, ContentType.Text.Html.toString())

class PhotoPackApiTest {
    private val session = Session(baseUrl = "https://nas.example.net:5001", account = "peter", sid = "SID-ABCD1234", synoToken = "TOKEN-ABCD1")

    private fun api(session: Session = this.session, handler: MockRequestHandler) = PhotoPackApi(mockClient(handler), session)

    private fun MockRequestHandleScope.json(body: String, status: HttpStatusCode = HttpStatusCode.OK) =
        respond(body, status, jsonHeaders())

    @Test
    fun everyRequestCarriesTheSessionOfDsmAndGoesToTheAddressOfDsm() = runTest {
        val seen = mutableListOf<HttpRequestData>()
        val api = api { request ->
            seen += request
            json("""{"name":"PhotoPack","version":"0.1.0-0001","api":"v1"}""")
        }
        api.info()
        api.me()
        api.folders()
        api.photos(null)
        api.thumbnail("p1", ThumbSize.Medium, ThumbFit.Square)
        assertEquals(5, seen.size)
        for (request in seen) {
            assertEquals("id=SID-ABCD1234", request.headers[HttpHeaders.Cookie])
            assertEquals("TOKEN-ABCD1", request.headers["X-SYNO-TOKEN"])
            assertEquals("https", request.url.protocol.name)
            assertEquals("nas.example.net", request.url.host)
            assertEquals(5001, request.url.port)
            assertTrue(request.url.encodedPath.startsWith("/photopack/api/v1/"), request.url.encodedPath)
            // The session never goes in the address.
            assertTrue("SID" !in request.url.toString() && "TOKEN" !in request.url.toString(), request.url.toString())
        }
    }

    @Test
    fun withoutATokenNoTokenHeaderIsSent() = runTest {
        var header: String? = "unset"
        val api = api(handler = { request ->
            header = request.headers["X-SYNO-TOKEN"]
            json("""{"id":"u1","name":"peter","is_admin":false,"groups":[]}""")
        }, session = session.copy(synoToken = null))
        api.me()
        assertNull(header)
    }

    @Test
    fun theAddressOfDsmMayEndInASlash() = runTest {
        var path = ""
        val api = api(handler = { request ->
            path = request.url.encodedPath
            json("""{"name":"PhotoPack","version":"1","api":"v1"}""")
        }, session = session.copy(baseUrl = "https://nas.example.net/"))
        api.info()
        assertEquals("/photopack/api/v1/info", path)
    }

    @Test
    fun infoMeAndFoldersAreRead() = runTest {
        val api = api { request ->
            when (request.url.encodedPath.substringAfterLast('/')) {
                "info" -> json("""{"name":"PhotoPack","version":"0.1.0-0007","api":"v1"}""")
                "me" -> json("""{"id":"u-1","name":"Peter","is_admin":true,"groups":["users","administrators"]}""")
                else -> json(
                    """[{"id":"f1","name":"family","kind":"shared","rights":{"read":true,"upload":true,"delete":false,"share":false}},
                       {"id":"f2","name":"public","kind":"shared","rights":{"read":true},"reading":true},
                       {"nope":1}]""",
                )
            }
        }
        assertEquals(ApiResult.Ok(ServerInfo("PhotoPack", "0.1.0-0007", "v1")), api.info())
        assertEquals(ApiResult.Ok(Me("u-1", "Peter", true, listOf("users", "administrators"))), api.me())
        val folders = assertIs<ApiResult.Ok<List<LibraryFolder>>>(api.folders()).value
        assertEquals(listOf("f1", "f2"), folders.map { it.id }) // the one without an id is left out
        assertEquals(FolderRights(read = true, upload = true, delete = false, share = false), folders[0].rights)
        assertEquals(FolderRights(read = true, upload = false, delete = false, share = false), folders[1].rights)
        // The server leaves `reading` out when the first reading of the folder is done.
        assertEquals(listOf(false, true), folders.map { it.reading })
    }

    @Test
    fun aPageOfPhotosIsReadAndTheNextOneIsAskedForWithItsCursor() = runTest {
        val queries = mutableListOf<String>()
        val api = api { request ->
            queries += request.url.encodedQuery
            json(
                """{"items":[
                    {"id":"a","folder_id":"f1","name":"a.jpg","taken_at":"2025-12-25T00:00:00Z","media":"photo","screenshot":false,"width":4000,"height":3000,"tags":[],"synced":true},
                    {"id":"b","taken_at":"2025-12-24T10:00:00Z","media":"live","screenshot":false,"width":3000,"height":4000},
                    {"id":"c","taken_at":"2025-12-24T09:00:00Z","media":"video","screenshot":true,"width":1920,"height":1080},
                    {"id":"no-time","media":"photo","width":1,"height":1},
                    {"id":"bad-time","taken_at":"yesterday","media":"photo"},
                    {"id":"bad-kind","taken_at":"2025-12-24T09:00:00Z","media":"audio"},
                    {"taken_at":"2025-12-24T09:00:00Z","media":"photo"},
                    "text"
                  ],"next_cursor":"CURSOR 1/="}""",
            )
        }
        val first = assertIs<ApiResult.Ok<PhotoPage>>(api.photos(null)).value
        assertEquals(listOf("a", "b", "c"), first.photos.map { it.id })
        assertEquals("CURSOR 1/=", first.nextCursor)
        val a = first.photos[0]
        assertEquals(1_766_620_800_000L, a.takenAtEpochMillis)
        assertEquals(MediaKind.Photo, a.kind)
        assertEquals(4000 to 3000, a.width to a.height)
        assertEquals(listOf(MediaKind.Photo, MediaKind.Live, MediaKind.Video), first.photos.map { it.kind })
        assertEquals(listOf(false, false, true), first.photos.map { it.isScreenshot })

        api.photos("CURSOR 1/=", limit = 50)
        assertEquals("limit=500", queries[0])
        assertEquals("limit=50&cursor=CURSOR+1%2F%3D", queries[1].replace("%20", "+"))
    }

    @Test
    fun theLastPageHasNoCursor() = runTest {
        val api = api { json("""{"items":[]}""") }
        val page = assertIs<ApiResult.Ok<PhotoPage>>(api.photos(null)).value
        assertEquals(PhotoPage(emptyList(), null), page)
    }

    @Test
    fun whatTheStatusOfAnAnswerMeans() = runTest {
        val expected = mapOf(
            401 to Problem.SessionEnded,
            404 to Problem.PhotoPackMissing,
            302 to Problem.PhotoPackMissing,
            403 to Problem.HomeNetworkOnly,
            502 to Problem.PhotoPackDown,
            504 to Problem.PhotoPackDown,
            503 to Problem.LoginCheckFailed,
            500 to Problem.ServerFailed,
            // Only what nothing else stands for is unexpected.
            400 to Problem.Unexpected,
            418 to Problem.Unexpected,
        )
        for ((status, problem) in expected) {
            val api = api { respond("", HttpStatusCode.fromValue(status)) }
            assertEquals(ApiResult.Failed(problem), api.me(), "status $status")
            assertEquals(ApiResult.Failed(problem), api.photos(null), "status $status")
        }
    }

    @Test
    fun theQuestionWhetherPhotoPackIsThereIsNeverAnsweredWithUnexpectedOrWithAnEndedLogin() = runTest {
        // /info needs no login, so what comes back that is not PhotoPack's own answer says that PhotoPack is not there or not running.
        val expected = mapOf(
            404 to Problem.PhotoPackMissing,
            302 to Problem.PhotoPackMissing,
            401 to Problem.PhotoPackMissing,
            400 to Problem.PhotoPackMissing,
            418 to Problem.PhotoPackMissing,
            403 to Problem.HomeNetworkOnly,
            502 to Problem.PhotoPackDown,
            503 to Problem.PhotoPackDown,
            504 to Problem.PhotoPackDown,
            500 to Problem.ServerFailed,
        )
        for ((status, problem) in expected) {
            val api = api { respond("", HttpStatusCode.fromValue(status)) }
            assertEquals(ApiResult.Failed(problem), api.info(), "status $status")
        }
    }

    /** What comes back at the address of PhotoPack when the package is not installed, is switched off, or has stopped. */
    private enum class NoPhotoPack {
        PageOfDsm,
        NothingAtAll,
        NoContent,
        PlainText,
        NotFoundWithAPage,
        NotFoundWithNothing,
        Redirect,
        ;

        fun answer(scope: MockRequestHandleScope) = with(scope) {
            when (this@NoPhotoPack) {
                PageOfDsm -> respond("<html><body>DSM</body></html>", HttpStatusCode.OK, htmlHeaders())
                NothingAtAll -> respond("", HttpStatusCode.OK)
                NoContent -> respond("", HttpStatusCode.NoContent)
                PlainText -> respond("Not Found", HttpStatusCode.OK)
                NotFoundWithAPage -> respond("<html><head><title>404 Not Found</title></head></html>", HttpStatusCode.NotFound, htmlHeaders())
                NotFoundWithNothing -> respond("", HttpStatusCode.NotFound)
                Redirect -> respond("", HttpStatusCode.Found)
            }
        }
    }

    @Test
    fun aPackageThatIsNotThereIsSaidSoWhateverComesBack() = runTest {
        // A page of DSM, nothing at all, a plain word, a 404 with or without a page, a redirect: never the sentence for the unexpected.
        for (kind in NoPhotoPack.entries) {
            val api = api { kind.answer(this) }
            assertEquals(ApiResult.Failed(Problem.PhotoPackMissing), api.info(), "$kind")
            assertEquals(ApiResult.Failed(Problem.PhotoPackMissing), api.me(), "$kind")
            assertEquals(ApiResult.Failed(Problem.PhotoPackMissing), api.folders(), "$kind")
            assertEquals(ApiResult.Failed(Problem.PhotoPackMissing), api.photos(null), "$kind")
        }
    }

    @Test
    fun jsonThatIsNotWhatPhotoPackAnswersIsNotPhotoPackBeforeAndAnotherVersionAfterTheProbe() = runTest {
        val other = api { json("""{"hello":"world"}""") }
        assertEquals(ApiResult.Failed(Problem.PhotoPackMissing), other.info())
        assertEquals(ApiResult.Failed(Problem.ServerVersion), other.me())
        assertEquals(ApiResult.Failed(Problem.ServerVersion), other.photos(null))
        assertEquals(ApiResult.Failed(Problem.ServerVersion), other.folders())
    }

    @Test
    fun theVersionOfTheApiTellsWhichOfTheTwoIsOlder() {
        assertNull(problemForApi("v1"))
        assertEquals(Problem.ServerTooNew, problemForApi("v2"))
        assertEquals(Problem.ServerTooNew, problemForApi("v10"))
        assertEquals(Problem.ServerTooOld, problemForApi("v0"))
        for (odd in listOf("", "v", "1", "V1", "v1.1", "v-1", " v1", "latest")) {
            assertEquals(Problem.ServerVersion, problemForApi(odd), "'$odd'")
        }
    }

    @Test
    fun aServerThatCannotBeReachedIsToldApartFromACertificateTheNobodyTrusts() = runTest {
        val down = api { throw RuntimeException("Failed to connect to nas.example.net/203.0.113.7:5001") }
        assertEquals(ApiResult.Failed(Problem.Unreachable), down.me())
        assertEquals(ThumbnailResult.Failed(Problem.Unreachable), down.thumbnail("p", ThumbSize.Small, ThumbFit.Original))
        val certificate = api { throw RuntimeException("javax.net.ssl.SSLHandshakeException: Trust anchor for certification path not found") }
        assertEquals(ApiResult.Failed(Problem.CertificateNotTrusted), certificate.info())
    }

    @Test
    fun aTimeOutAndAConnectionThatFailsAreBothAServerThatCannotBeReached() = runTest {
        // What the engines of the two platforms throw when the time runs out or no connection can be made.
        val errors = listOf(
            RuntimeException("Request timeout has expired [url=https://nas.example.net:5001/photopack/api/v1/info, request_timeout=30000 ms]"),
            RuntimeException("Connect timeout has expired [url=https://nas.example.net:5001/photopack/api/v1/info, connect_timeout=5000 ms]"),
            RuntimeException("java.net.SocketTimeoutException: timeout"),
            RuntimeException("java.net.ConnectException: Connection refused"),
            RuntimeException("java.net.UnknownHostException: Unable to resolve host \"nas.example.net\": No address associated with hostname"),
            RuntimeException("Error Domain=NSURLErrorDomain Code=-1001 \"The request timed out.\""),
            RuntimeException("Error Domain=NSURLErrorDomain Code=-1004 \"Could not connect to the server.\""),
            RuntimeException("Error Domain=NSURLErrorDomain Code=-1009 \"The Internet connection appears to be offline.\""),
            // Ktor ends a request that runs out of time by cancelling it, and that reaches the caller as a cancellation.
            CancellationException("Request timeout has expired"),
        )
        for (error in errors) {
            val api = api { throw error }
            assertEquals(ApiResult.Failed(Problem.Unreachable), api.info(), "${error.message}")
            assertEquals(ApiResult.Failed(Problem.Unreachable), api.me(), "${error.message}")
            assertEquals(ApiResult.Failed(Problem.Unreachable), api.photos(null), "${error.message}")
            assertEquals(ThumbnailResult.Failed(Problem.Unreachable), api.thumbnail("p", ThumbSize.Small, ThumbFit.Original), "${error.message}")
        }
    }

    @Test
    fun aNasThatNeverAnswersIsGivenUpOnByTheTimeOfTheClient() = runTest {
        val client = HttpClient(MockEngine { awaitCancellation() }) { install(HttpTimeout) { requestTimeoutMillis = 100 } }
        val api = PhotoPackApi(client, session)
        assertEquals(ApiResult.Failed(Problem.Unreachable), api.info())
        assertEquals(ApiResult.Failed(Problem.Unreachable), api.me())
        client.close()
    }

    @Test
    fun aThumbnailIsTheBytesOfTheAnswerAndTheIdIsEncodedInThePath() = runTest {
        var seen: HttpRequestData? = null
        val jpeg = byteArrayOf(0xFF.toByte(), 0xD8.toByte(), 1, 2, 3)
        val api = api { request ->
            seen = request
            respond(jpeg, HttpStatusCode.OK)
        }
        val result = api.thumbnail("a/b c", ThumbSize.Large, ThumbFit.Original)
        assertContentEquals(jpeg, assertIs<ThumbnailResult.Bytes>(result).data)
        val request = checkNotNull(seen)
        assertEquals("/photopack/api/v1/photos/a%2Fb%20c/thumbnail", request.url.encodedPath)
        assertEquals("size=large&fit=original", request.url.encodedQuery)
        assertEquals("image/*", request.headers[HttpHeaders.Accept])
    }

    @Test
    fun noThumbnailIsNotAFailure() = runTest {
        for (status in listOf(404, 415, 422)) {
            val api = api { respond("{}", HttpStatusCode.fromValue(status)) }
            assertEquals(ThumbnailResult.None, api.thumbnail("v", ThumbSize.Medium, ThumbFit.Square), "status $status")
        }
        assertEquals(ThumbnailResult.None, api { respond(ByteArray(0), HttpStatusCode.OK) }.thumbnail("v", ThumbSize.Medium, ThumbFit.Square))
        assertEquals(ThumbnailResult.Failed(Problem.SessionEnded), api { respond("", HttpStatusCode.Unauthorized) }.thumbnail("v", ThumbSize.Medium, ThumbFit.Square))
        assertEquals(ThumbnailResult.Failed(Problem.PhotoPackDown), api { respond("", HttpStatusCode.BadGateway) }.thumbnail("v", ThumbSize.Medium, ThumbFit.Square))
    }
}
