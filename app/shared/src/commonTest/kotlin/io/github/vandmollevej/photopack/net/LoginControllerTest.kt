package io.github.vandmollevej.photopack.net

import io.ktor.client.engine.mock.MockRequestHandler
import io.ktor.client.engine.mock.respond
import io.ktor.http.HttpStatusCode
import io.ktor.http.Parameters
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
class LoginControllerTest {
    /** A made-up DSM that can be down, can demand two-step verification, and remembers phones it has given an id. */
    private class Dsm {
        var up = true
        var password = "secret"
        var twoStep = false
        val goodCode = "123456"
        var knownDevice: String? = null
        var gate: CompletableDeferred<Unit>? = null
        val logins = mutableListOf<Parameters>()
        var logouts = 0

        val handler: MockRequestHandler = { request ->
            when {
                request.url.host == "global.quickconnect.to" ->
                    respond(quickConnectAnswer(fqdn = "nas.example.net"), HttpStatusCode.OK, jsonHeaders())
                !up -> throw RuntimeException("Failed to connect to ${request.hostAndPort}")
                request.url.encodedPath == "/webman/pingpong.cgi" ->
                    respond(pingAnswer(Md5.hex("myid")), HttpStatusCode.OK, jsonHeaders())
                request.url.encodedPath == "/webapi/entry.cgi" -> {
                    val form = request.form()
                    when (form["method"]) {
                        "login" -> {
                            logins += form
                            gate?.await()
                            respond(loginAnswer(form), HttpStatusCode.OK, jsonHeaders())
                        }
                        "logout" -> {
                            logouts++
                            respond("""{"success":true}""", HttpStatusCode.OK, jsonHeaders())
                        }
                        else -> respond("{}", HttpStatusCode.OK, jsonHeaders())
                    }
                }
                else -> respond("", HttpStatusCode.NotFound)
            }
        }

        private fun loginAnswer(form: Parameters): String {
            if (form["account"] != "peter" || form["passwd"] != password) return loginError(400)
            val trusted = form["device_id"] != null && form["device_id"] == knownDevice
            if (twoStep && !trusted) {
                val code = form["otp_code"] ?: return loginError(403)
                if (code != goodCode) return loginError(404)
                knownDevice = "DEVICE-1"
                return loginSuccess(did = "DEVICE-1")
            }
            return loginSuccess()
        }
    }

    private class BrokenStore : SecureStore {
        override fun read(key: String): String? = throw IllegalStateException("locked")

        override fun write(key: String, value: String) {
            throw IllegalStateException("locked")
        }

        override fun delete(key: String) {
            throw IllegalStateException("locked")
        }
    }

    private fun TestScope.controller(dsm: Dsm, store: SecureStore = MemorySecureStore()) =
        LoginController(store, this, mockClient(dsm.handler))

    /** Lets the controller run until it waits for the network, then until it is done. */
    private suspend fun TestScope.settled(controller: LoginController): LoginUiState {
        runCurrent()
        return controller.state.first { it.phase == LoginPhase.Form || it.phase == LoginPhase.LoggedIn }
    }

    /** Like [settled], for a step that starts from a resting state (a log out starts from LoggedIn): wait for [phase]. */
    private suspend fun TestScope.settledAs(controller: LoginController, phase: LoginPhase): LoginUiState {
        runCurrent()
        return controller.state.first { it.phase == phase }
    }

    private fun LoginController.type(server: String = "nas.example.net:5001", account: String = "peter", password: String = "secret", code: String = "") {
        update(LoginForm(server, account, password, code))
    }

    private fun MemorySecureStore.remembered(): Map<String, String?> = listOf(
        LoginKeys.Server, LoginKeys.Account, LoginKeys.Password, LoginKeys.BaseUrl, LoginKeys.DeviceId, LoginKeys.DeviceAccount,
    ).associateWith { read(it) }

    @Test
    fun theFirstStartShowsAnEmptyLoginForm() = runTest {
        val c = controller(Dsm())
        c.start()
        val state = settled(c)
        assertEquals(LoginPhase.Form, state.phase)
        assertEquals(LoginForm(), state.form)
        assertNull(state.problem)
        assertEquals(false, state.needsCode)
    }

    @Test
    fun loggingInRemembersTheLoginAndNotTheOtherThings() = runTest {
        val store = MemorySecureStore()
        val c = controller(Dsm(), store)
        c.start()
        settled(c)
        c.type(server = " nas.example.net:5001 ", account = " peter ")
        c.submit()
        val state = settled(c)

        assertEquals(LoginPhase.LoggedIn, state.phase)
        assertEquals(Session("https://nas.example.net:5001", "peter", "SID1", "TOKEN1"), state.session)
        assertEquals("", state.form.password, "the password is not kept on the screen")
        assertEquals(
            mapOf(
                LoginKeys.Server to "nas.example.net:5001",
                LoginKeys.Account to "peter",
                LoginKeys.Password to "secret",
                LoginKeys.BaseUrl to "https://nas.example.net:5001",
                LoginKeys.DeviceId to null,
                LoginKeys.DeviceAccount to null,
            ),
            store.remembered(),
        )
    }

    @Test
    fun aQuickConnectIdIsLookedUpAndUsed() = runTest {
        val store = MemorySecureStore()
        val c = controller(Dsm(), store)
        c.start()
        settled(c)
        c.type(server = "myid")
        c.submit()
        val state = settled(c)
        assertEquals(LoginPhase.LoggedIn, state.phase)
        assertEquals("https://nas.example.net:5001", state.session?.baseUrl)
        assertEquals("myid", store.read(LoginKeys.Server), "what the user typed is remembered, not what it was turned into")
    }

    @Test
    fun aWrongPasswordIsToldAndTheRememberedOneIsForgotten() = runTest {
        val store = MemorySecureStore().apply {
            write(LoginKeys.Server, "nas.example.net:5001")
            write(LoginKeys.Account, "peter")
            write(LoginKeys.Password, "old")
        }
        val c = controller(Dsm().apply { password = "new" }, store)
        c.start()
        val started = settled(c)
        assertEquals(LoginPhase.Form, started.phase, "the remembered password is wrong, so the form is shown")
        assertEquals(Problem.WrongCredentials, started.problem)
        assertEquals("nas.example.net:5001", started.form.server)
        assertEquals("peter", started.form.account)
        assertNull(store.read(LoginKeys.Password))
    }

    @Test
    fun twoStepVerificationAsksForTheCodeAndThenRemembersThePhone() = runTest {
        val dsm = Dsm().apply { twoStep = true }
        val store = MemorySecureStore()
        val c = controller(dsm, store)
        c.start()
        settled(c)

        c.type()
        c.submit()
        var state = settled(c)
        assertEquals(LoginPhase.Form, state.phase)
        assertTrue(state.needsCode)
        assertEquals(Problem.CodeRequired, state.problem)
        assertEquals("peter", state.form.account, "what was typed stays")

        c.update(state.form.copy(password = "secret", code = "000000"))
        c.submit()
        state = settled(c)
        assertTrue(state.needsCode)
        assertEquals(Problem.WrongCode, state.problem)

        c.update(state.form.copy(password = "secret", code = "123456"))
        c.submit()
        state = settled(c)
        assertEquals(LoginPhase.LoggedIn, state.phase)
        assertEquals("DEVICE-1", store.read(LoginKeys.DeviceId))
        assertEquals("peter", store.read(LoginKeys.DeviceAccount))
        assertEquals("yes", dsm.logins.last()["enable_device_token"])

        // The next start logs in with the phone's id and no code.
        val again = controller(dsm, store)
        again.start()
        val restarted = settled(again)
        assertEquals(LoginPhase.LoggedIn, restarted.phase)
        assertEquals("DEVICE-1", dsm.logins.last()["device_id"])
        assertNull(dsm.logins.last()["otp_code"])
    }

    @Test
    fun theIdOfAPhoneIsNotUsedForAnotherAccount() = runTest {
        val dsm = Dsm()
        val store = MemorySecureStore().apply {
            write(LoginKeys.DeviceId, "DEVICE-1")
            write(LoginKeys.DeviceAccount, "someone-else")
        }
        val c = controller(dsm, store)
        c.start()
        settled(c)
        c.type()
        c.submit()
        settled(c)
        assertNull(dsm.logins.last()["device_id"])
    }

    @Test
    fun theStartLogsInWithWhatIsRemembered() = runTest {
        val store = MemorySecureStore().apply {
            write(LoginKeys.Server, "nas.example.net:5001")
            write(LoginKeys.Account, "peter")
            write(LoginKeys.Password, "secret")
        }
        val c = controller(Dsm(), store)
        c.start()
        assertEquals(LoginPhase.Starting, c.state.value.phase)
        val state = settled(c)
        assertEquals(LoginPhase.LoggedIn, state.phase)
    }

    @Test
    fun aServerThatIsDownIsToldAndARetryUsesTheRememberedPassword() = runTest {
        val dsm = Dsm().apply { up = false }
        val store = MemorySecureStore().apply {
            write(LoginKeys.Server, "nas.example.net:5001")
            write(LoginKeys.Account, "peter")
            write(LoginKeys.Password, "secret")
        }
        val c = controller(dsm, store)
        c.start()
        var state = settled(c)
        assertEquals(LoginPhase.Form, state.phase)
        assertEquals(Problem.Unreachable, state.problem)
        assertEquals("", state.form.password)
        assertEquals("secret", store.read(LoginKeys.Password), "a server that is down does not make the password wrong")

        dsm.up = true
        c.submit()
        state = settled(c)
        assertEquals(LoginPhase.LoggedIn, state.phase)
        assertEquals("secret", dsm.logins.last()["passwd"])
    }

    @Test
    fun loggingOutEndsTheLoginAndForgetsTheSecretsButNotTheAddress() = runTest {
        val dsm = Dsm().apply { twoStep = true }
        val store = MemorySecureStore()
        val c = controller(dsm, store)
        c.start()
        settled(c)
        c.type(code = "")
        c.submit()
        settled(c)
        c.update(c.state.value.form.copy(password = "secret", code = "123456"))
        c.submit()
        assertEquals(LoginPhase.LoggedIn, settled(c).phase)

        c.logout()
        val state = settledAs(c, LoginPhase.Form)
        assertEquals(1, dsm.logouts)
        assertEquals(LoginPhase.Form, state.phase)
        assertEquals(LoginForm(server = "nas.example.net:5001", account = "peter"), state.form)
        assertNull(state.session)
        assertEquals(
            mapOf(
                LoginKeys.Server to "nas.example.net:5001",
                LoginKeys.Account to "peter",
                LoginKeys.Password to null,
                LoginKeys.BaseUrl to null,
                LoginKeys.DeviceId to null,
                LoginKeys.DeviceAccount to null,
            ),
            store.remembered(),
        )
    }

    @Test
    fun whatCannotBeAnAddressNeverReachesTheNetwork() = runTest {
        val dsm = Dsm()
        val c = controller(dsm)
        c.start()
        settled(c)
        for ((typed, problem) in listOf(
            "http://nas.example.net" to Problem.ServerPlainHttp,
            "" to Problem.ServerEmpty,
            "nas.example.net:99999" to Problem.ServerInvalid,
        )) {
            c.type(server = typed)
            c.submit()
            val state = settled(c)
            assertEquals(problem, state.problem, "'$typed'")
            assertEquals("", state.form.password)
        }
        assertTrue(dsm.logins.isEmpty())
    }

    @Test
    fun anEmptyUserNameOrPasswordIsWrongWithoutAskingDsm() = runTest {
        val dsm = Dsm()
        val c = controller(dsm)
        c.start()
        settled(c)
        c.type(account = "", password = "secret")
        c.submit()
        assertEquals(Problem.WrongCredentials, settled(c).problem)
        c.type(account = "peter", password = "")
        c.submit()
        assertEquals(Problem.WrongCredentials, settled(c).problem)
        assertTrue(dsm.logins.isEmpty())
    }

    @Test
    fun aSecondTapAndTypingWhileItWorksDoNothing() = runTest {
        val dsm = Dsm().apply { gate = CompletableDeferred() }
        val c = controller(dsm)
        c.start()
        settled(c)
        c.type()
        c.submit()
        runCurrent()
        assertEquals(LoginPhase.Working, c.state.value.phase)
        c.submit()
        c.update(LoginForm(server = "changed"))
        runCurrent()
        assertEquals("nas.example.net:5001", c.state.value.form.server)

        dsm.gate?.complete(Unit)
        assertEquals(LoginPhase.LoggedIn, settled(c).phase)
        assertEquals(1, dsm.logins.size)
    }

    @Test
    fun aStoreThatCannotBeOpenedNeverStopsTheLogin() = runTest {
        val c = controller(Dsm(), BrokenStore())
        c.start()
        assertEquals(LoginPhase.Form, settled(c).phase)
        c.type()
        c.submit()
        val state = settled(c)
        assertEquals(LoginPhase.LoggedIn, state.phase)
        assertNotNull(state.session)
        c.logout()
        assertEquals(LoginPhase.Form, settledAs(c, LoginPhase.Form).phase)
    }
}
