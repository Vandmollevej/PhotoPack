package io.github.vandmollevej.photopack.net

import io.ktor.client.engine.mock.respond
import io.ktor.client.request.HttpRequestData
import io.ktor.http.HttpMethod
import io.ktor.http.HttpStatusCode
import kotlinx.coroutines.test.runTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull

class DsmAuthTest {
    private val base = "https://nas.example.net:5001"

    private class Seen {
        val requests = mutableListOf<HttpRequestData>()
        val last get() = requests.last()
    }

    @Test
    fun theLoginIsPostedWithAllThatDsmNeedsAndNothingInTheAddress() = runTest {
        val seen = Seen()
        val client = mockClient { request ->
            seen.requests += request
            respond(loginSuccess(sid = "S", token = "T"), HttpStatusCode.OK, jsonHeaders())
        }
        val result = DsmAuth(client).login(base, "peter", "p&ss=word", code = null, deviceId = null, deviceName = "PhotoPack")
        assertEquals(LoginResult.Success(Session(base, "peter", "S", "T"), deviceId = null), result)

        val request = seen.last
        assertEquals(HttpMethod.Post, request.method)
        assertEquals("/webapi/entry.cgi", request.url.encodedPath)
        // No password, no account and no session in the address.
        assertEquals("", request.url.encodedQuery)
        val form = request.form()
        assertEquals("SYNO.API.Auth", form["api"])
        assertEquals("6", form["version"])
        assertEquals("login", form["method"])
        assertEquals("peter", form["account"])
        assertEquals("p&ss=word", form["passwd"])
        assertEquals("sid", form["format"])
        assertEquals("yes", form["enable_syno_token"])
        for (field in listOf("otp_code", "enable_device_token", "device_name", "device_id")) assertNull(form[field], field)
    }

    @Test
    fun aCodeIsSentWithARequestForAnIdOfThisPhone() = runTest {
        val seen = Seen()
        val client = mockClient { request ->
            seen.requests += request
            respond(loginSuccess(did = "DEVICE1"), HttpStatusCode.OK, jsonHeaders())
        }
        val result = DsmAuth(client).login(base, "peter", "secret", code = " 123456 ", deviceId = "old", deviceName = "PhotoPack")
        assertEquals(LoginResult.Success(Session(base, "peter", "SID1", "TOKEN1"), deviceId = "DEVICE1"), result)
        val form = seen.last.form()
        assertEquals("123456", form["otp_code"])
        assertEquals("yes", form["enable_device_token"])
        assertEquals("PhotoPack", form["device_name"])
        assertNull(form["device_id"], "a code and an old id are not sent together")
    }

    @Test
    fun anIdOfThisPhoneIsSentInsteadOfACode() = runTest {
        val seen = Seen()
        val client = mockClient { request ->
            seen.requests += request
            respond(loginSuccess(), HttpStatusCode.OK, jsonHeaders())
        }
        DsmAuth(client).login(base, "peter", "secret", code = null, deviceId = "DEVICE1", deviceName = "PhotoPack")
        val form = seen.last.form()
        assertEquals("DEVICE1", form["device_id"])
        assertEquals("PhotoPack", form["device_name"])
        assertNull(form["otp_code"])
        assertNull(form["enable_device_token"])
        // A blank code counts as no code.
        DsmAuth(client).login(base, "peter", "secret", code = "  ", deviceId = null, deviceName = "PhotoPack")
        assertFalse(seen.last.form().contains("otp_code"))
    }

    @Test
    fun aPhoneThatMustNotBeRememberedAsksForNoIdAndSendsNone() = runTest {
        val seen = Seen()
        val client = mockClient { request ->
            seen.requests += request
            respond(loginSuccess(), HttpStatusCode.OK, jsonHeaders())
        }
        val auth = DsmAuth(client)

        // With a code: the code is sent, but DSM is not asked for an id of the phone.
        auth.login(base, "peter", "secret", code = "123456", deviceId = null, deviceName = "PhotoPack", rememberDevice = false)
        var form = seen.last.form()
        assertEquals("123456", form["otp_code"])
        for (field in listOf("enable_device_token", "device_name", "device_id")) assertNull(form[field], field)

        // With an id from an earlier login: it is not sent, so DSM asks for the code.
        auth.login(base, "peter", "secret", code = null, deviceId = "DEVICE1", deviceName = "PhotoPack", rememberDevice = false)
        form = seen.last.form()
        for (field in listOf("otp_code", "enable_device_token", "device_name", "device_id")) assertNull(form[field], field)

        // The default is to remember the phone, as it was before the box existed.
        auth.login(base, "peter", "secret", code = "123456", deviceId = null, deviceName = "PhotoPack")
        assertEquals("yes", seen.last.form()["enable_device_token"])
    }

    @Test
    fun aLoginWithoutTheCsrfTokenStillWorks() = runTest {
        val client = mockClient { respond(loginSuccess(token = null), HttpStatusCode.OK, jsonHeaders()) }
        val result = DsmAuth(client).login(base, "peter", "secret", null, null, "PhotoPack")
        assertEquals(LoginResult.Success(Session(base, "peter", "SID1", null), null), result)
    }

    @Test
    fun everyErrorCodeOfTheLoginGetsItsOwnProblem() = runTest {
        val expected = mapOf(
            400 to Problem.WrongCredentials,
            401 to Problem.AccountDisabled,
            402 to Problem.NoPermission,
            403 to Problem.CodeRequired,
            404 to Problem.WrongCode,
            406 to Problem.TwoStepEnforced,
            407 to Problem.IpBlocked,
            408 to Problem.PasswordExpired,
            409 to Problem.PasswordExpired,
            410 to Problem.PasswordMustChange,
            105 to Problem.DsmError,
            999 to Problem.DsmError,
        )
        for ((code, problem) in expected) {
            val client = mockClient { respond(loginError(code), HttpStatusCode.OK, jsonHeaders()) }
            val result = DsmAuth(client).login(base, "peter", "secret", null, null, "PhotoPack")
            assertEquals(LoginResult.Failure(problem), result, "error $code")
        }
        val noCode = mockClient { respond("""{"success":false}""", HttpStatusCode.OK, jsonHeaders()) }
        assertEquals(LoginResult.Failure(Problem.DsmError), DsmAuth(noCode).login(base, "peter", "secret", null, null, "PhotoPack"))
    }

    @Test
    fun answersThatAreNotFromDsm() = runTest {
        for (body in listOf("<html>login</html>", "", "[]", "null")) {
            val client = mockClient { respond(body, HttpStatusCode.OK) }
            assertEquals(LoginResult.Failure(Problem.NotDsm), DsmAuth(client).login(base, "p", "s", null, null, "PhotoPack"), "'$body'")
        }
        val notFound = mockClient { respond("", HttpStatusCode.NotFound) }
        assertEquals(LoginResult.Failure(Problem.NotDsm), DsmAuth(notFound).login(base, "p", "s", null, null, "PhotoPack"))
    }

    @Test
    fun aSuccessThatHasNoSessionIsNotAcceptedAsALogin() = runTest {
        for (body in listOf("""{"success":true}""", """{"success":true,"data":{}}""", """{"success":true,"data":{"sid":""}}""")) {
            val client = mockClient { respond(body, HttpStatusCode.OK, jsonHeaders()) }
            assertEquals(LoginResult.Failure(Problem.Unexpected), DsmAuth(client).login(base, "p", "s", null, null, "PhotoPack"), body)
        }
    }

    @Test
    fun aServerThatIsDownOrACertificateThatIsNotTrusted() = runTest {
        val down = mockClient { respond("Bad Gateway", HttpStatusCode.BadGateway) }
        assertEquals(LoginResult.Failure(Problem.Unreachable), DsmAuth(down).login(base, "p", "s", null, null, "PhotoPack"))
        val refused = mockClient { throw RuntimeException("Connection refused") }
        assertEquals(LoginResult.Failure(Problem.Unreachable), DsmAuth(refused).login(base, "p", "s", null, null, "PhotoPack"))
        val certificate = mockClient { throw RuntimeException("SSLHandshakeException: certificate expired") }
        assertEquals(LoginResult.Failure(Problem.CertificateNotTrusted), DsmAuth(certificate).login(base, "p", "s", null, null, "PhotoPack"))
    }

    @Test
    fun theLogoutSendsTheSessionAndNeverFails() = runTest {
        val seen = Seen()
        val client = mockClient { request ->
            seen.requests += request
            respond("""{"success":true}""", HttpStatusCode.OK, jsonHeaders())
        }
        DsmAuth(client).logout(Session(base, "peter", "SID9", "T"))
        val form = seen.last.form()
        assertEquals("logout", form["method"])
        assertEquals("SYNO.API.Auth", form["api"])
        assertEquals("SID9", form["_sid"])
        assertEquals("", seen.last.url.encodedQuery)
        // A logout that cannot be made is not an error.
        DsmAuth(mockClient { throw RuntimeException("offline") }).logout(Session(base, "peter", "SID9", null))
    }
}
