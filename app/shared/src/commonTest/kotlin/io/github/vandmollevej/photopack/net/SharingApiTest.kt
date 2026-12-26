package io.github.vandmollevej.photopack.net

import io.ktor.client.engine.mock.respond
import io.ktor.client.engine.mock.toByteArray
import io.ktor.client.request.HttpRequestData
import io.ktor.http.HttpMethod
import io.ktor.http.HttpStatusCode
import kotlinx.coroutines.test.runTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertIs
import kotlin.test.assertTrue

class SharingApiTest {
    private val session = Session(baseUrl = "https://nas.example.net:5001", account = "anna", sid = "SID-ABCD1234", synoToken = "TOKEN-ABCD1")
    private val one = """{"id":"s1","kind":"link","title":"Trip","item_count":2,"url":"https://nas.example.net/photopack/s/x",
        "expires_at":"2026-01-08T12:00:00Z","state":"live","owner":{"id":"anna","name":"Anna"}}"""

    @Test
    fun aLinkIsMadeWithAPostOfJson() = runTest {
        var seen: HttpRequestData? = null
        var body = ""
        val api = PhotoPackApi(
            mockClient { request ->
                seen = request
                body = request.body.toByteArray().decodeToString()
                respond(one, HttpStatusCode.Created, jsonHeaders())
            },
            session,
        )
        val result = api.createShare(NewShare(kind = "link", folderId = "f1", expiresInHours = 24, password = "open sesame"))
        assertEquals("https://nas.example.net/photopack/s/x", assertIs<SharingResult.Ok<Share>>(result).value.url)
        assertEquals(HttpMethod.Post, seen?.method)
        assertEquals("/photopack/api/v1/shares", seen?.url?.encodedPath)
        assertEquals("application/json", seen?.body?.contentType?.toString())
        assertEquals("""{"kind":"link","folder_id":"f1","expires_in_hours":24,"password":"open sesame"}""", body)
        assertTrue("sesame" !in seen?.url.toString())
    }

    @Test
    fun whatTheServerSaysIsWrongIsKept() = runTest {
        val api = PhotoPackApi(
            mockClient { respond("""{"error":"you may not share in this folder"}""", HttpStatusCode.Forbidden, jsonHeaders()) },
            session,
        )
        val failed = assertIs<SharingResult.Failed>(api.shares(withMe = false))
        assertEquals("you may not share in this folder", failed.message)
    }

    @Test
    fun stoppingNeedsNoBody() = runTest {
        val api = PhotoPackApi(mockClient { respond("", HttpStatusCode.NoContent) }, session)
        assertIs<SharingResult.Ok<Unit>>(api.endShare("s1"))
    }

    @Test
    fun namesAreSplitAtCommas() {
        assertEquals(listOf("anna", "bo"), splitNames(" anna, bo ,, anna "))
    }
}
