package io.github.vandmollevej.photopack.library

import io.github.vandmollevej.photopack.net.PhotoPackApi
import io.github.vandmollevej.photopack.net.PlaceAction
import io.github.vandmollevej.photopack.net.Problem
import io.github.vandmollevej.photopack.net.Session
import io.github.vandmollevej.photopack.net.jsonHeaders
import io.github.vandmollevej.photopack.net.mockClient
import io.ktor.client.engine.mock.MockRequestHandler
import io.ktor.client.engine.mock.respond
import io.ktor.http.HttpStatusCode
import io.ktor.http.content.TextContent
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

@OptIn(ExperimentalCoroutinesApi::class)
class GeotagsControllerTest {
    private val session = Session("https://nas.example.net:5001", "peter", "SID-ABCD1234", "TOKEN-ABCD1")

    private val denmark = OpenPlace("DK", "Denmark", null, "2019-03-01T10:00:00Z", "2021-07-02T10:00:00Z")
    private val noPlace = OpenPlace(null, "", null, "2018-01-01T00:00:00Z", "2018-12-31T00:00:00Z")

    /** A made-up PhotoPack behind DSM, with a way to break each part. */
    private class Server {
        var down = false
        val status = mutableMapOf<String, Int>() // "GET /places", "POST /geotags", ... -> status
        var changeAnswer = """{"batch_id":"b1","changed":2,"failed":[]}"""
        val requests = mutableListOf<String>()
        val bodies = mutableListOf<JsonObject>()

        private fun photo(id: String, day: Int) =
            """{"id":"$id","taken_at":"2020-01-0${day}T10:00:00Z","media":"photo","screenshot":false,"width":4,"height":3}"""

        val handler: MockRequestHandler = { request ->
            val path = request.url.encodedPath.removePrefix("/photopack/api/v1")
            val p = request.url.parameters
            val label = buildString {
                append(request.method.value).append(' ').append(path)
                for (name in listOf("country", "place", "no_place", "from", "to", "cursor")) {
                    p[name]?.let { append(' ').append(name).append('=').append(it) }
                }
            }
            requests += label
            (request.body as? TextContent)?.let { bodies += Json.parseToJsonElement(it.text) as JsonObject }
            if (down) throw RuntimeException("Failed to connect to nas.example.net")
            val forced = status["${request.method.value} $path"]
            when {
                forced != null -> respond("", HttpStatusCode.fromValue(forced))
                path == "/places" -> respond(
                    """{"countries":[{"code":"DK","name":"Denmark","count":3,"first":"2019-03-01T10:00:00Z","last":"2021-07-02T10:00:00Z",
                        "places":[{"name":"Copenhagen","count":2}]}],
                       "no_place":{"count":2,"first":"2018-01-01T00:00:00Z","last":"2018-12-31T00:00:00Z"}}""",
                    HttpStatusCode.OK,
                    jsonHeaders(),
                )
                path == "/countries" -> respond("""[{"code":"DK","name":"Denmark"},{"code":"FR","name":"France"}]""", HttpStatusCode.OK, jsonHeaders())
                path == "/photos" -> when {
                    p["from"] != null -> respond("""{"items":[${photo("y1", 5)}]}""", HttpStatusCode.OK, jsonHeaders())
                    p["no_place"] == "true" -> respond("""{"items":[${photo("n1", 3)},${photo("n2", 2)}]}""", HttpStatusCode.OK, jsonHeaders())
                    p["cursor"] == null -> respond("""{"items":[${photo("p1", 4)},${photo("p2", 3)}],"next_cursor":"c1"}""", HttpStatusCode.OK, jsonHeaders())
                    else -> respond("""{"items":[${photo("p3", 2)}]}""", HttpStatusCode.OK, jsonHeaders())
                }
                path == "/geotags" -> respond(changeAnswer, HttpStatusCode.OK, jsonHeaders())
                path.endsWith("/undo") -> respond("""{"restored":2,"skipped":0}""", HttpStatusCode.OK, jsonHeaders())
                else -> respond("", HttpStatusCode.NotFound)
            }
        }
    }

    private fun TestScope.controller(server: Server, onSessionEnded: () -> Unit = {}) =
        GeotagsController(PhotoPackApi(mockClient(server.handler), session), this, onSessionEnded)

    // The made-up server answers on another thread, so after runCurrent() the test waits for the state it expects.
    private suspend fun TestScope.until(c: GeotagsController, condition: (GeotagsState) -> Boolean): GeotagsState {
        runCurrent()
        return c.state.first(condition)
    }

    private suspend fun TestScope.listed(c: GeotagsController): GeotagsState = until(c) { it.phase == GeotagsPhase.Ready && it.summary != null }

    private suspend fun TestScope.photosOf(c: GeotagsController): GeotagsState = until(c) { it.photosComplete }

    @Test
    fun theListOfPlacesIsRead() = runTest {
        val server = Server()
        val c = controller(server)
        assertEquals(GeotagsPhase.Loading, c.state.value.phase)
        c.start()
        val state = listed(c)
        assertNull(state.problem)
        assertEquals(listOf("DK"), state.summary?.countries?.map { it.code })
        assertEquals(2, state.summary?.noPlace?.count)
        assertEquals(listOf("GET /places"), server.requests)
        c.stop()
    }

    @Test
    fun aPlaceThatCannotBeReadIsAFailureAndNeverAnEmptyList() = runTest {
        for ((status, problem) in listOf(502 to Problem.PhotoPackDown, 503 to Problem.LoginCheckFailed, 500 to Problem.ServerFailed)) {
            val server = Server().apply { this.status["GET /places"] = status }
            val c = controller(server)
            c.start()
            val state = until(c) { it.phase == GeotagsPhase.Failed }
            assertEquals(problem, state.problem, "status $status")
            assertNull(state.summary)
        }
        val down = Server().apply { down = true }
        val c = controller(down)
        c.start()
        assertEquals(Problem.Unreachable, until(c) { it.phase == GeotagsPhase.Failed }.problem)
        // Asking again, when the server is back, gives the list.
        down.down = false
        c.retry()
        assertEquals(listOf("DK"), listed(c).summary?.countries?.map { it.code })
    }

    @Test
    fun aLoginThatDsmHasEndedIsToldToTheApp() = runTest {
        var ended = 0
        val server = Server().apply { status["GET /places"] = 401 }
        val c = controller(server) { ended++ }
        c.start()
        assertEquals(Problem.SessionEnded, until(c) { it.phase == GeotagsPhase.Failed }.problem)
        assertEquals(1, ended)
    }

    @Test
    fun thePhotosOfACountryComePageByPage() = runTest {
        val server = Server()
        val c = controller(server)
        c.start()
        listed(c)
        c.open(denmark)
        val state = photosOf(c)
        assertEquals(listOf("p1", "p2", "p3"), state.photos.map { it.id })
        assertEquals(denmark, state.open)
        assertNull(state.year)
        assertEquals(GeotagsPhase.Ready, state.photosPhase)
        assertTrue("GET /photos country=DK" in server.requests)
        assertTrue("GET /photos country=DK cursor=c1" in server.requests)
        assertEquals(listOf(2021, 2020, 2019), denmark.years)
    }

    @Test
    fun thePhotosThatHaveNoPlaceAreAskedForAsSuch() = runTest {
        val server = Server()
        val c = controller(server)
        c.start()
        listed(c)
        c.open(noPlace)
        assertEquals(listOf("n1", "n2"), photosOf(c).photos.map { it.id })
        assertTrue("GET /photos no_place=true" in server.requests)
        assertEquals(listOf(2018), noPlace.years)
    }

    @Test
    fun aPlaceInACountryIsAskedForWithTheCountryAndThePlace() = runTest {
        val server = Server()
        val c = controller(server)
        c.start()
        listed(c)
        c.open(denmark.copy(place = "Copenhagen"))
        photosOf(c)
        assertTrue("GET /photos country=DK place=Copenhagen" in server.requests)
    }

    @Test
    fun aYearNarrowsThePhotosAndEveryYearBringsThemBack() = runTest {
        val server = Server()
        val c = controller(server)
        c.start()
        listed(c)
        c.open(denmark)
        photosOf(c)

        c.chooseYear(2020)
        val narrowed = until(c) { it.year == 2020 && it.photosComplete }
        assertEquals(listOf("y1"), narrowed.photos.map { it.id })
        assertTrue("GET /photos country=DK from=2020-01-01T00:00:00Z to=2021-01-01T00:00:00Z" in server.requests)

        c.chooseYear(null)
        val all = until(c) { it.year == null && it.photosComplete }
        assertEquals(listOf("p1", "p2", "p3"), all.photos.map { it.id })
    }

    @Test
    fun aYearBeforeTheYear1000IsWrittenWithFourDigits() = runTest {
        val server = Server()
        val c = controller(server)
        c.start()
        listed(c)
        c.open(denmark)
        photosOf(c)
        c.chooseYear(999)
        until(c) { it.year == 999 && it.photosComplete }
        assertTrue("GET /photos country=DK from=0999-01-01T00:00:00Z to=1000-01-01T00:00:00Z" in server.requests)
    }

    @Test
    fun backGoesToTheListOfPlacesAndReadsItAgain() = runTest {
        val server = Server()
        val c = controller(server)
        assertFalse(c.back(), "nothing is open, so the screen is to be closed")
        c.start()
        listed(c)
        c.open(denmark)
        photosOf(c)
        assertTrue(c.back())
        val state = until(c) { it.open == null && it.phase == GeotagsPhase.Ready }
        assertTrue(state.photos.isEmpty())
        assertEquals(2, server.requests.count { it == "GET /places" })
        assertFalse(c.back())
    }

    @Test
    fun aPhotosListThatFailsSaysSoAndKeepsWhatCame() = runTest {
        val server = Server()
        val c = controller(server)
        c.start()
        listed(c)
        server.status["GET /photos"] = 502
        c.open(denmark)
        val state = until(c) { it.photosPhase == GeotagsPhase.Failed }
        assertEquals(Problem.PhotoPackDown, state.photosProblem)
        assertFalse(state.photosComplete)
        // The list of places is still there.
        assertEquals(listOf("DK"), state.summary?.countries?.map { it.code })
        server.status.remove("GET /photos")
        c.retry()
        assertEquals(3, photosOf(c).photos.size)
    }

    @Test
    fun aPlaceIsGivenAndThenEverythingIsReadAgain() = runTest {
        val server = Server()
        val c = controller(server)
        c.start()
        listed(c)
        c.open(noPlace)
        photosOf(c)

        c.change(listOf("n1", "n2"), PlaceAction.Set, "FR", "Paris")
        val state = until(c) { it.change != null && !it.working }
        assertEquals(ChangeNote(listOf("b1"), 2, 0, PlaceAction.Set), state.change)
        assertNull(state.photosProblem)

        val sent = server.bodies.single()
        assertEquals(JsonArray(listOf(JsonPrimitive("n1"), JsonPrimitive("n2"))), sent["photo_ids"])
        assertEquals(JsonPrimitive("set"), sent["action"])
        assertEquals(JsonPrimitive("FR"), sent["country"])
        assertEquals(JsonPrimitive("Paris"), sent["place"])
        // The places and the photos were read again, so the photos that left the place are gone from it.
        assertEquals(2, server.requests.count { it == "GET /places" })
        assertEquals(2, server.requests.count { it == "GET /photos no_place=true" })
    }

    @Test
    fun aChangeThatDoesNotReachEveryPhotoSaysHowManyWereNot() = runTest {
        val server = Server().apply { changeAnswer = """{"batch_id":"b2","changed":1,"failed":[{"photo_id":"n2","error":"not allowed"}]}""" }
        val c = controller(server)
        c.start()
        listed(c)
        c.open(noPlace)
        photosOf(c)
        c.change(listOf("n1", "n2"), PlaceAction.Clear)
        assertEquals(ChangeNote(listOf("b2"), 1, 1, PlaceAction.Clear), until(c) { it.change != null && !it.working }.change)
    }

    @Test
    fun aChangeThatFailsIsSaidAndNothingIsHidden() = runTest {
        val server = Server().apply { status["POST /geotags"] = 503 }
        val c = controller(server)
        c.start()
        listed(c)
        c.open(denmark)
        photosOf(c)
        c.change(listOf("p1"), PlaceAction.Reset)
        val state = until(c) { it.photosProblem != null && !it.working }
        assertEquals(Problem.LoginCheckFailed, state.photosProblem)
        assertNull(state.change)
        // What it said about the photos before is still there.
        assertEquals(3, state.photos.size)
    }

    @Test
    fun aChangeOfManyPhotosIsSentInPieces() = runTest {
        val server = Server()
        val c = controller(server)
        c.start()
        listed(c)
        c.open(noPlace)
        photosOf(c)
        val many = (0..10_000).map { "p$it" } + listOf("p0") // 10,001 photos, one of them twice
        c.change(many, PlaceAction.Clear)
        val state = until(c) { it.change != null && !it.working }
        assertEquals(2, server.requests.count { it == "POST /geotags" })
        assertEquals(10_000, (server.bodies[0]["photo_ids"] as JsonArray).size)
        assertEquals(1, (server.bodies[1]["photo_ids"] as JsonArray).size)
        assertEquals(4, state.change?.changed) // each answer of the made-up server says two
        assertEquals(listOf("b1", "b1"), state.change?.batchIds)
    }

    @Test
    fun aChangeIsUndoneAndForgotten() = runTest {
        val server = Server()
        val c = controller(server)
        c.start()
        listed(c)
        c.open(noPlace)
        photosOf(c)
        c.change(listOf("n1", "n2"), PlaceAction.Set, "FR")
        until(c) { it.change != null && !it.working }

        c.undo()
        val state = until(c) { it.change == null && !it.working }
        assertNull(state.photosProblem)
        assertTrue("POST /geotags/b1/undo" in server.requests)
        assertEquals(3, server.requests.count { it == "GET /places" }) // at the start, after the change, and after the undo
        c.undo() // there is nothing to undo now
        runCurrent()
        assertEquals(1, server.requests.count { it == "POST /geotags/b1/undo" })
    }

    @Test
    fun anUndoThatFailsKeepsTheChangeSoThatItCanBeTriedAgain() = runTest {
        val server = Server()
        val c = controller(server)
        c.start()
        listed(c)
        c.open(noPlace)
        photosOf(c)
        c.change(listOf("n1"), PlaceAction.Clear)
        until(c) { it.change != null && !it.working }
        server.status["POST /geotags/b1/undo"] = 502
        c.undo()
        val failed = until(c) { !it.working && it.photosProblem != null }
        assertEquals(Problem.PhotoPackDown, failed.photosProblem)
        assertEquals(listOf("b1"), failed.change?.batchIds)
        server.status.remove("POST /geotags/b1/undo")
        c.undo()
        assertNull(until(c) { it.change == null && !it.working }.photosProblem)
    }

    @Test
    fun theCountriesAreAskedForOnce() = runTest {
        val server = Server()
        val c = controller(server)
        c.loadCountries()
        c.loadCountries()
        val state = until(c) { it.countries.isNotEmpty() }
        assertEquals(listOf("DK", "FR"), state.countries.map { it.code })
        c.loadCountries()
        runCurrent()
        assertEquals(1, server.requests.count { it == "GET /countries" })
    }

    @Test
    fun nothingIsChangedWithoutPhotos() = runTest {
        val server = Server()
        val c = controller(server)
        c.change(emptyList(), PlaceAction.Clear)
        runCurrent()
        assertTrue(server.requests.isEmpty())
        assertNull(c.state.value.change)
    }
}
