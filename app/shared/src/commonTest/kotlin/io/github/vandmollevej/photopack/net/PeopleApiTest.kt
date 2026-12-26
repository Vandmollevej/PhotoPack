package io.github.vandmollevej.photopack.net

import io.ktor.client.engine.mock.respond
import io.ktor.client.engine.mock.toByteArray
import io.ktor.client.request.HttpRequestData
import io.ktor.http.HttpMethod
import io.ktor.http.HttpStatusCode
import kotlinx.coroutines.test.runTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertIs
import kotlin.test.assertNull
import kotlin.test.assertTrue

class PeopleApiTest {
    private val session = Session(baseUrl = "https://nas.example.net:5001", account = "anna", sid = "SID-ABCD1234", synoToken = "TOKEN-ABCD1")

    private fun api(status: HttpStatusCode = HttpStatusCode.OK, body: String, seen: (HttpRequestData) -> Unit = {}) =
        PhotoPackApi(mockClient { request -> seen(request).let { respond(body, status, jsonHeaders()) } }, session)

    @Test
    fun thePeopleAreReadWithTheirCoverFacesAndCursors() = runTest {
        var request: HttpRequestData? = null
        val api = api(
            body = """{"items":[{"id":"p1","name":"Anna","faces":12,"photos":9,"cover_face_id":"f1"},
                {"id":"p2","name":null,"faces":3,"photos":3,"cover_face_id":null}],"next_cursor":"100"}""",
            seen = { request = it },
        )
        val page = assertIs<PeopleResult.Ok<PeoplePage>>(api.people(cursor = "50", limit = 100, minPhotos = 3)).value
        assertEquals(listOf("p1", "p2"), page.people.map { it.id })
        assertEquals("Anna", page.people[0].name)
        assertNull(page.people[1].name)
        assertEquals("f1", page.people[0].coverFaceId)
        assertNull(page.people[1].coverFaceId)
        assertEquals(9, page.people[0].photos)
        assertEquals("100", page.nextCursor)
        assertEquals(HttpMethod.Get, request?.method)
        assertEquals("/photopack/api/v1/people", request?.url?.encodedPath)
        assertEquals("limit=100&min_photos=3&cursor=50", request?.url?.encodedQuery)
        // The session goes in the cookie and the header, never in the address.
        assertEquals("id=SID-ABCD1234", request?.headers?.get("Cookie"))
        assertEquals("TOKEN-ABCD1", request?.headers?.get("X-SYNO-TOKEN"))
        assertTrue("SID-ABCD1234" !in request?.url.toString())
    }

    @Test
    fun theStatusSaysWhetherItIsOnAndHowFarItHasCome() = runTest {
        val api = api(
            body = """{"enabled":true,"state":"working","photos_total":200,"photos_done":50,"faces":31,"photos_with_faces":20,"can_set_up":true}""",
        )
        val status = assertIs<PeopleResult.Ok<PeopleStatus>>(api.peopleStatus()).value
        assertTrue(status.enabled)
        assertEquals("working", status.state)
        assertEquals(50, status.photosDone)
        assertEquals(200, status.photosTotal)
        assertEquals(31, status.faces)
        assertTrue(status.canSetUp)
    }

    @Test
    fun theStatusSaysHowFarTheFaceModelsAre() = runTest {
        val downloading = api(
            body = """{"enabled":true,"state":"preparing","photos_total":0,"photos_done":0,"faces":0,"photos_with_faces":0,"can_set_up":true,
                "models":{"state":"downloading","done":12000000,"total":38926091}}""",
        )
        val status = assertIs<PeopleResult.Ok<PeopleStatus>>(downloading.peopleStatus()).value
        assertEquals("preparing", status.state)
        assertEquals(FaceModels("downloading", 12_000_000, 38_926_091, null), status.models)

        val failed = api(
            body = """{"enabled":true,"state":"preparing","photos_total":0,"photos_done":0,"faces":0,"photos_with_faces":0,"can_set_up":true,
                "models":{"state":"failed","done":0,"total":38926091,"error":"the download address cannot be reached"}}""",
        )
        val models = assertIs<PeopleResult.Ok<PeopleStatus>>(failed.peopleStatus()).value.models
        assertEquals("failed", models.state)
        assertEquals("the download address cannot be reached", models.error)
    }

    @Test
    fun aServerThatSaysNothingAboutItsModelsIsTakenToHaveThem() = runTest {
        val api = api(body = """{"enabled":true,"state":"idle","photos_total":4,"photos_done":4,"faces":2,"photos_with_faces":2,"can_set_up":false}""")
        val status = assertIs<PeopleResult.Ok<PeopleStatus>>(api.peopleStatus()).value
        assertEquals(FaceModels.Ready, status.models)
    }

    @Test
    fun tryingTheDownloadAgainIsSwitchingOnAndNothingElse() = runTest {
        var request: HttpRequestData? = null
        var body = ""
        val api = PhotoPackApi(
            mockClient { r ->
                request = r
                body = r.body.toByteArray().decodeToString()
                respond(
                    """{"enabled":true,"paused":false,"state":"preparing","models":{"state":"downloading","done":0,"total":38926091},"folders":[]}""",
                    HttpStatusCode.OK,
                    jsonHeaders(),
                )
            },
            session,
        )
        val settings = assertIs<PeopleResult.Ok<FaceSettings>>(api.retryFaceModels()).value
        assertEquals("downloading", settings.models.state)
        assertEquals(HttpMethod.Put, request?.method)
        assertEquals("/photopack/api/v1/admin/people", request?.url?.encodedPath)
        // The modes of the folders are not in it, so they are left as they are.
        assertEquals("""{"enabled":true}""", body)
    }

    @Test
    fun theGroupsToAskAboutComeWithTheirFacesAndSuggestions() = runTest {
        var request: HttpRequestData? = null
        val api = api(
            body = """{"items":[{"person_id":"g1","face_ids":["f1","f2"],"faces":7,"photos":5,
                "suggestions":[{"person_id":"p9","name":"Bo","similarity":0.41}]},{"person_id":"g2","face_ids":[],"faces":1,"photos":1,"suggestions":[]}]}""",
            seen = { request = it },
        )
        val items = assertIs<PeopleResult.Ok<List<TrainingItem>>>(api.trainingNext(5)).value
        assertEquals(2, items.size)
        assertEquals(listOf("f1", "f2"), items[0].faceIds)
        assertEquals("Bo", items[0].suggestions.single().name)
        assertEquals(0.41, items[0].suggestions.single().similarity)
        assertEquals("limit=5", request?.url?.encodedQuery)
        assertEquals("/photopack/api/v1/people/training/next", request?.url?.encodedPath)
    }

    @Test
    fun aNameIsSentAsAPostOfJsonAndTheAnswerSaysWhetherPeopleWereJoined() = runTest {
        var request: HttpRequestData? = null
        var body = ""
        val api = PhotoPackApi(
            mockClient { r ->
                request = r
                body = r.body.toByteArray().decodeToString()
                respond("""{"person_id":"p1","merged_into":"p1"}""", HttpStatusCode.OK, jsonHeaders())
            },
            session,
        )
        val result = assertIs<PeopleResult.Ok<NameResult>>(api.nameGroup("g/1", "Anna Lund")).value
        assertEquals("p1", result.personId)
        assertEquals("p1", result.mergedInto)
        assertEquals(HttpMethod.Post, request?.method)
        // An id is a part of the path, so it is made safe there.
        assertEquals("/photopack/api/v1/people/g%2F1/name", request?.url?.encodedPath)
        assertEquals("""{"name":"Anna Lund"}""", body)
        assertEquals("application/json", request?.body?.contentType?.toString())
    }

    @Test
    fun whatTheServerSaysIsWrongWithANameIsKept() = runTest {
        val api = api(HttpStatusCode.BadRequest, """{"error":"the name is not valid"}""")
        val failed = assertIs<PeopleResult.Failed>(api.nameGroup("g1", "x"))
        assertEquals("the name is not valid", failed.message)
    }

    @Test
    fun aServerWithoutFaceModelsIsNotALoginProblem() = runTest {
        val noModels = api(HttpStatusCode.ServiceUnavailable, """{"error":"face recognition is not set up on this server"}""")
        assertEquals(PeopleResult.NotSetUp, noModels.peopleStatus())
        // The same status with another sentence is what it always was: PhotoPack could not ask DSM about the login.
        val noLogin = api(HttpStatusCode.ServiceUnavailable, """{"error":"could not check the login"}""")
        assertEquals(Problem.LoginCheckFailed, assertIs<PeopleResult.Failed>(noLogin.peopleStatus()).problem)
    }

    @Test
    fun anEndedLoginAndAnUnreachableServerAreTold() = runTest {
        assertEquals(Problem.SessionEnded, assertIs<PeopleResult.Failed>(api(HttpStatusCode.Unauthorized, "{}").peopleStatus()).problem)
        val down = PhotoPackApi(mockClient { throw RuntimeException("no route") }, session)
        assertEquals(Problem.Unreachable, assertIs<PeopleResult.Failed>(down.peopleStatus()).problem)
    }

    @Test
    fun anAnswerThatIsNotWhatWasExpectedIsAVersionProblem() = runTest {
        assertEquals(Problem.ServerVersion, assertIs<PeopleResult.Failed>(api(body = """{"surprise":1}""").people(null)).problem)
    }

    @Test
    fun theAnswersToAGroupArePostsWithoutAnythingButWhatIsNeeded() = runTest {
        val seen = mutableListOf<Pair<HttpMethod, String>>()
        val bodies = mutableListOf<String>()
        val api = PhotoPackApi(
            mockClient { r ->
                seen += r.method to r.url.encodedPath.removePrefix("/photopack/api/v1")
                bodies += r.body.toByteArray().decodeToString()
                respond("""{"status":"ok"}""", HttpStatusCode.OK, jsonHeaders())
            },
            session,
        )
        assertIs<PeopleResult.Ok<Unit>>(api.mergeGroup("g1", "p2"))
        assertIs<PeopleResult.Ok<Unit>>(api.rejectGroup("g1", "p3"))
        assertIs<PeopleResult.Ok<Unit>>(api.skipGroup("g1"))
        assertIs<PeopleResult.Ok<Unit>>(api.unassignFace("f1"))
        assertIs<PeopleResult.Ok<Unit>>(api.ignoreFace("f2"))
        assertEquals(
            listOf(
                HttpMethod.Post to "/people/g1/merge",
                HttpMethod.Post to "/people/g1/reject",
                HttpMethod.Post to "/people/g1/skip",
                HttpMethod.Post to "/faces/f1/unassign",
                HttpMethod.Post to "/faces/f2/ignore",
            ),
            seen,
        )
        assertEquals("""{"into":"p2"}""", bodies[0])
        assertEquals("""{"person_id":"p3"}""", bodies[1])
        assertEquals("", bodies[2])
    }

    @Test
    fun theSmallPictureOfAFaceIsBytesOrNoneOrAFailure() = runTest {
        val bytes = byteArrayOf(1, 2, 3)
        val ok = PhotoPackApi(mockClient { respond(bytes, HttpStatusCode.OK) }, session)
        assertEquals(bytes.toList(), assertIs<ThumbnailResult.Bytes>(ok.faceCrop("f1")).data.toList())
        val gone = PhotoPackApi(mockClient { respond("""{"error":"not found"}""", HttpStatusCode.NotFound, jsonHeaders()) }, session)
        assertEquals(ThumbnailResult.None, gone.faceCrop("f1"))
        val down = PhotoPackApi(mockClient { respond("", HttpStatusCode.BadGateway) }, session)
        assertEquals(Problem.PhotoPackDown, assertIs<ThumbnailResult.Failed>(down.faceCrop("f1")).problem)
    }

    @Test
    fun thePhotosOfAPersonAreReadLikeThePhotosOfTheLibrary() = runTest {
        var request: HttpRequestData? = null
        val api = api(
            body = """{"items":[{"id":"p1","taken_at":"2025-12-20T10:00:00Z","media":"photo","screenshot":false,"width":4,"height":3}],"next_cursor":"x"}""",
            seen = { request = it },
        )
        val page = assertIs<PeopleResult.Ok<PhotoPage>>(api.personPhotos("a1", null)).value
        assertEquals(listOf("p1"), page.photos.map { it.id })
        assertEquals("x", page.nextCursor)
        assertEquals("/photopack/api/v1/people/a1/photos", request?.url?.encodedPath)
    }

    @Test
    fun theFacesOfAPersonAreReadWithTheirConfirmation() = runTest {
        var request: HttpRequestData? = null
        val api = api(
            body = """{"items":[{"id":"f1","photo_id":"p1","confirmed":true},{"id":"f2","photo_id":"p2","confirmed":false}],"next_cursor":"2"}""",
            seen = { request = it },
        )
        val page = assertIs<PeopleResult.Ok<FacePage>>(api.personFaces("a1", "1", limit = 50)).value
        assertEquals(listOf("f1", "f2"), page.faces.map { it.id })
        assertEquals(listOf("p1", "p2"), page.faces.map { it.photoId })
        assertTrue(page.faces[0].confirmed)
        assertFalse(page.faces[1].confirmed)
        assertEquals("2", page.nextCursor)
        assertEquals("/photopack/api/v1/people/a1/faces", request?.url?.encodedPath)
        assertEquals("limit=50&cursor=1", request?.url?.encodedQuery)
    }

    @Test
    fun anAdministratorSwitchesItOnForAllFoldersAndReadsTheSettings() = runTest {
        var body = ""
        var method: HttpMethod? = null
        val api = PhotoPackApi(
            mockClient { r ->
                method = r.method
                body = r.body.toByteArray().decodeToString()
                respond(
                    """{"enabled":true,"paused":false,"state":"working","folders":[{"folder_id":"f1","name":"family","mode":"global","photos_total":10,"photos_done":2}]}""",
                    HttpStatusCode.OK,
                    jsonHeaders(),
                )
            },
            session,
        )
        val settings = assertIs<PeopleResult.Ok<FaceSettings>>(api.switchOnFaces()).value
        assertEquals(HttpMethod.Put, method)
        assertEquals("""{"enabled":true,"all_folders":"global"}""", body)
        assertTrue(settings.enabled)
        assertEquals("global", settings.folders.single().mode)
        assertEquals(2, settings.folders.single().photosDone)
        assertEquals(HttpStatusCode.Forbidden.value, 403)
        val notAdmin = api(HttpStatusCode.Forbidden, """{"error":"only an administrator may do this"}""")
        assertEquals("only an administrator may do this", assertIs<PeopleResult.Failed>(notAdmin.faceSettings()).message)
    }
}
