package io.github.vandmollevej.photopack.net

import io.ktor.client.engine.mock.MockRequestHandleScope
import io.ktor.client.engine.mock.MockRequestHandler
import io.ktor.client.engine.mock.respond
import io.ktor.client.request.HttpRequestData
import io.ktor.http.ContentType
import io.ktor.http.HttpHeaders
import io.ktor.http.HttpMethod
import io.ktor.http.HttpStatusCode
import io.ktor.http.content.TextContent
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertIs
import kotlin.test.assertNull
import kotlin.test.assertTrue

class PlacesApiTest {
    private val session = Session(baseUrl = "https://nas.example.net:5001", account = "peter", sid = "SID-ABCD1234", synoToken = "TOKEN-ABCD1")

    private fun api(handler: MockRequestHandler) = PhotoPackApi(mockClient(handler), session)

    private fun MockRequestHandleScope.json(body: String, status: HttpStatusCode = HttpStatusCode.OK) =
        respond(body, status, jsonHeaders())

    private fun HttpRequestData.sentJson(): JsonObject = Json.parseToJsonElement((body as TextContent).text) as JsonObject

    @Test
    fun thePlacesAreReadAndWhatIsBrokenIsLeftOut() = runTest {
        val api = api {
            json(
                """{"countries":[
                    {"code":"DK","name":"Denmark","count":3,"first":"2019-03-01T10:00:00Z","last":"2021-07-02T10:00:00Z",
                     "places":[{"name":"Copenhagen","count":2},{"name":"Aarhus","count":1},{"count":9},"text"]},
                    {"code":"FR","count":1,"first":"2020-01-01T00:00:00Z","last":"2020-01-01T00:00:00Z","places":[]},
                    {"name":"No code","count":5},
                    "text"
                  ],
                  "no_place":{"count":4,"first":"2018-01-01T00:00:00Z","last":"2018-12-31T00:00:00Z"}}""",
            )
        }
        val summary = assertIs<ApiResult.Ok<PlacesSummary>>(api.places()).value
        assertEquals(listOf("DK", "FR"), summary.countries.map { it.code })
        val dk = summary.countries[0]
        assertEquals("Denmark", dk.name)
        assertEquals(3, dk.count)
        assertEquals("2019-03-01T10:00:00Z", dk.first)
        assertEquals("2021-07-02T10:00:00Z", dk.last)
        assertEquals(listOf(PlaceCount("Copenhagen", 2), PlaceCount("Aarhus", 1)), dk.places)
        assertEquals("FR", summary.countries[1].name) // a country without a name is named by its code
        assertEquals(NoPlace(4, "2018-01-01T00:00:00Z", "2018-12-31T00:00:00Z"), summary.noPlace)
    }

    @Test
    fun whenEveryPhotoHasAPlaceThereIsNoNoPlace() = runTest {
        val api = api { json("""{"countries":[]}""") }
        assertEquals(ApiResult.Ok(PlacesSummary(emptyList(), null)), api.places())
    }

    @Test
    fun thePlacesCarryTheSessionOfDsmAndAnythingElseIsAFailure() = runTest {
        var request: HttpRequestData? = null
        val ok = api {
            request = it
            json("""{"countries":[]}""")
        }
        ok.places()
        val seen = checkNotNull(request)
        assertEquals("/photopack/api/v1/places", seen.url.encodedPath)
        assertEquals("id=SID-ABCD1234", seen.headers[HttpHeaders.Cookie])
        assertEquals("TOKEN-ABCD1", seen.headers["X-SYNO-TOKEN"])

        assertEquals(ApiResult.Failed(Problem.SessionEnded), api { respond("", HttpStatusCode.Unauthorized) }.places())
        assertEquals(ApiResult.Failed(Problem.PhotoPackMissing), api { respond("<html>DSM</html>", HttpStatusCode.OK) }.places())
        assertEquals(ApiResult.Failed(Problem.ServerVersion), api { json("""{"hello":"world"}""") }.places())
        assertEquals(ApiResult.Failed(Problem.Unreachable), api { throw RuntimeException("Failed to connect to nas.example.net") }.places())
    }

    @Test
    fun aListOfPhotosCanBeAskedForByCountryPlaceAndPeriod() = runTest {
        val queries = mutableListOf<HttpRequestData>()
        val api = api {
            queries += it
            json("""{"items":[]}""")
        }
        api.photos(null)
        api.photos("C1", limit = 50, filter = PhotoFilter(country = "DK", place = "Copenhagen", from = "2019-01-01T00:00:00Z", to = "2020-01-01T00:00:00Z"))
        api.photos(null, filter = PhotoFilter(noPlace = true))

        assertEquals("limit=500", queries[0].url.encodedQuery) // nothing is added when nothing is asked for
        val second = queries[1].url.parameters
        assertEquals("50", second["limit"])
        assertEquals("C1", second["cursor"])
        assertEquals("DK", second["country"])
        assertEquals("Copenhagen", second["place"])
        assertEquals("2019-01-01T00:00:00Z", second["from"])
        assertEquals("2020-01-01T00:00:00Z", second["to"])
        assertNull(second["no_place"])
        val third = queries[2].url.parameters
        assertEquals("true", third["no_place"])
        assertNull(third["country"])
    }

    @Test
    fun theCountriesAreRead() = runTest {
        val api = api { json("""[{"code":"DK","name":"Denmark"},{"code":"FR"},{"name":"No code"},7]""") }
        val countries = assertIs<ApiResult.Ok<List<CountryName>>>(api.countries()).value
        assertEquals(listOf(CountryName("DK", "Denmark"), CountryName("FR", "FR")), countries)
    }

    @Test
    fun aPlaceIsGivenWithAPostOfJsonThatHoldsTheCountryAndThePlaceAndNeverAnAddressOfTheSession() = runTest {
        var request: HttpRequestData? = null
        val api = api {
            request = it
            json("""{"batch_id":"b1","changed":2,"failed":[{"photo_id":"p3","error":"not allowed"},{"nope":1}]}""")
        }
        val result = assertIs<ApiResult.Ok<PlaceChange>>(api.changePlaces(listOf("p1", "p2", "p3"), PlaceAction.Set, "FR", "  Paris ")).value
        assertEquals(PlaceChange("b1", 2, listOf(FailedPhoto("p3", "not allowed"))), result)

        val seen = checkNotNull(request)
        assertEquals(HttpMethod.Post, seen.method)
        assertEquals("/photopack/api/v1/geotags", seen.url.encodedPath)
        assertEquals("id=SID-ABCD1234", seen.headers[HttpHeaders.Cookie])
        assertEquals("TOKEN-ABCD1", seen.headers["X-SYNO-TOKEN"])
        assertEquals(ContentType.Application.Json, (seen.body as TextContent).contentType?.withoutParameters())
        assertTrue("SID" !in seen.url.toString() && "TOKEN" !in seen.url.toString(), seen.url.toString())
        val sent = seen.sentJson()
        assertEquals(JsonArray(listOf("p1", "p2", "p3").map { JsonPrimitive(it) }), sent["photo_ids"])
        assertEquals(JsonPrimitive("set"), sent["action"])
        assertEquals(JsonPrimitive("FR"), sent["country"])
        assertEquals(JsonPrimitive("Paris"), sent["place"])
    }

    @Test
    fun takingAPlaceAwayAndGivingItBackSendNoCountryAndNoPlace() = runTest {
        val sent = mutableListOf<JsonObject>()
        val api = api {
            sent += it.sentJson()
            json("""{"changed":1,"failed":[]}""")
        }
        val cleared = assertIs<ApiResult.Ok<PlaceChange>>(api.changePlaces(listOf("p1"), PlaceAction.Clear, country = "FR", place = "Paris")).value
        assertNull(cleared.batchId)
        api.changePlaces(listOf("p1"), PlaceAction.Reset)
        assertEquals(JsonPrimitive("clear"), sent[0]["action"])
        assertEquals(JsonPrimitive("reset"), sent[1]["action"])
        for (body in sent) {
            assertNull(body["country"])
            assertNull(body["place"])
        }
        // A place that is only blanks is no place.
        api.changePlaces(listOf("p1"), PlaceAction.Set, "FR", "   ")
        assertNull(sent[2]["place"])
        assertEquals(JsonPrimitive("FR"), sent[2]["country"])
    }

    @Test
    fun aChangeThatTheServerRefusesOrBreaksIsAFailure() = runTest {
        assertEquals(ApiResult.Failed(Problem.SessionEnded), api { respond("", HttpStatusCode.Unauthorized) }.changePlaces(listOf("p"), PlaceAction.Clear))
        assertEquals(ApiResult.Failed(Problem.Unexpected), api { json("""{"error":"x"}""", HttpStatusCode.BadRequest) }.changePlaces(listOf("p"), PlaceAction.Clear))
        assertEquals(ApiResult.Failed(Problem.ServerVersion), api { json("""{"hello":"world"}""") }.changePlaces(listOf("p"), PlaceAction.Clear))
        assertEquals(ApiResult.Failed(Problem.Unreachable), api { throw RuntimeException("Failed to connect to nas.example.net") }.changePlaces(listOf("p"), PlaceAction.Clear))
    }

    @Test
    fun aChangeIsTakenBackWithAPostToItsOwnAddress() = runTest {
        var request: HttpRequestData? = null
        val api = api {
            request = it
            json("""{"restored":2,"skipped":1}""")
        }
        assertEquals(ApiResult.Ok(UndoResult(2, 1)), api.undoPlaces("b 1/2"))
        val seen = checkNotNull(request)
        assertEquals(HttpMethod.Post, seen.method)
        assertEquals("/photopack/api/v1/geotags/b%201%2F2/undo", seen.url.encodedPath)
        assertEquals("id=SID-ABCD1234", seen.headers[HttpHeaders.Cookie])
    }

    @Test
    fun aChangeThatHasBeenUndoneAlreadyGivesNothingBackAndIsNoFailure() = runTest {
        assertEquals(ApiResult.Ok(UndoResult(0, 0)), api { json("""{"error":"this change has been undone already"}""", HttpStatusCode.Conflict) }.undoPlaces("b1"))
        assertIs<ApiResult.Failed>(api { json("""{"error":"not found"}""", HttpStatusCode.NotFound) }.undoPlaces("b1"))
        assertEquals(ApiResult.Failed(Problem.SessionEnded), api { respond("", HttpStatusCode.Unauthorized) }.undoPlaces("b1"))
    }
    @Test
    fun aPositionAndTheWishToWriteTheFilesAreSentTogetherAndTheAnswerSaysWhatWasWritten() = runTest {
        var request: HttpRequestData? = null
        val api = api {
            request = it
            json("""{"batch_id":"b1","changed":3,"failed":[],"written":2,"not_written":[{"photo_id":"p3","error":"not supported"},{"nope":1}]}""")
        }
        val change = assertIs<ApiResult.Ok<PlaceChange>>(
            api.changePlaces(listOf("p1", "p2", "p3"), PlaceAction.Set, "FR", "Paris", PlacePosition(48.8566, 2.3522), writeFiles = true),
        ).value
        assertEquals(PlaceChange("b1", 3, emptyList(), written = 2, notWritten = listOf(FailedPhoto("p3", "not supported"))), change)
        val sent = checkNotNull(request).sentJson()
        assertEquals(JsonPrimitive(48.8566), sent["latitude"])
        assertEquals(JsonPrimitive(2.3522), sent["longitude"])
        assertEquals(JsonPrimitive(true), sent["write_files"])
    }

    @Test
    fun theFilesAreNeverAskedToBeWrittenWithoutAPositionOrForAnythingButAPlaceThatIsGiven() = runTest {
        val sent = mutableListOf<JsonObject>()
        val api = api {
            sent += it.sentJson()
            json("""{"changed":1,"failed":[]}""")
        }
        api.changePlaces(listOf("p"), PlaceAction.Set, "FR", writeFiles = true)
        api.changePlaces(listOf("p"), PlaceAction.Clear, "FR", position = PlacePosition(1.0, 2.0), writeFiles = true)
        api.changePlaces(listOf("p"), PlaceAction.Set, "FR", position = PlacePosition(1.0, 2.0))
        for (body in sent.take(2)) {
            assertNull(body["write_files"])
            assertNull(body["latitude"])
        }
        assertEquals(JsonPrimitive(1.0), sent[2]["latitude"]) // a position alone is sent, and no file is asked for
        assertNull(sent[2]["write_files"])
    }

    @Test
    fun citiesAreAskedForByTextAndReadWithTheirPosition() = runTest {
        var request: HttpRequestData? = null
        val api = api {
            request = it
            json(
                """[{"name":"Paris","country":"FR","country_name":"France","latitude":48.8566,"longitude":2.3522,"population":2138551},
                    {"name":"Paris","country":"US","latitude":33.66,"longitude":-95.55},
                    {"country":"DK"},
                    {"name":"Nowhere","country":"XX","latitude":"north","longitude":1},
                    7]""",
            )
        }
        val cities = assertIs<ApiResult.Ok<List<CityMatch>>>(api.cities("Par is", limit = 5)).value
        assertEquals(
            listOf(
                CityMatch("Paris", "FR", "France", PlacePosition(48.8566, 2.3522), 2138551L),
                CityMatch("Paris", "US", "US", PlacePosition(33.66, -95.55), 0L),
            ),
            cities,
        )
        val seen = checkNotNull(request)
        assertEquals("/photopack/api/v1/cities", seen.url.encodedPath)
        assertEquals("Par is", seen.url.parameters["q"])
        assertEquals("5", seen.url.parameters["limit"])
        assertEquals("id=SID-ABCD1234", seen.headers[HttpHeaders.Cookie])
        assertEquals(ApiResult.Failed(Problem.SessionEnded), api { respond("", HttpStatusCode.Unauthorized) }.cities("paris"))
    }

    @Test
    fun anUndoSaysHowManyFilesWereGivenBackWhatTheyHad() = runTest {
        val api = api { json("""{"restored":3,"skipped":0,"files_restored":2,"files_skipped":1}""") }
        assertEquals(ApiResult.Ok(UndoResult(3, 0, filesRestored = 2, filesSkipped = 1)), api.undoPlaces("b1"))
    }

}
