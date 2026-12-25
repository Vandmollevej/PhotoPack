package io.github.vandmollevej.photopack.net

import io.ktor.client.HttpClient
import io.ktor.client.request.post
import io.ktor.client.request.setBody
import io.ktor.client.statement.bodyAsText
import io.ktor.http.ContentType
import io.ktor.http.contentType
import io.ktor.http.isSuccess
import kotlinx.coroutines.CancellationException
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

/** A host and port to try. */
data class Candidate(val host: String, val port: Int)

/**
 * What Synology's QuickConnect server knows about a NAS. Synology does not document the lookup. It is the one that
 * Synology's own apps make, and open-source clients show it, so every field is read defensively: anything missing or of
 * another type is simply left out.
 */
data class QuickConnectInfo(
    val serverId: String,
    /** The port DSM listens on (HTTPS). */
    val port: Int,
    /** The port the NAS is known by from outside, when it differs from [port]. */
    val externalPort: Int?,
    val fqdn: String?,
    val ddns: String?,
    val smartLan: List<String>,
    val smartLanV6: List<String>,
    val smartHost: String?,
) {
    /**
     * The names to try, best first: Smart DNS names of the home network (they have a certificate that the phone trusts,
     * which a bare IP address does not), then the NAS's own domain names, then the other Smart DNS names. Bare IP
     * addresses are left out, because a certificate is never made for one.
     */
    fun candidates(): List<Candidate> {
        val out = mutableListOf<Candidate>()

        fun add(host: String?, vararg ports: Int?) {
            if (host.isNullOrBlank()) return
            for (p in ports) if (p != null && p > 0 && Candidate(host, p) !in out) out += Candidate(host, p)
        }
        smartLan.filterNot { it.startsWith("syn4-") }.forEach { add(it, port) }
        smartLanV6.filterNot { it.startsWith("syn6-") }.forEach { add(it, port) }
        add(fqdn, port, externalPort)
        add(ddns, port, externalPort)
        add(smartHost, port, externalPort)
        smartLan.filter { it.startsWith("syn4-") }.forEach { add(it, port, externalPort) }
        smartLanV6.filter { it.startsWith("syn6-") }.forEach { add(it, port, externalPort) }
        return out
    }

    /** What DSM's ping must answer to show that this is the NAS the ID points to. */
    val expectedEzid: String get() = Md5.hex(serverId)
}

sealed interface ResolveResult {
    data class Found(val info: QuickConnectInfo) : ResolveResult

    /** Synology's server answered, but knows no such NAS. */
    data object NotFound : ResolveResult

    /** Synology's server could not be reached, or its answer could not be read. */
    data class Unavailable(val problem: Problem) : ResolveResult
}

private val lenientJson = Json { ignoreUnknownKeys = true; isLenient = true }

/** Reads the answer of `get_server_info`. It is an array of two objects: the HTTPS question and the HTTP question. */
fun parseQuickConnectAnswer(body: String, askedId: String): ResolveResult {
    val root: JsonElement = try {
        lenientJson.parseToJsonElement(body)
    } catch (e: CancellationException) {
        throw e
    } catch (e: Exception) {
        return ResolveResult.Unavailable(Problem.Unexpected)
    }
    val first = (root as? JsonArray)?.firstOrNull() as? JsonObject ?: return ResolveResult.Unavailable(Problem.Unexpected)
    val errno = first["errno"].asInt() ?: return ResolveResult.Unavailable(Problem.Unexpected)
    if (errno != 0) return ResolveResult.NotFound

    val server = first["server"] as? JsonObject
    val service = first["service"] as? JsonObject
    val smart = first["smartdns"] as? JsonObject
    val port = service?.get("port").asInt()?.takeIf { it in 1..65535 } ?: return ResolveResult.Unavailable(Problem.Unexpected)
    val extPort = service?.get("ext_port").asInt()?.takeIf { it in 1..65535 && it != port }
    return ResolveResult.Found(
        QuickConnectInfo(
            serverId = server?.get("serverID").asText() ?: askedId,
            port = port,
            externalPort = extPort,
            fqdn = server?.get("fqdn").asHost(),
            ddns = server?.get("ddns").asHost(),
            smartLan = smart?.get("lan").asHosts(),
            smartLanV6 = smart?.get("lanv6").asHosts(),
            smartHost = smart?.get("host").asHost(),
        ),
    )
}

/** Asks Synology's QuickConnect server where a NAS is. */
class QuickConnectResolver(
    private val http: HttpClient,
    private val endpoint: String = "https://global.quickconnect.to/Serv.php",
) {
    suspend fun resolve(id: String): ResolveResult {
        val question = buildJsonArray {
            for (service in listOf("dsm_portal_https", "dsm_portal")) {
                add(
                    buildJsonObject {
                        put("version", 1)
                        put("command", "get_server_info")
                        put("stop_when_error", false)
                        put("stop_when_success", false)
                        put("id", service)
                        put("serverID", id)
                        put("is_gofile", false)
                    },
                )
            }
        }.toString()
        val response = try {
            http.post(endpoint) {
                contentType(ContentType.Application.Json)
                setBody(question)
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            return ResolveResult.Unavailable(e.toProblem())
        }
        if (!response.status.isSuccess()) return ResolveResult.Unavailable(Problem.Unreachable)
        return parseQuickConnectAnswer(response.bodyAsText(), id)
    }
}
