package io.github.vandmollevej.photopack.net

import io.ktor.client.engine.mock.respond
import io.ktor.client.request.HttpRequestData
import io.ktor.http.HttpMethod
import io.ktor.http.HttpStatusCode
import io.ktor.client.engine.mock.toByteArray
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertIs
import kotlin.test.assertTrue

class QuickConnectTest {
    private fun found(body: String): QuickConnectInfo {
        val result = parseQuickConnectAnswer(body, "myid")
        assertIs<ResolveResult.Found>(result)
        return result.info
    }

    @Test
    fun theCandidatesComeBestFirstAndNeverAreBareIpAddresses() {
        val info = found(
            quickConnectAnswer(
                fqdn = "nas.example.net",
                smartLan = listOf("192-0-2-10.myid.direct.example.net", "syn4-203-0-113-7.myid.example.net"),
                smartHost = "myid.example.net",
            ),
        )
        assertEquals(
            listOf(
                // the home network, with a certificate that the phone trusts
                Candidate("192-0-2-10.myid.direct.example.net", 5001),
                // the NAS's own name, on the port DSM listens on and on the port it is known by from outside
                Candidate("nas.example.net", 5001),
                Candidate("nas.example.net", 50551),
                Candidate("myid.example.net", 5001),
                Candidate("myid.example.net", 50551),
                // a Smart DNS name of the outside address
                Candidate("syn4-203-0-113-7.myid.example.net", 5001),
                Candidate("syn4-203-0-113-7.myid.example.net", 50551),
            ),
            info.candidates(),
        )
    }

    @Test
    fun namesThatSynologyWritesWhenThereIsNoneAreLeftOut() {
        assertEquals(emptyList(), found(quickConnectAnswer(fqdn = "NULL", ddns = "")).candidates())
        assertEquals(
            listOf(Candidate("ddns.example.net", 5001), Candidate("ddns.example.net", 50551)),
            found(quickConnectAnswer(fqdn = "null", ddns = "ddns.example.net")).candidates(),
        )
    }

    @Test
    fun anExternalPortThatIsTheSameAsThePortIsTriedOnce() {
        val info = found(quickConnectAnswer(fqdn = "nas.example.net", port = 5001, extPort = 5001))
        assertEquals(listOf(Candidate("nas.example.net", 5001)), info.candidates())
        assertEquals(null, info.externalPort)
    }

    @Test
    fun theServerIdAndTheEzidAreRead() {
        val info = found(quickConnectAnswer(serverId = "abc"))
        assertEquals("abc", info.serverId)
        assertEquals("900150983cd24fb0d6963f7d28e17f72", info.expectedEzid)
    }

    @Test
    fun aNasThatIsNotKnownIsNotFound() {
        assertEquals(ResolveResult.NotFound, parseQuickConnectAnswer(quickConnectAnswer(errno = 4), "myid"))
    }

    @Test
    fun anAnswerThatCannotBeReadIsUnavailable() {
        for (body in listOf("", "not json", "[]", "{}", "[1,2]", """[{"errno":0}]""", """[{"errno":0,"service":{"port":0}}]""")) {
            assertEquals(ResolveResult.Unavailable(Problem.Unexpected), parseQuickConnectAnswer(body, "myid"), "'$body'")
        }
    }

    @Test
    fun theQuestionIsTheOneSynologysOwnAppsAsk() = runTest {
        var request: HttpRequestData? = null
        var text = ""
        val client = mockClient { r ->
            request = r
            text = r.body.toByteArray().decodeToString()
            respond(quickConnectAnswer(fqdn = "nas.example.net"), HttpStatusCode.OK, jsonHeaders())
        }
        val result = QuickConnectResolver(client).resolve("myid")
        assertIs<ResolveResult.Found>(result)
        assertEquals(HttpMethod.Post, request?.method)
        assertEquals("https://global.quickconnect.to/Serv.php", request?.url.toString())
        val questions: JsonArray = Json.parseToJsonElement(text).jsonArray
        assertEquals(2, questions.size)
        assertEquals(listOf("dsm_portal_https", "dsm_portal"), questions.map { (it as JsonObject)["id"].text() })
        for (question in questions.map { it.jsonObject }) {
            assertEquals("get_server_info", question["command"].text())
            assertEquals("myid", question["serverID"].text())
            assertEquals("1", question["version"].text())
            assertEquals(false, (question["stop_when_error"] as JsonPrimitive).booleanOrNull)
            assertEquals(false, (question["stop_when_success"] as JsonPrimitive).booleanOrNull)
            assertEquals(false, (question["is_gofile"] as JsonPrimitive).booleanOrNull)
        }
    }

    private fun kotlinx.serialization.json.JsonElement?.text(): String? = (this as? JsonPrimitive)?.content

    @Test
    fun failuresAreToldApart() = runTest {
        val serverError = mockClient { respond("", HttpStatusCode.InternalServerError) }
        assertEquals(ResolveResult.Unavailable(Problem.Unreachable), QuickConnectResolver(serverError).resolve("myid"))

        val noNetwork = mockClient { throw RuntimeException("Unable to resolve host") }
        assertEquals(ResolveResult.Unavailable(Problem.Unreachable), QuickConnectResolver(noNetwork).resolve("myid"))

        val badCertificate = mockClient { throw RuntimeException("javax.net.ssl.SSLHandshakeException: certificate") }
        assertEquals(ResolveResult.Unavailable(Problem.CertificateNotTrusted), QuickConnectResolver(badCertificate).resolve("myid"))
    }

    @Test
    fun theExceptionsOfBothEnginesAreRecognisedAsCertificateProblems() {
        val certificate = listOf(
            RuntimeException("javax.net.ssl.SSLHandshakeException: java.security.cert.CertPathValidatorException: Trust anchor for certification path not found."),
            RuntimeException("Error Domain=NSURLErrorDomain Code=-1202 \"The certificate for this server is invalid.\""),
            RuntimeException("Error Domain=NSURLErrorDomain Code=-1200 \"An SSL error has occurred and a secure connection to the server cannot be made.\""),
        )
        for (error in certificate) assertEquals(Problem.CertificateNotTrusted, error.toProblem(), error.message)
        val plain = listOf(
            RuntimeException("Failed to connect to nas.example.net/192.0.2.10:5001"),
            RuntimeException("Error Domain=NSURLErrorDomain Code=-1004 \"Could not connect to the server.\""),
            RuntimeException("Error Domain=NSURLErrorDomain Code=-1009 \"The Internet connection appears to be offline.\""),
            RuntimeException("Connection timed out"),
        )
        for (error in plain) assertEquals(Problem.Unreachable, error.toProblem(), error.message)
        assertTrue(true)
    }
}
