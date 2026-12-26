package io.github.vandmollevej.photopack.net

import io.ktor.client.HttpClient
import io.ktor.client.request.forms.submitForm
import io.ktor.client.statement.HttpResponse
import io.ktor.client.statement.bodyAsText
import io.ktor.http.isSuccess
import io.ktor.http.parameters
import kotlinx.coroutines.CancellationException
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull

/** A login at DSM. [sid] and [synoToken] are what every later request to the NAS must carry. */
data class Session(
    val baseUrl: String,
    val account: String,
    val sid: String,
    val synoToken: String?,
)

sealed interface LoginResult {
    /** [deviceId] is DSM's id for this phone: with it a later login can skip the code of two-step verification. */
    data class Success(val session: Session, val deviceId: String?) : LoginResult

    data class Failure(val problem: Problem) : LoginResult
}

/**
 * The error codes of `SYNO.API.Auth` (DSM Login Web API Guide, 2023-04-19): 400 wrong account or password, 401 disabled
 * account, 402 no permission, 403 a code is required, 404 the code is wrong, 406 two-step verification is enforced,
 * 407 blocked address, 408 to 410 about an expired password. Anything else is an error without a sentence of its own.
 */
internal fun problemForLoginError(code: Int?): Problem = when (code) {
    400 -> Problem.WrongCredentials
    401 -> Problem.AccountDisabled
    402 -> Problem.NoPermission
    403 -> Problem.CodeRequired
    404 -> Problem.WrongCode
    406 -> Problem.TwoStepEnforced
    407 -> Problem.IpBlocked
    408, 409 -> Problem.PasswordExpired
    410 -> Problem.PasswordMustChange
    else -> Problem.DsmError
}

/**
 * Logs in at DSM and out again, with `SYNO.API.Auth` version 6 (the one Synology recommends). The password goes in the
 * body of a POST over HTTPS, never in an address.
 */
class DsmAuth(private val http: HttpClient) {
    /**
     * [code] is the one-time code of two-step verification when DSM has asked for it. Sent with it, DSM answers with an
     * id for this phone. [deviceId] is such an id from an earlier login: sent instead of a code, it lets DSM skip the code.
     * With [rememberDevice] false (the user does not want this phone remembered) DSM is not asked for an id and is sent
     * none, so the code is needed at every login.
     */
    suspend fun login(
        baseUrl: String,
        account: String,
        password: String,
        code: String?,
        deviceId: String?,
        deviceName: String,
        rememberDevice: Boolean = true,
    ): LoginResult {
        val response: HttpResponse = try {
            http.submitForm(
                url = "$baseUrl/webapi/entry.cgi",
                formParameters = parameters {
                    append("api", "SYNO.API.Auth")
                    append("version", "6")
                    append("method", "login")
                    append("account", account)
                    append("passwd", password)
                    append("format", "sid")
                    append("enable_syno_token", "yes")
                    when {
                        !code.isNullOrBlank() -> {
                            append("otp_code", code.trim())
                            if (rememberDevice) {
                                append("enable_device_token", "yes")
                                append("device_name", deviceName)
                            }
                        }
                        rememberDevice && !deviceId.isNullOrBlank() -> {
                            append("device_name", deviceName)
                            append("device_id", deviceId)
                        }
                    }
                },
            )
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            return LoginResult.Failure(e.toProblem())
        }

        if (response.status.value in 500..599) return LoginResult.Failure(Problem.Unreachable)
        if (!response.status.isSuccess()) return LoginResult.Failure(Problem.NotDsm)
        val json = try {
            Json.parseToJsonElement(response.bodyAsText()) as? JsonObject
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            null
        } ?: return LoginResult.Failure(Problem.NotDsm)

        if ((json["success"] as? JsonPrimitive)?.booleanOrNull == true) {
            val data = json["data"] as? JsonObject ?: return LoginResult.Failure(Problem.Unexpected)
            val sid = data["sid"].asText()?.takeIf { it.isNotEmpty() } ?: return LoginResult.Failure(Problem.Unexpected)
            return LoginResult.Success(
                Session(baseUrl, account, sid, data["synotoken"].asText()?.takeIf { it.isNotEmpty() }),
                data["did"].asText()?.takeIf { it.isNotEmpty() },
            )
        }
        val errorCode = (json["error"] as? JsonObject)?.get("code").asInt()
        return LoginResult.Failure(problemForLoginError(errorCode))
    }

    /** Ends the login at DSM. It is tried once and never fails: a login that cannot be ended times out by itself. */
    suspend fun logout(session: Session) {
        try {
            http.submitForm(
                url = "${session.baseUrl}/webapi/entry.cgi",
                formParameters = parameters {
                    append("api", "SYNO.API.Auth")
                    append("version", "6")
                    append("method", "logout")
                    append("_sid", session.sid)
                },
            )
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            // nothing to do
        }
    }
}
