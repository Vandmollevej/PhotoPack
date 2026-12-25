package io.github.vandmollevej.photopack.net

import io.ktor.client.HttpClient
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch

/** What the user has typed on the login screen. */
data class LoginForm(
    val server: String = "",
    val account: String = "",
    val password: String = "",
    val code: String = "",
)

enum class LoginPhase {
    /** Reading what is remembered, and logging in with it. */
    Starting,

    /** The login screen. */
    Form,

    /** Looking for the server and logging in. */
    Working,

    /** Logged in: [LoginUiState.session] is set. */
    LoggedIn,
}

data class LoginUiState(
    val phase: LoginPhase = LoginPhase.Starting,
    val form: LoginForm = LoginForm(),
    /** DSM has asked for the code of two-step verification. */
    val needsCode: Boolean = false,
    val problem: Problem? = null,
    val session: Session? = null,
)

/** The names under which a login is remembered in the [SecureStore]. */
internal object LoginKeys {
    const val Server = "server"
    const val Account = "account"
    const val Password = "password"
    const val BaseUrl = "base_url"
    const val DeviceId = "device_id"
    const val DeviceAccount = "device_account"
}

/**
 * The login of the app, from the first start to logging out. It remembers the login in the [SecureStore] until the user
 * logs out, as Synology Photos does: the server and the account as typed, the password, and DSM's id for this phone,
 * which lets DSM skip the code of two-step verification the next time. At every start it logs in again with what it
 * remembers, because DSM's own login is the only proof that the account and the server are still right.
 */
class LoginController(
    private val store: SecureStore,
    private val scope: CoroutineScope,
    http: HttpClient,
    private val deviceName: String = "PhotoPack",
) {
    private val locator = ServerLocator(http, QuickConnectResolver(http))
    private val auth = DsmAuth(http)
    private val mutableState = MutableStateFlow(LoginUiState())
    private var running: Job? = null

    val state: StateFlow<LoginUiState> = mutableState.asStateFlow()

    /** Logs in with what is remembered, or shows the login screen. */
    fun start() = launchOne { restore() }

    /** The user typed something. */
    fun update(form: LoginForm) {
        mutableState.value = mutableState.value.let { if (it.phase == LoginPhase.Form) it.copy(form = form) else it }
    }

    /** The user pressed the button. */
    fun submit() = launchOne { logIn(mutableState.value.form, mutableState.value.needsCode) }

    /** Ends the login at DSM and forgets the password and the phone's id. The server and the account stay as typed. */
    fun logout() = launchOne { doLogout() }

    // One thing at a time: a second tap while the first is working does nothing.
    private fun launchOne(block: suspend () -> Unit) {
        if (running?.isActive == true) return
        running = scope.launch { block() }
    }

    private suspend fun restore() {
        val server = read(LoginKeys.Server).orEmpty()
        val account = read(LoginKeys.Account).orEmpty()
        val password = read(LoginKeys.Password).orEmpty()
        if (server.isBlank() || account.isBlank() || password.isBlank()) {
            mutableState.value = LoginUiState(phase = LoginPhase.Form, form = LoginForm(server = server, account = account))
            return
        }
        logIn(LoginForm(server, account, password, ""), needsCode = false)
    }

    private suspend fun logIn(form: LoginForm, needsCode: Boolean) {
        mutableState.value = LoginUiState(phase = LoginPhase.Working, form = form, needsCode = needsCode)
        val account = form.account.trim()
        // Nothing typed in the password field: the remembered password is used (a retry after a failed start).
        val password = form.password.ifEmpty { read(LoginKeys.Password).orEmpty() }

        val target = when (val parsed = parseServerInput(form.server)) {
            is ParsedServer.Ok -> parsed.target
            is ParsedServer.Rejected -> return fail(form, needsCode, parsed.problem.toProblem())
        }
        if (account.isEmpty() || password.isEmpty()) {
            return fail(form, needsCode, Problem.WrongCredentials)
        }
        val baseUrl = when (val found = locator.locate(target, lastGood = read(LoginKeys.BaseUrl))) {
            is LocateResult.Found -> found.baseUrl
            is LocateResult.Failed -> return fail(form, needsCode, found.problem)
        }

        val deviceId = read(LoginKeys.DeviceId)?.takeIf { read(LoginKeys.DeviceAccount).equals(account, ignoreCase = true) }
        val code = form.code.trim().takeIf { needsCode && it.isNotEmpty() }
        when (val result = auth.login(baseUrl, account, password, code, deviceId, deviceName)) {
            is LoginResult.Success -> {
                remember(form.server.trim(), account, password, baseUrl, result.deviceId ?: deviceId)
                mutableState.value = LoginUiState(
                    phase = LoginPhase.LoggedIn,
                    form = LoginForm(server = form.server.trim(), account = account),
                    session = result.session,
                )
            }
            is LoginResult.Failure -> when (result.problem) {
                // Not mistakes: DSM wants the code, or the code was wrong. The screen asks for it.
                Problem.CodeRequired, Problem.WrongCode -> mutableState.value = LoginUiState(
                    phase = LoginPhase.Form,
                    form = form.copy(code = ""),
                    needsCode = true,
                    problem = result.problem,
                )
                else -> {
                    if (result.problem == Problem.WrongCredentials) delete(LoginKeys.Password)
                    fail(form, needsCode, result.problem)
                }
            }
        }
    }

    private fun fail(form: LoginForm, needsCode: Boolean, problem: Problem) {
        // The password is not kept on the screen after a failure. A retry with the field empty uses the remembered one.
        mutableState.value = LoginUiState(
            phase = LoginPhase.Form,
            form = form.copy(password = "", code = ""),
            needsCode = needsCode,
            problem = problem,
        )
    }

    private fun remember(server: String, account: String, password: String, baseUrl: String, deviceId: String?) {
        write(LoginKeys.Server, server)
        write(LoginKeys.Account, account)
        write(LoginKeys.Password, password)
        write(LoginKeys.BaseUrl, baseUrl)
        if (deviceId != null) {
            write(LoginKeys.DeviceId, deviceId)
            write(LoginKeys.DeviceAccount, account)
        }
    }

    private suspend fun doLogout() {
        val session = mutableState.value.session
        if (session != null) auth.logout(session)
        listOf(LoginKeys.Password, LoginKeys.BaseUrl, LoginKeys.DeviceId, LoginKeys.DeviceAccount).forEach { delete(it) }
        mutableState.value = LoginUiState(
            phase = LoginPhase.Form,
            form = LoginForm(server = read(LoginKeys.Server).orEmpty(), account = read(LoginKeys.Account).orEmpty()),
        )
    }

    // A store that fails remembers nothing; it never stops the login.
    private fun read(key: String): String? = try {
        store.read(key)
    } catch (e: CancellationException) {
        throw e
    } catch (e: Exception) {
        null
    }

    private fun write(key: String, value: String) {
        try {
            store.write(key, value)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            // nothing to do
        }
    }

    private fun delete(key: String) {
        try {
            store.delete(key)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            // nothing to do
        }
    }
}
