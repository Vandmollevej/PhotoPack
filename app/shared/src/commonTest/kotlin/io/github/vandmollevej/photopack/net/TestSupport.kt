package io.github.vandmollevej.photopack.net

import io.ktor.client.HttpClient
import io.ktor.client.engine.mock.MockEngine
import io.ktor.client.engine.mock.MockRequestHandler
import io.ktor.client.request.forms.FormDataContent
import io.ktor.client.request.HttpRequestData
import io.ktor.http.ContentType
import io.ktor.http.HttpHeaders
import io.ktor.http.Parameters
import io.ktor.http.headersOf

// A made-up NAS: every name here is a documentation name (example.net) and every address is a documentation address.

internal fun jsonHeaders() = headersOf(HttpHeaders.ContentType, ContentType.Application.Json.toString())

internal fun mockClient(handler: MockRequestHandler): HttpClient = HttpClient(MockEngine(handler))

/** The fields of a form that was posted. */
internal fun HttpRequestData.form(): Parameters = (body as FormDataContent).formData

internal val HttpRequestData.hostAndPort: String get() = "${url.host}:${url.port}"

/** What DSM's ping answers. [ezid] is the MD5 of the QuickConnect ID, when the ping is for a QuickConnect ID. */
internal fun pingAnswer(ezid: String? = null): String =
    if (ezid == null) """{"success":true}""" else """{"success":true,"ezid":"$ezid"}"""

/** What Synology's QuickConnect server answers to `get_server_info`: an array of two objects (HTTPS first). */
internal fun quickConnectAnswer(
    serverId: String = "myid",
    port: Int = 5001,
    extPort: Int = 50551,
    fqdn: String = "NULL",
    ddns: String = "NULL",
    smartLan: List<String>? = null,
    smartLanV6: List<String> = emptyList(),
    smartHost: String? = null,
    errno: Int = 0,
): String {
    fun list(items: List<String>) = items.joinToString(",", "[", "]") { "\"$it\"" }
    val smart = if (smartLan == null) {
        ""
    } else {
        val host = if (smartHost == null) "" else ",\"host\":\"$smartHost\""
        "\"smartdns\":{\"lan\":${list(smartLan)},\"lanv6\":${list(smartLanV6)}$host},"
    }
    fun one(servicePort: Int) = """{"command":"get_server_info","env":{"control_host":"qc.example.net","relay_region":"us"},""" +
        """"errno":$errno,"server":{"ddns":"$ddns","ds_state":"CONNECTED","external":{"ip":"203.0.113.7","ipv6":"::"},""" +
        """"fqdn":"$fqdn","gateway":"192.0.2.1","interface":[{"ip":"192.0.2.10","ipv6":[{"addr_type":0,"address":"fe80::1",""" +
        """"prefix_length":64,"scope":"link"}],"mask":"255.255.255.0","name":"eth0"}],"ipv6_tunnel":[],"serverID":"$serverId",""" +
        """"tcp_punch_port":0,"udp_punch_port":36810,"version":"24922"},"service":{"ext_port":$extPort,"pingpong":"CONNECTED",""" +
        """"pingpong_desc":[],"port":$servicePort},$smart"version":1}"""
    return "[${one(port)},${one(5000)}]"
}

/** What DSM answers to a login that has worked. */
internal fun loginSuccess(sid: String = "SID1", token: String? = "TOKEN1", did: String? = null): String {
    val fields = buildList {
        if (did != null) add("\"did\":\"$did\"")
        add("\"is_portal_port\":false")
        add("\"sid\":\"$sid\"")
        if (token != null) add("\"synotoken\":\"$token\"")
    }
    return "{\"data\":{${fields.joinToString(",")}},\"success\":true}"
}

/** What DSM answers to a login that has failed. */
internal fun loginError(code: Int): String = """{"error":{"code":$code},"success":false}"""
