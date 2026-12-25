package io.github.vandmollevej.photopack.net

/** What the user typed in the server field, understood. */
sealed interface ServerTarget {
    /** A host name or an IP address, with a port when one was typed. IPv6 addresses are kept without brackets. */
    data class Address(val host: String, val port: Int?) : ServerTarget

    /** A QuickConnect ID. */
    data class QuickConnect(val id: String) : ServerTarget
}

/** Why the text in the server field cannot be used. */
enum class ServerInputProblem {
    Empty,

    /** `http://` was typed. Only secure connections are used. */
    PlainHttp,
    Invalid,
    ;

    fun toProblem(): Problem = when (this) {
        Empty -> Problem.ServerEmpty
        PlainHttp -> Problem.ServerPlainHttp
        Invalid -> Problem.ServerInvalid
    }
}

sealed interface ParsedServer {
    data class Ok(val target: ServerTarget) : ParsedServer
    data class Rejected(val problem: ServerInputProblem) : ParsedServer
}

private const val QUICKCONNECT_DOMAIN = "quickconnect.to"

/**
 * Reads the server field. It accepts what Synology Photos accepts: a QuickConnect ID, a domain name or an IP address,
 * with a port if needed. A leading `https://` and anything after the address (a path, a query) are dropped. `http://` is
 * refused, because a login must never travel in the clear. A name without a dot and without a port is a QuickConnect ID.
 * A name that ends in `.quickconnect.to` is a QuickConnect address and gives its ID.
 */
fun parseServerInput(raw: String): ParsedServer {
    var text = raw.trim()
    if (text.isEmpty()) return reject(ServerInputProblem.Empty)

    val schemeEnd = text.indexOf("://")
    if (schemeEnd >= 0) {
        when (text.substring(0, schemeEnd).lowercase()) {
            "https" -> text = text.substring(schemeEnd + 3)
            "http" -> return reject(ServerInputProblem.PlainHttp)
            else -> return reject(ServerInputProblem.Invalid)
        }
    }

    val pathStart = text.indexOfFirst { it == '/' || it == '?' || it == '#' }
    val authority = if (pathStart >= 0) text.substring(0, pathStart) else text
    val path = if (pathStart >= 0) text.substring(pathStart) else ""
    if (authority.isEmpty() || authority.any { it.isWhitespace() || it == '@' || it == '\\' }) {
        return reject(ServerInputProblem.Invalid)
    }

    val host: String
    val portText: String?
    if (authority.startsWith("[")) {
        val close = authority.indexOf(']')
        if (close < 0) return reject(ServerInputProblem.Invalid)
        host = authority.substring(1, close).lowercase()
        val rest = authority.substring(close + 1)
        portText = when {
            rest.isEmpty() -> null
            rest.startsWith(":") -> rest.substring(1)
            else -> return reject(ServerInputProblem.Invalid)
        }
        if (host.isEmpty() || !host.all { it in '0'..'9' || it in 'a'..'f' || it == ':' || it == '.' } || ':' !in host) {
            return reject(ServerInputProblem.Invalid)
        }
    } else {
        val colons = authority.count { it == ':' }
        when (colons) {
            0 -> {
                host = authority.lowercase()
                portText = null
            }
            1 -> {
                host = authority.substringBefore(':').lowercase()
                portText = authority.substringAfter(':')
            }
            else -> return reject(ServerInputProblem.Invalid) // an IPv6 address must be in brackets
        }
        if (!isValidHostName(host)) return reject(ServerInputProblem.Invalid)
    }

    val port = if (portText == null) {
        null
    } else {
        if (portText.isEmpty() || !portText.all { it in '0'..'9' } || portText.length > 5) return reject(ServerInputProblem.Invalid)
        val value = portText.toInt()
        if (value !in 1..65535) return reject(ServerInputProblem.Invalid)
        value
    }

    // quickconnect.to/myid
    if (host == QUICKCONNECT_DOMAIN) {
        val id = path.removePrefix("/").substringBefore('/').substringBefore('?').substringBefore('#').lowercase()
        return if (isValidQuickConnectId(id)) ok(ServerTarget.QuickConnect(id)) else reject(ServerInputProblem.Invalid)
    }
    // myid.quickconnect.to and myid.eu.quickconnect.to
    if (host.endsWith(".$QUICKCONNECT_DOMAIN")) {
        val id = host.substringBefore('.')
        return if (isValidQuickConnectId(id)) ok(ServerTarget.QuickConnect(id)) else reject(ServerInputProblem.Invalid)
    }
    // A name without a dot and without a port is a QuickConnect ID.
    if ('.' !in host && ':' !in host && port == null && host != "localhost") {
        return if (isValidQuickConnectId(host)) ok(ServerTarget.QuickConnect(host)) else reject(ServerInputProblem.Invalid)
    }
    return ok(ServerTarget.Address(host, port))
}

private fun ok(target: ServerTarget): ParsedServer = ParsedServer.Ok(target)

private fun reject(problem: ServerInputProblem): ParsedServer = ParsedServer.Rejected(problem)

private fun isValidQuickConnectId(id: String): Boolean =
    id.isNotEmpty() && id.length <= 63 && id.first().let { it in 'a'..'z' || it in '0'..'9' } &&
        id.all { it in 'a'..'z' || it in '0'..'9' || it == '-' }

private fun isValidHostName(host: String): Boolean {
    if (host.isEmpty() || host.length > 253) return false
    return host.split('.').all { label ->
        label.isNotEmpty() && label.length <= 63 && !label.startsWith('-') && !label.endsWith('-') &&
            label.all { it in 'a'..'z' || it in '0'..'9' || it == '-' }
    }
}

/** `https://host`, with the port only when it is not 443, and brackets around an IPv6 address. */
fun httpsUrl(host: String, port: Int?): String {
    val name = if (':' in host) "[$host]" else host
    return if (port == null || port == 443) "https://$name" else "https://$name:$port"
}

/**
 * The addresses to try for a typed address. A port that was typed is used as it is. Without one, 443 is tried first
 * (a reverse proxy or a router that forwards it) and then 5001, which is where DSM itself listens by default.
 */
fun ServerTarget.Address.baseUrls(): List<String> =
    if (port != null) listOf(httpsUrl(host, port)) else listOf(httpsUrl(host, null), httpsUrl(host, 5001))
