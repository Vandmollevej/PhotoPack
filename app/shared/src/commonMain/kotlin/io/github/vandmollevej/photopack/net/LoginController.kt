package io.github.vandmollevej.photopack.net

import io.ktor.client.HttpClient
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch

/**
 * What the user has typed on the login screen. [remember] is the box "Remember me on this device": ticked, the login is
 * remembered; not ticked, nothing is (see [LoginController]).
 */
data class LoginForm(
    val server: String = "",
    val account: String = "",
    val password: String = "",
    val code: String = "",
    val remember: Boolean = true,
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

    /** The box "Remember me on this device": "yes" or "no", and nothing at all counts as "yes". The only thing kept when the box is not ticked. */
    const val Remember = "remember"

    /** Everything that is remembered about a login when the box is ticked, and so everything that is forgotten when it is not. */
    val Remembered = listOf(Server, Account, Password, BaseUrl, DeviceId, DeviceAccount)
}

/**
 * The login of the app, from the first start to logging out.
 *
 * With the box "Remember me on this device" ticked (it is, to begin with) it remembers the login in the [SecureStore]
 * until the user logs out, as Synology Photos does: the server and the account as typed, the password, and DSM's id for
 * this phone, which lets DSM skip the code of two-step verification the next time. At every start it logs in again with
 * what it remembers, because DSM's own login is the only proof that the account and the server are still right.
 *
 * With the box not ticked it remembers nothing but the box itself: no password, no id of the phone, no login at the
 * start, and DSM is not asked to remember the phone, so the code is needed at every login. Unticking the box, and
 * logging out, forget everything that was remembered. The box is kept either way.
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

    /** The user typed something, or ticked or unticked the box. Unticking it forgets what was remembered at once. */
    fun update(form: LoginForm) {
        val current = mutableState.value
        if (current.phase != LoginPhase.Form) return
        if (form.remember != current.form.remember) {
            keepChoice(form.remember)
            if (!form.remember) forget()
        }
        mutableState.value = current.copy(form = form)
    }

    /** The user pressed the button. */
    fun submit() = launchOne { logIn(mutableState.value.form, mutableState.value.needsCode) }

    /** Ends the login at DSM and forgets everything that was remembered, the server and the account too. The box stays as it was. */
    fun logout() = launchOne { doLogout() }

    // One thing at a time: a second tap while the first is working does nothing.
    private fun launchOne(block: suspend () -> Unit) {
        if (running?.isActive == true) return
        running = scope.launch { block() }
    }

    private suspend fun restore() {
        if (!choice()) {
            // Remembers nothing, and so logs in with nothing: not even with what an earlier run left behind. When the
            // start is DSM ending the login while the app runs, the screen says so, and keeps what was typed in this run.
            forget()
            val before = mutableState.value
            mutableState.value = LoginUiState(
                phase = LoginPhase.Form,
                form = LoginForm(server = before.form.server, account = before.form.account, remember = false),
                problem = Problem.SessionEnded.takeIf { before.phase == LoginPhase.LoggedIn },
            )
            return
        }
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
        val remember = form.remember
        val account = form.account.trim()
        // Nothing typed in the password field: the remembered password is used (a retry after a failed start). With the
        // box not ticked nothing is remembered, so nothing is used.
        val password = form.password.ifEmpty { if (remember) read(LoginKeys.Password).orEmpty() else "" }

        val target = when (val parsed = parseServerInput(form.server)) {
            is ParsedServer.Ok -> parsed.target
            is ParsedServer.Rejected -> return fail(form, needsCode, parsed.problem.toProblem())
        }
        if (account.isEmpty() || password.isEmpty()) {
            return fail(form, needsCode, Problem.WrongCredentials)
        }
        val lastGood = if (remember) read(LoginKeys.BaseUrl) else null
        val baseUrl = when (val found = locator.locate(target, lastGood = lastGood)) {
            is LocateResult.Found -> found.baseUrl
            is LocateResult.Failed -> return fail(form, needsCode, found.problem)
        }

        val deviceId = if (remember) {
            read(LoginKeys.DeviceId)?.takeIf { read(LoginKeys.DeviceAccount).equals(account, ignoreCase = true) }
        } else {
            null
        }
        val code = form.code.trim().takeIf { needsCode && it.isNotEmpty() }
        when (val result = auth.login(baseUrl, account, password, code, deviceId, deviceName, rememberDevice = remember)) {
            is LoginResult.Success -> {
                keepChoice(remember)
                if (remember) keepLogin(form.server.trim(), account, password, baseUrl, result.deviceId ?: deviceId) else forget()
                mutableState.value = LoginUiState(
                    phase = LoginPhase.LoggedIn,
                    form = LoginForm(server = form.server.trim(), account = account, remember = remember),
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

    private fun keepLogin(server: String, account: String, password: String, baseUrl: String, deviceId: String?) {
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
        forget()
        mutableState.value = LoginUiState(phase = LoginPhase.Form, form = LoginForm(remember = choice()))
    }

    /** The box as it was left, kept in the store whether it is ticked or not. */
    private fun keepChoice(remember: Boolean) = write(LoginKeys.Remember, if (remember) "yes" else "no")

    /** Whether the box is ticked: it is, unless the user has unticked it. */
    private fun choice(): Boolean = read(LoginKeys.Remember) != "no"

    /** Deletes everything that is remembered about a login. The box itself is not touched. */
    private fun forget() = LoginKeys.Remembered.forEach { delete(it) }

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
