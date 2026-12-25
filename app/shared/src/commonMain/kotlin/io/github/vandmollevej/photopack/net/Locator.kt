package io.github.vandmollevej.photopack.net

import io.ktor.client.HttpClient
import io.ktor.client.request.get
import io.ktor.client.statement.bodyAsText
import io.ktor.http.isSuccess
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull

sealed interface LocateResult {
    /** [baseUrl] is `https://host` or `https://host:port`, with nothing after it. */
    data class Found(val baseUrl: String) : LocateResult

    data class Failed(val problem: Problem) : LocateResult
}

/**
 * Finds the DSM that a typed address or a QuickConnect ID stands for. Every candidate is asked at the same time, and
 * the best one that answers is used. "Answers" means that DSM's own ping, `/webman/pingpong.cgi`, answers: that shows
 * that it is a DSM, and for a QuickConnect ID that it is the right one.
 */
class ServerLocator(
    private val http: HttpClient,
    private val quickConnect: QuickConnectResolver,
    private val probeTimeoutMillis: Long = 3_000,
) {
    suspend fun locate(target: ServerTarget, lastGood: String? = null): LocateResult = when (target) {
        is ServerTarget.Address -> {
            val urls = (listOfNotNull(lastGood?.takeIf { it in target.baseUrls() }) + target.baseUrls()).distinct()
            val outcome = firstThatAnswers(urls, expectedEzid = null)
            outcome.url?.let { LocateResult.Found(it) } ?: LocateResult.Failed(outcome.worstProblem())
        }
        is ServerTarget.QuickConnect -> locateQuickConnect(target.id, lastGood)
    }

    private suspend fun locateQuickConnect(id: String, lastGood: String?): LocateResult {
        val info = when (val resolved = quickConnect.resolve(id)) {
            is ResolveResult.Found -> resolved.info
            ResolveResult.NotFound -> return LocateResult.Failed(Problem.QuickConnectNotFound)
            is ResolveResult.Unavailable -> return LocateResult.Failed(resolved.problem)
        }
        val urls = info.candidates().map { httpsUrl(it.host, it.port) }
        val ordered = (listOfNotNull(lastGood?.takeIf { it in urls }) + urls).distinct()
        val outcome = firstThatAnswers(ordered, info.expectedEzid)
        if (outcome.url != null) return LocateResult.Found(outcome.url)
        // Nothing answered. A certificate problem is the one worth telling about; otherwise it is the missing route.
        val problem = outcome.worstProblem()
        return LocateResult.Failed(if (problem == Problem.Unreachable) Problem.NoDirectRoute else problem)
    }

    private class Outcome(val url: String?, val problems: List<Problem>) {
        fun worstProblem(): Problem = when {
            Problem.CertificateNotTrusted in problems -> Problem.CertificateNotTrusted
            Problem.NotDsm in problems -> Problem.NotDsm
            else -> Problem.Unreachable
        }
    }

    private suspend fun firstThatAnswers(urls: List<String>, expectedEzid: String?): Outcome = coroutineScope {
        val probes = urls.map { url -> async { probe(url, expectedEzid) } }
        val problems = mutableListOf<Problem>()
        for ((index, probe) in probes.withIndex()) {
            val result = probe.await()
            if (result == null) {
                probes.forEach { it.cancel() }
                return@coroutineScope Outcome(urls[index], problems)
            }
            problems += result
        }
        Outcome(null, problems)
    }

    /** Null when [baseUrl] answers as a DSM should, otherwise what is wrong. */
    private suspend fun probe(baseUrl: String, expectedEzid: String?): Problem? {
        val answer = try {
            // On a real dispatcher, so that the time limit is real time whatever the caller runs on: a test's clock is
            // virtual and would run the limit out before an answer from another thread arrives.
            withContext(Dispatchers.Default) {
                withTimeoutOrNull(probeTimeoutMillis) {
                    val response = http.get("$baseUrl/webman/pingpong.cgi?action=cors&quickconnect=true")
                    response.status.isSuccess() to response.bodyAsText()
                }
            }
        } catch (e: CancellationException) {
            // Either the caller gave up (then this throws, and the cancellation goes on), or the time limit ran out: Ktor
            // then reports it as a cancellation of its own, which withTimeoutOrNull does not take for its own.
            currentCoroutineContext().ensureActive()
            return Problem.Unreachable
        } catch (e: Exception) {
            return e.toProblem()
        } ?: return Problem.Unreachable
        val (success, body) = answer
        if (!success) return Problem.NotDsm
        val json = try {
            Json.parseToJsonElement(body) as? JsonObject
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            null
        } ?: return Problem.NotDsm
        if ((json["success"] as? JsonPrimitive)?.booleanOrNull != true) return Problem.NotDsm
        if (expectedEzid != null) {
            val ezid = (json["ezid"] as? JsonPrimitive)?.takeIf { it.isString }?.content
            if (ezid == null || !ezid.equals(expectedEzid, ignoreCase = true)) return Problem.NotDsm
        }
        return null
    }
}
