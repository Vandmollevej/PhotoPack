package io.github.vandmollevej.photopack.library

import io.github.vandmollevej.photopack.net.PhotoPackApi
import io.github.vandmollevej.photopack.net.PlaceAction
import io.github.vandmollevej.photopack.net.PlacePosition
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
                for (name in listOf("country", "place", "no_place", "from", "to", "cursor", "q")) {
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
                path == "/cities" -> respond(
                    """[{"name":"Paris","country":"FR","country_name":"France","latitude":48.8566,"longitude":2.3522,"population":2138551}]""",
                    HttpStatusCode.OK,
                    jsonHeaders(),
                )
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
        assertNull(state.period)
        assertEquals(GeotagsPhase.Ready, state.photosPhase)
        assertTrue("GET /photos country=DK" in server.requests)
        assertTrue("GET /photos country=DK cursor=c1" in server.requests)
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
    fun aPeriodNarrowsThePhotosAndEveryPeriodBringsThemBack() = runTest {
        val server = Server()
        val c = controller(server)
        c.start()
        listed(c)
        c.open(denmark)
        photosOf(c)

        val year2020 = Period(1_577_836_800_000L, 1_609_372_800_000L) // 2020-01-01 to 2020-12-31, both days included
        c.choosePeriod(year2020)
        val narrowed = until(c) { it.period == year2020 && it.photosComplete }
        assertEquals(listOf("y1"), narrowed.photos.map { it.id })
        assertTrue("GET /photos country=DK from=2020-01-01T00:00:00Z to=2021-01-01T00:00:00Z" in server.requests)

        c.choosePeriod(null)
        val all = until(c) { it.period == null && it.photosComplete }
        assertEquals(listOf("p1", "p2", "p3"), all.photos.map { it.id })
    }

    @Test
    fun aPeriodIsWrittenAsDaysAndAsTheMomentsThatBoundIt() {
        assertEquals("1970-01-01", dateText(0))
        assertEquals("2020-02-29", dateText(1_582_934_400_000L)) // a leap day
        val one = Period(1_582_934_400_000L, 1_582_934_400_000L)
        assertEquals("2020-02-29", one.text)
        assertEquals("2020-02-29T00:00:00Z", one.from)
        assertEquals("2020-03-01T00:00:00Z", one.to) // the first moment after the last day
        val many = Period(1_577_836_800_000L, 1_609_372_800_000L)
        assertEquals("2020-01-01 – 2020-12-31", many.text)
        assertEquals("2021-01-01T00:00:00Z", many.to)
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
    @Test
    fun citiesAreLookedForByTheirNameAndAShortTextClearsThem() = runTest {
        val server = Server()
        val c = controller(server)
        c.searchCities("par")
        val found = until(c) { it.cities.isNotEmpty() }
        assertEquals(listOf("Paris"), found.cities.map { it.name })
        assertEquals("par", found.citiesFor)
        assertEquals("France", found.cities[0].countryName)
        assertEquals(48.8566, found.cities[0].position.latitude)
        assertTrue("GET /cities q=par" in server.requests)
        c.searchCities(" p ")
        runCurrent()
        assertTrue(c.state.value.cities.isEmpty())
        assertEquals("", c.state.value.citiesFor)
        assertEquals(1, server.requests.count { it.startsWith("GET /cities") }) // a short text is not asked for
    }

    @Test
    fun aPositionAndTheWishToWriteTheFilesAreSentAndWhatCameBackIsKept() = runTest {
        val server = Server().apply {
            changeAnswer = """{"batch_id":"b1","changed":2,"failed":[],"written":1,"not_written":[{"photo_id":"n2","error":"not supported"}]}"""
        }
        val c = controller(server)
        c.start()
        listed(c)
        c.open(noPlace)
        photosOf(c)
        c.change(listOf("n1", "n2"), PlaceAction.Set, "FR", "Paris", PlacePosition(48.8566, 2.3522), writeFiles = true)
        val state = until(c) { it.change != null && !it.working }
        assertEquals(ChangeNote(listOf("b1"), 2, 0, PlaceAction.Set, written = 1, notWritten = 1), state.change)
        val sent = server.bodies.single()
        assertEquals(JsonPrimitive(48.8566), sent["latitude"])
        assertEquals(JsonPrimitive(2.3522), sent["longitude"])
        assertEquals(JsonPrimitive(true), sent["write_files"])
    }

    @Test
    fun theFilesAreOnlyAskedToBeWrittenWithAPositionAndInPiecesOfFiveHundred() = runTest {
        val server = Server()
        val c = controller(server)
        c.start()
        listed(c)
        c.open(noPlace)
        photosOf(c)
        val many = (0 until 1_201).map { "p$it" }
        c.change(many, PlaceAction.Set, "FR", "Paris", PlacePosition(48.8566, 2.3522), writeFiles = true)
        until(c) { it.change != null && !it.working }
        assertEquals(3, server.requests.count { it == "POST /geotags" })
        assertEquals(listOf(500, 500, 201), server.bodies.map { (it["photo_ids"] as JsonArray).size })

        // Without a position there is nothing to write: the wish is not sent, and the photos go in one piece.
        server.bodies.clear()
        c.change(many, PlaceAction.Set, "FR", writeFiles = true)
        until(c) { it.change != null && !it.working && server.bodies.isNotEmpty() }
        assertEquals(1, server.bodies.size)
        assertNull(server.bodies[0]["write_files"])
        assertNull(server.bodies[0]["latitude"])
    }

    @Test
    fun aPlaceOfTheCountryNarrowsThePhotosAndKeepsThePeriod() = runTest {
        val server = Server()
        val c = controller(server)
        c.start()
        listed(c)
        c.open(denmark)
        photosOf(c)
        val year2020 = Period(1_577_836_800_000L, 1_609_372_800_000L)
        c.choosePeriod(year2020)
        until(c) { it.period == year2020 && it.photosComplete }

        c.choosePlace("Copenhagen")
        val narrowed = until(c) { it.open?.place == "Copenhagen" && it.photosComplete }
        assertEquals(year2020, narrowed.period)
        assertTrue("GET /photos country=DK place=Copenhagen from=2020-01-01T00:00:00Z to=2021-01-01T00:00:00Z" in server.requests)

        c.choosePlace(null)
        val wide = until(c) { it.open?.place == null && it.photosComplete }
        assertEquals(year2020, wide.period)
        assertEquals("Denmark", wide.open?.name)
    }

    @Test
    fun theGroupWithNoPlaceHasNoPlacesToChooseFrom() = runTest {
        val server = Server()
        val c = controller(server)
        c.start()
        listed(c)
        c.open(noPlace)
        photosOf(c)
        server.requests.clear()
        c.choosePlace("Copenhagen")
        runCurrent()
        assertNull(c.state.value.open?.place)
        assertTrue(server.requests.isEmpty())
    }

    @Test
    fun aSearchThatCannotBeAnsweredIsSaidAndAskingAgainClearsIt() = runTest {
        val server = Server().apply { status["GET /cities"] = 500 }
        val c = controller(server)
        c.searchCities("par")
        assertEquals(Problem.ServerFailed, until(c) { it.lookupProblem != null }.lookupProblem)
        assertTrue(c.state.value.cities.isEmpty())
        assertEquals(GeotagsPhase.Ready, c.state.value.photosPhase) // the photos are not what failed

        server.status.remove("GET /cities")
        c.searchCities("pari")
        val found = until(c) { it.cities.isNotEmpty() }
        assertNull(found.lookupProblem)
        assertEquals("pari", found.citiesFor)
    }

    @Test
    fun aLoginThatDsmHasEndedDuringALookupLogsInAgain() = runTest {
        val server = Server().apply { status["GET /cities"] = 401 }
        var ended = 0
        val c = controller(server) { ended++ }
        c.searchCities("par")
        until(c) { it.lookupProblem == Problem.SessionEnded }
        assertEquals(1, ended)
    }

    @Test
    fun theDatePickerBeginsAtThePeriodOrAtTheOldestPhotoAndNeverAtAYearItCannotShow() {
        val year2020 = Period(1_577_836_800_000L, 1_609_372_800_000L)
        assertEquals(1_577_836_800_000L, pickerStart(year2020, "2019-03-01T10:00:00Z")) // the period that is chosen wins
        assertEquals(1_551_434_400_000L, pickerStart(null, "2019-03-01T10:00:00Z"))
        assertNull(pickerStart(null, "0001-01-01T00:00:00Z")) // a photo with a wrong date: the picker begins at today
        assertNull(pickerStart(null, "2150-01-01T00:00:00Z"))
        assertNull(pickerStart(null, "not a time"))
        assertNull(pickerStart(null, ""))
    }
}
