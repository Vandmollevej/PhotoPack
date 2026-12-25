package io.github.vandmollevej.photopack.net

import io.ktor.client.HttpClient
import io.ktor.client.engine.mock.respond
import io.ktor.http.HttpStatusCode
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.test.runTest
import kotlin.test.Test
import kotlin.test.assertEquals

class LocatorTest {
    private val ezid = Md5.hex("myid")

    /** A network in which the DSMs at [hosts] ("host:port") answer the ping, and nothing else does. */
    private fun network(vararg hosts: String, quickConnect: String? = null, ping: String? = null): HttpClient = mockClient { request ->
        when {
            request.url.host == "global.quickconnect.to" ->
                if (quickConnect == null) throw RuntimeException("Unable to resolve host") else respond(quickConnect, HttpStatusCode.OK, jsonHeaders())
            request.hostAndPort in hosts && request.url.encodedPath == "/webman/pingpong.cgi" ->
                respond(ping ?: pingAnswer(), HttpStatusCode.OK, jsonHeaders())
            else -> throw RuntimeException("Failed to connect to ${request.hostAndPort}")
        }
    }

    private fun locator(client: HttpClient, timeout: Long = 3_000) =
        ServerLocator(client, QuickConnectResolver(client), probeTimeoutMillis = timeout)

    private fun address(host: String, port: Int? = null) = ServerTarget.Address(host, port)

    @Test
    fun anAddressThatAnswers() = runTest {
        val result = locator(network("nas.example.net:5001")).locate(address("nas.example.net", 5001))
        assertEquals(LocateResult.Found("https://nas.example.net:5001"), result)
    }

    @Test
    fun withoutAPortTheOrdinaryHttpsPortComesFirstAndThenTheOneOfDsm() = runTest {
        val both = network("nas.example.net:443", "nas.example.net:5001")
        assertEquals(LocateResult.Found("https://nas.example.net"), locator(both).locate(address("nas.example.net")))
        val dsmOnly = network("nas.example.net:5001")
        assertEquals(LocateResult.Found("https://nas.example.net:5001"), locator(dsmOnly).locate(address("nas.example.net")))
    }

    @Test
    fun theAddressThatWorkedLastTimeIsTriedFirst() = runTest {
        val both = network("nas.example.net:443", "nas.example.net:5001")
        val result = locator(both).locate(address("nas.example.net"), lastGood = "https://nas.example.net:5001")
        assertEquals(LocateResult.Found("https://nas.example.net:5001"), result)
        // An address that is not one of the candidates of this target is not trusted.
        val other = locator(both).locate(address("nas.example.net"), lastGood = "https://elsewhere.example.net")
        assertEquals(LocateResult.Found("https://nas.example.net"), other)
    }

    @Test
    fun nothingAnswering() = runTest {
        assertEquals(LocateResult.Failed(Problem.Unreachable), locator(network()).locate(address("nas.example.net", 5001)))
    }

    @Test
    fun aServerThatNeverAnswersIsGivenUpOn() = runTest {
        val client = mockClient { awaitCancellation() }
        assertEquals(LocateResult.Failed(Problem.Unreachable), locator(client, timeout = 50).locate(address("nas.example.net", 5001)))
    }

    @Test
    fun aCertificateThePhoneDoesNotTrust() = runTest {
        val client = mockClient { throw RuntimeException("javax.net.ssl.SSLHandshakeException: Trust anchor for certification path not found.") }
        assertEquals(LocateResult.Failed(Problem.CertificateNotTrusted), locator(client).locate(address("192.0.2.10", 5001)))
    }

    @Test
    fun somethingThatAnswersButIsNotDsm() = runTest {
        for (answer in listOf("<html>router</html>", """{"success":false}""", "{}", "[]", "")) {
            val client = mockClient { respond(answer, HttpStatusCode.OK, jsonHeaders()) }
            assertEquals(LocateResult.Failed(Problem.NotDsm), locator(client).locate(address("nas.example.net", 5001)), "'$answer'")
        }
        val notFound = mockClient { respond("", HttpStatusCode.NotFound) }
        assertEquals(LocateResult.Failed(Problem.NotDsm), locator(notFound).locate(address("nas.example.net", 5001)))
    }

    @Test
    fun aCertificateProblemIsToldInsteadOfAnAddressThatSimplyDoesNotAnswer() = runTest {
        // 443 has a certificate that is not trusted, 5001 is closed.
        val client = mockClient { request ->
            if (request.url.port == 443) throw RuntimeException("SSLPeerUnverifiedException: Hostname not verified") else throw RuntimeException("Connection refused")
        }
        assertEquals(LocateResult.Failed(Problem.CertificateNotTrusted), locator(client).locate(address("nas.example.net")))
    }

    // ---- QuickConnect IDs

    private val quickConnectTarget = ServerTarget.QuickConnect("myid")

    @Test
    fun aQuickConnectIdIsFoundThroughTheNamesSynologyGives() = runTest {
        val client = network(
            "nas.example.net:5001",
            quickConnect = quickConnectAnswer(fqdn = "nas.example.net"),
            ping = pingAnswer(ezid),
        )
        assertEquals(LocateResult.Found("https://nas.example.net:5001"), locator(client).locate(quickConnectTarget))
    }

    @Test
    fun theNameOfTheHomeNetworkIsPreferred() = runTest {
        val client = network(
            "192-0-2-10.myid.direct.example.net:5001",
            "nas.example.net:5001",
            quickConnect = quickConnectAnswer(fqdn = "nas.example.net", smartLan = listOf("192-0-2-10.myid.direct.example.net")),
            ping = pingAnswer(ezid),
        )
        assertEquals(LocateResult.Found("https://192-0-2-10.myid.direct.example.net:5001"), locator(client).locate(quickConnectTarget))
    }

    @Test
    fun aNasThatIsAnotherOneThanTheIdPointsToIsNotUsed() = runTest {
        val client = network(
            "nas.example.net:5001",
            quickConnect = quickConnectAnswer(fqdn = "nas.example.net"),
            ping = pingAnswer(Md5.hex("someone-else")),
        )
        assertEquals(LocateResult.Failed(Problem.NotDsm), locator(client).locate(quickConnectTarget))
        // A ping without the answer that proves who it is, is not enough for a QuickConnect ID.
        val noProof = network("nas.example.net:5001", quickConnect = quickConnectAnswer(fqdn = "nas.example.net"), ping = pingAnswer())
        assertEquals(LocateResult.Failed(Problem.NotDsm), locator(noProof).locate(quickConnectTarget))
    }

    @Test
    fun anIdThatDoesNotExist() = runTest {
        val client = network(quickConnect = quickConnectAnswer(errno = 4))
        assertEquals(LocateResult.Failed(Problem.QuickConnectNotFound), locator(client).locate(quickConnectTarget))
    }

    @Test
    fun aNasThatIsFoundButCannotBeReachedDirectly() = runTest {
        val client = network(quickConnect = quickConnectAnswer(fqdn = "nas.example.net"))
        assertEquals(LocateResult.Failed(Problem.NoDirectRoute), locator(client).locate(quickConnectTarget))
        // Only bare IP addresses to go by: there is nothing to try.
        val onlyAddresses = network(quickConnect = quickConnectAnswer(fqdn = "NULL", ddns = "NULL"))
        assertEquals(LocateResult.Failed(Problem.NoDirectRoute), locator(onlyAddresses).locate(quickConnectTarget))
    }

    @Test
    fun synologysServerThatCannotBeReached() = runTest {
        assertEquals(LocateResult.Failed(Problem.Unreachable), locator(network()).locate(quickConnectTarget))
    }
}
