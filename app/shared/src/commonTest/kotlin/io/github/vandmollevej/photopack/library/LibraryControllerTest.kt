package io.github.vandmollevej.photopack.library

import io.github.vandmollevej.photopack.net.PhotoPackApi
import io.github.vandmollevej.photopack.net.Problem
import io.github.vandmollevej.photopack.net.Session
import io.github.vandmollevej.photopack.net.jsonHeaders
import io.github.vandmollevej.photopack.net.mockClient
import io.ktor.client.engine.mock.MockRequestHandler
import io.ktor.client.engine.mock.respond
import io.ktor.http.HttpStatusCode
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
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
        val status = mutableMapOf<String, Int>() // the end of the path (info, me, folders) or "photos:<cursor>" -> status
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
            val forced = status[key]
            if (forced != null) {
                respond("", HttpStatusCode.fromValue(forced))
            } else {
                when (name) {
                    "info" -> respond("""{"name":"$infoName","version":"0.1.0","api":"$infoApi"}""", HttpStatusCode.OK, jsonHeaders())
                    "me" -> respond("""{"id":"u1","name":"Peter","is_admin":true,"groups":["administrators"]}""", HttpStatusCode.OK, jsonHeaders())
                    "folders" -> respond(
                        """[{"id":"f1","name":"family","kind":"shared","rights":{"read":true,"upload":true,"delete":true,"share":false}}]""",
                        HttpStatusCode.OK,
                        jsonHeaders(),
                    )
                    else -> when {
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
            "me" to (503 to Problem.LoginCheckFailed),
            "folders" to (500 to Problem.ServerFailed),
            "photos:" to (502 to Problem.PhotoPackDown),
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
    fun somethingThatIsNotPhotoPackOrAnotherVersionIsSaid() = runTest {
        val other = Server().apply { infoName = "SomethingElse" }
        val first = controller(other)
        first.start()
        assertEquals(Problem.PhotoPackMissing, settled(first).problem)
        val newer = Server().apply { infoApi = "v2" }
        val second = controller(newer)
        second.start()
        assertEquals(Problem.ServerVersion, settled(second).problem)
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
