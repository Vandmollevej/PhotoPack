package io.github.vandmollevej.photopack.library

import io.github.vandmollevej.photopack.net.PhotoPackApi
import io.github.vandmollevej.photopack.net.Problem
import io.github.vandmollevej.photopack.net.Session
import io.github.vandmollevej.photopack.net.jsonHeaders
import io.github.vandmollevej.photopack.net.mockClient
import io.ktor.client.HttpClient
import io.ktor.client.engine.mock.MockEngine
import io.ktor.client.engine.mock.MockRequestHandler
import io.ktor.client.engine.mock.respond
import io.ktor.client.plugins.HttpTimeout
import io.ktor.http.HttpStatusCode
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

@OptIn(ExperimentalCoroutinesApi::class)
class LibraryControllerTest {
    private val session = Session("https://nas.example.net:5001", "peter", "SID-ABCD1234", "TOKEN-ABCD1")

    /** A made-up PhotoPack behind DSM: two pages of photos, and a way to break each part. */
    private class Server {
        var infoName = "PhotoPack"
        var infoApi = "v1"
        var down = false
        var hang = false // never answers
        var admin = true
        var noPhotos = false // the folders are attached, but nothing has been read from them yet
        var reading = false // the first reading of the folder is not done, and the server says so on the folder
        val status = mutableMapOf<String, Int>() // the end of the path (info, me, folders) or "photos:<cursor>" -> status
        val replies = mutableMapOf<String, Pair<Int, String>>() // the same keys -> status and body, for what is not JSON
        var secondPageGate: CompletableDeferred<Unit>? = null
        var loopingCursor = false
        val requests = mutableListOf<String>()

        private fun photo(id: String, hour: Int) =
            """{"id":"$id","taken_at":"2025-12-2${hour}T10:00:00Z","media":"photo","screenshot":false,"width":4,"height":3}"""

        val handler: MockRequestHandler = { request ->
            val name = request.url.encodedPath.substringAfterLast('/')
            val cursor = request.url.parameters["cursor"]
            val key = if (name == "photos") "photos:${cursor.orEmpty()}" else name
            requests += key
            if (down) throw RuntimeException("Failed to connect to nas.example.net")
            if (hang) awaitCancellation()
            val forced = status[key]
            val said = replies[key]
            if (said != null) {
                respond(said.second, HttpStatusCode.fromValue(said.first))
            } else if (forced != null) {
                respond("", HttpStatusCode.fromValue(forced))
            } else {
                when (name) {
                    "info" -> respond("""{"name":"$infoName","version":"0.1.0","api":"$infoApi"}""", HttpStatusCode.OK, jsonHeaders())
                    "me" -> respond("""{"id":"u1","name":"Peter","is_admin":$admin,"groups":["administrators"]}""", HttpStatusCode.OK, jsonHeaders())
                    "folders" -> {
                        // The server leaves `reading` out when it is false.
                        val readingField = if (reading) ""","reading":true""" else ""
                        respond(
                            """[{"id":"f1","name":"family","kind":"shared","rights":{"read":true,"upload":true,"delete":true,"share":false}$readingField}]""",
                            HttpStatusCode.OK,
                            jsonHeaders(),
                        )
                    }
                    else -> when {
                        noPhotos -> respond("""{"items":[]}""", HttpStatusCode.OK, jsonHeaders())
                        loopingCursor -> respond("""{"items":[${photo("p1", 5)}],"next_cursor":"same"}""", HttpStatusCode.OK, jsonHeaders())
                        cursor == null -> respond("""{"items":[${photo("p1", 5)},${photo("p2", 4)}],"next_cursor":"c1"}""", HttpStatusCode.OK, jsonHeaders())
                        else -> {
                            secondPageGate?.await()
                            respond("""{"items":[${photo("p3", 3)}]}""", HttpStatusCode.OK, jsonHeaders())
                        }
                    }
                }
            }
        }
    }

    // The made-up server answers on another thread, so after runCurrent() the test waits for the state it expects.
    private suspend fun TestScope.settled(c: LibraryController): LibraryState {
        runCurrent()
        return c.state.first { it.phase == LibraryPhase.Failed || (it.phase == LibraryPhase.Ready && it.complete) }
    }

    private suspend fun TestScope.firstPage(c: LibraryController): LibraryState {
        runCurrent()
        return c.state.first { it.phase == LibraryPhase.Ready || it.phase == LibraryPhase.Failed }
    }

    private fun TestScope.controller(server: Server, onSessionEnded: () -> Unit = {}) =
        LibraryController(PhotoPackApi(mockClient(server.handler), session), this, onSessionEnded)

    @Test
    fun theWholeLibraryIsReadPageByPage() = runTest {
        val server = Server()
        val c = controller(server)
        assertEquals(LibraryPhase.Loading, c.state.value.phase)
        c.start()
        val state = settled(c)
        assertEquals(LibraryPhase.Ready, state.phase)
        assertTrue(state.complete)
        assertNull(state.problem)
        assertEquals(listOf("p1", "p2", "p3"), state.photos.map { it.id })
        assertEquals("Peter", state.me?.name)
        assertEquals(true, state.me?.isAdmin)
        assertEquals(listOf("f1"), state.folders.map { it.id })
        assertEquals(listOf("info", "me", "folders", "photos:", "photos:c1"), server.requests)
    }

    @Test
    fun theFirstPageIsShownBeforeTheRestHasCome() = runTest {
        val server = Server().apply { secondPageGate = CompletableDeferred() }
        val c = controller(server)
        c.start()
        val early = firstPage(c)
        assertEquals(LibraryPhase.Ready, early.phase)
        assertEquals(false, early.complete)
        assertEquals(listOf("p1", "p2"), early.photos.map { it.id })
        server.secondPageGate!!.complete(Unit)
        val state = settled(c)
        assertTrue(state.complete)
        assertEquals(3, state.photos.size)
    }

    @Test
    fun aServerThatCannotBeReachedIsAFailureAndNeverAnEmptyLibrary() = runTest {
        val server = Server().apply { down = true }
        val c = controller(server)
        c.start()
        val state = settled(c)
        assertEquals(LibraryPhase.Failed, state.phase)
        assertEquals(Problem.Unreachable, state.problem)
        assertTrue(state.photos.isEmpty())
        assertEquals(listOf("info"), server.requests) // it does not go on asking
    }

    @Test
    fun eachStepSaysWhatWentWrong() = runTest {
        val cases = listOf(
            "info" to (404 to Problem.PhotoPackMissing),
            "info" to (502 to Problem.PhotoPackDown),
            "info" to (403 to Problem.HomeNetworkOnly),
            "info" to (418 to Problem.PhotoPackMissing),
            "me" to (503 to Problem.LoginCheckFailed),
            "me" to (403 to Problem.HomeNetworkOnly),
            "folders" to (500 to Problem.ServerFailed),
            "photos:" to (502 to Problem.PhotoPackDown),
            // Only what nothing else stands for is the sentence for the unexpected.
            "me" to (418 to Problem.Unexpected),
        )
        for ((step, case) in cases) {
            val (status, problem) = case
            val server = Server().apply { this.status[step] = status }
            val c = controller(server)
            c.start()
            val state = settled(c)
            assertEquals(LibraryPhase.Failed, state.phase, "$step $status")
            assertEquals(problem, state.problem, "$step $status")
        }
    }

    @Test
    fun aPackageThatIsNotThereIsSaidSoWhateverDsmAnswersForTheStepThatFails() = runTest {
        // DSM's own page, nothing at all, a 404 with or without a page, a redirect, no content.
        val answers = listOf(
            200 to "<html><body>DSM</body></html>",
            200 to "",
            204 to "",
            404 to "<html><head><title>404 Not Found</title></head></html>",
            404 to "",
            302 to "",
        )
        for ((code, body) in answers) {
            for (step in listOf("info", "me", "folders", "photos:")) {
                val server = Server().apply { replies[step] = code to body }
                val c = controller(server)
                c.start()
                val state = settled(c)
                assertEquals(LibraryPhase.Failed, state.phase, "$step $code '$body'")
                assertEquals(Problem.PhotoPackMissing, state.problem, "$step $code '$body'")
                assertTrue(state.photos.isEmpty(), "$step $code '$body'")
            }
        }
    }

    @Test
    fun aNasThatNeverAnswersIsGivenUpOnAndSaidToBeUnreachable() = runTest {
        val server = Server().apply { hang = true }
        val client = HttpClient(MockEngine(server.handler)) { install(HttpTimeout) { requestTimeoutMillis = 100 } }
        val c = LibraryController(PhotoPackApi(client, session), this)
        c.start()
        val state = settled(c)
        assertEquals(LibraryPhase.Failed, state.phase)
        assertEquals(Problem.Unreachable, state.problem)
        assertTrue(state.photos.isEmpty())
        client.close()
    }

    @Test
    fun somethingThatIsNotPhotoPackIsSaid() = runTest {
        val other = Server().apply { infoName = "SomethingElse" }
        val first = controller(other)
        first.start()
        assertEquals(Problem.PhotoPackMissing, settled(first).problem)
    }

    @Test
    fun aServerThatIsOlderOrNewerThanTheAppIsToldApart() = runTest {
        val cases = listOf(
            "v2" to Problem.ServerTooNew,
            "v10" to Problem.ServerTooNew,
            "v0" to Problem.ServerTooOld,
            // A version that cannot be compared: only that the two do not fit together can be said.
            "2" to Problem.ServerVersion,
            "latest" to Problem.ServerVersion,
            "" to Problem.ServerVersion,
        )
        for ((api, problem) in cases) {
            val server = Server().apply { infoApi = api }
            val c = controller(server)
            c.start()
            val state = settled(c)
            assertEquals(LibraryPhase.Failed, state.phase, "'$api'")
            assertEquals(problem, state.problem, "'$api'")
            assertEquals(listOf("info"), server.requests, "'$api'") // it does not go on asking
        }
    }

    @Test
    fun aLibraryThatPhotoPackIsStillReadingIsSaidSoAndNotNoPhotos() = runTest {
        val server = Server().apply {
            noPhotos = true
            reading = true
        }
        val c = controller(server)
        c.start()
        val state = settled(c)
        assertEquals(LibraryPhase.Failed, state.phase)
        assertEquals(Problem.StillReading, state.problem)
        assertTrue(state.photos.isEmpty())
        assertEquals(listOf("f1"), state.folders.map { it.id })
        assertEquals(listOf("info", "me", "folders", "photos:"), server.requests)
    }

    @Test
    fun thePhotosThatHaveComeStayAndTheSentenceIsSaidWithThem() = runTest {
        val server = Server().apply { reading = true }
        val c = controller(server)
        c.start()
        val state = settled(c)
        assertEquals(LibraryPhase.Failed, state.phase)
        assertEquals(Problem.StillReading, state.problem)
        assertEquals(listOf("p1", "p2", "p3"), state.photos.map { it.id })
    }

    @Test
    fun everybodyIsToldThatThePhotosAreStillBeingRead() = runTest {
        val server = Server().apply {
            noPhotos = true
            reading = true
            admin = false
        }
        val c = controller(server)
        c.start()
        val state = settled(c)
        assertEquals(Problem.StillReading, state.problem)
        assertEquals(false, state.me?.isAdmin)
    }

    @Test
    fun whenNothingIsBeingReadAnEmptyLibraryIsJustEmpty() = runTest {
        val server = Server().apply { noPhotos = true }
        val c = controller(server)
        c.start()
        val state = settled(c)
        assertEquals(LibraryPhase.Ready, state.phase)
        assertTrue(state.complete)
        assertNull(state.problem)
        assertTrue(state.photos.isEmpty())
        assertEquals(listOf("f1"), state.folders.map { it.id })
    }

    @Test
    fun tryingAgainAfterTheFirstReadingHasFinishedShowsTheWholeLibrary() = runTest {
        val server = Server().apply {
            noPhotos = true
            reading = true
        }
        val c = controller(server)
        c.start()
        assertEquals(Problem.StillReading, settled(c).problem)
        server.noPhotos = false
        server.reading = false
        c.retry()
        val again = settled(c)
        assertEquals(LibraryPhase.Ready, again.phase)
        assertTrue(again.complete)
        assertNull(again.problem)
        assertEquals(listOf("p1", "p2", "p3"), again.photos.map { it.id })
    }

    @Test
    fun aFailureInALaterPageKeepsWhatCameBefore() = runTest {
        val server = Server().apply { status["photos:c1"] = 502 }
        val c = controller(server)
        c.start()
        val state = settled(c)
        assertEquals(LibraryPhase.Failed, state.phase)
        assertEquals(Problem.PhotoPackDown, state.problem)
        assertEquals(listOf("p1", "p2"), state.photos.map { it.id })
        assertEquals(false, state.complete)
    }

    @Test
    fun anEndedLoginIsReportedOnceSoTheAppCanLogInAgain() = runTest {
        val server = Server().apply { status["me"] = 401 }
        var ended = 0
        val c = controller(server) { ended++ }
        c.start()
        val state = settled(c)
        assertEquals(Problem.SessionEnded, state.problem)
        assertEquals(1, ended)
    }

    @Test
    fun tryingAgainReadsEverythingAndDoesNotAddTheSamePhotosTwice() = runTest {
        val server = Server().apply { down = true }
        val c = controller(server)
        c.start()
        assertEquals(LibraryPhase.Failed, settled(c).phase)
        server.down = false
        c.retry()
        val again = settled(c)
        assertEquals(LibraryPhase.Ready, again.phase)
        assertNull(again.problem)
        assertEquals(listOf("p1", "p2", "p3"), again.photos.map { it.id })
        // And once more, with the photos already on the screen.
        c.retry()
        assertEquals(listOf("p1", "p2", "p3"), settled(c).photos.map { it.id })
    }

    @Test
    fun aSecondStartWhileReadingDoesNothing() = runTest {
        val server = Server().apply { secondPageGate = CompletableDeferred() }
        val c = controller(server)
        c.start()
        firstPage(c)
        c.start()
        c.retry()
        runCurrent()
        assertEquals(1, server.requests.count { it == "info" })
        server.secondPageGate!!.complete(Unit)
        assertTrue(settled(c).complete)
    }

    @Test
    fun aServerThatKeepsGivingTheSameCursorIsAFailure() = runTest {
        val server = Server().apply { loopingCursor = true }
        val c = controller(server)
        c.start()
        val state = settled(c)
        assertEquals(LibraryPhase.Failed, state.phase)
        assertEquals(Problem.ServerFailed, state.problem)
        assertNotNull(state.photos.firstOrNull())
    }

    @Test
    fun stoppingEndsTheReading() = runTest {
        val server = Server().apply { secondPageGate = CompletableDeferred() }
        val c = controller(server)
        c.start()
        firstPage(c)
        c.stop()
        server.secondPageGate!!.complete(Unit)
        runCurrent()
        assertEquals(false, c.state.value.complete)
        assertEquals(2, c.state.value.photos.size)
    }
}
