package io.github.vandmollevej.photopack.net

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertIs

class ServerAddressTest {
    private fun target(raw: String): ServerTarget {
        val parsed = parseServerInput(raw)
        assertIs<ParsedServer.Ok>(parsed, "'$raw' should be accepted")
        return parsed.target
    }

    private fun problem(raw: String): ServerInputProblem {
        val parsed = parseServerInput(raw)
        assertIs<ParsedServer.Rejected>(parsed, "'$raw' should be refused")
        return parsed.problem
    }

    @Test
    fun domainNamesAndAddresses() {
        assertEquals(ServerTarget.Address("nas.example.net", null), target("nas.example.net"))
        assertEquals(ServerTarget.Address("nas.example.net", null), target("  NAS.Example.NET  "))
        assertEquals(ServerTarget.Address("nas.example.net", 5001), target("nas.example.net:5001"))
        assertEquals(ServerTarget.Address("192.0.2.10", 5001), target("192.0.2.10:5001"))
        assertEquals(ServerTarget.Address("192.0.2.10", null), target("192.0.2.10"))
        assertEquals(ServerTarget.Address("diskstation", 5001), target("diskstation:5001"))
        assertEquals(ServerTarget.Address("localhost", null), target("localhost"))
    }

    @Test
    fun aLeadingHttpsAndAnythingAfterTheAddressAreDropped() {
        assertEquals(ServerTarget.Address("nas.example.net", 5001), target("https://nas.example.net:5001/"))
        assertEquals(ServerTarget.Address("nas.example.net", null), target("HTTPS://nas.example.net/webman/index.cgi?x=1#y"))
        assertEquals(ServerTarget.Address("nas.example.net", 8443), target("nas.example.net:8443/photo"))
    }

    @Test
    fun ipv6AddressesMustBeInBrackets() {
        assertEquals(ServerTarget.Address("2001:db8::1", 5001), target("[2001:db8::1]:5001"))
        assertEquals(ServerTarget.Address("2001:db8::1", null), target("https://[2001:DB8::1]"))
        assertEquals(ServerInputProblem.Invalid, problem("2001:db8::1"))
        assertEquals(ServerInputProblem.Invalid, problem("[2001:db8::1"))
        assertEquals(ServerInputProblem.Invalid, problem("[]:80"))
        assertEquals(ServerInputProblem.Invalid, problem("[nas]:80"))
        assertEquals(ServerInputProblem.Invalid, problem("[2001:db8::1]x"))
    }

    @Test
    fun aNameWithoutADotAndWithoutAPortIsAQuickConnectId() {
        assertEquals(ServerTarget.QuickConnect("myid"), target("myid"))
        assertEquals(ServerTarget.QuickConnect("myid"), target("  MyId "))
        assertEquals(ServerTarget.QuickConnect("my-id-2"), target("my-id-2"))
    }

    @Test
    fun aQuickConnectAddressGivesItsId() {
        assertEquals(ServerTarget.QuickConnect("myid"), target("myid.quickconnect.to"))
        assertEquals(ServerTarget.QuickConnect("myid"), target("https://myid.eu.quickconnect.to/"))
        assertEquals(ServerTarget.QuickConnect("myid"), target("quickconnect.to/myid"))
        assertEquals(ServerTarget.QuickConnect("myid"), target("https://quickconnect.to/MyId/photo"))
        assertEquals(ServerInputProblem.Invalid, problem("quickconnect.to"))
        assertEquals(ServerInputProblem.Invalid, problem("quickconnect.to/-bad"))
    }

    @Test
    fun plainHttpIsRefusedBecauseALoginMustNeverTravelInTheClear() {
        assertEquals(ServerInputProblem.PlainHttp, problem("http://nas.example.net"))
        assertEquals(ServerInputProblem.PlainHttp, problem("HTTP://192.0.2.10:5000"))
    }

    @Test
    fun nothingTypedIsRefused() {
        assertEquals(ServerInputProblem.Empty, problem(""))
        assertEquals(ServerInputProblem.Empty, problem("   "))
    }

    @Test
    fun whatCannotBeAnAddressIsRefused() {
        for (raw in listOf(
            "ftp://nas.example.net",
            "nas.example.net:",
            "nas.example.net:0",
            "nas.example.net:65536",
            "nas.example.net:-1",
            "nas.example.net:abc",
            "nas.example.net:123456",
            "a b",
            "user@nas.example.net",
            "-bad.example.net",
            "bad-.example.net",
            "bad_name.example.net",
            "nas..example.net",
            ".example.net",
            "nas.example.net.:5001x",
            "https://",
            "/photo",
            "my_id",
            "myid:",
        )) {
            assertEquals(ServerInputProblem.Invalid, problem(raw), "'$raw'")
        }
    }

    @Test
    fun theProblemsHaveSentencesOfTheirOwn() {
        assertEquals(Problem.ServerEmpty, ServerInputProblem.Empty.toProblem())
        assertEquals(Problem.ServerPlainHttp, ServerInputProblem.PlainHttp.toProblem())
        assertEquals(Problem.ServerInvalid, ServerInputProblem.Invalid.toProblem())
    }

    @Test
    fun theAddressesToTry() {
        assertEquals(
            listOf("https://nas.example.net", "https://nas.example.net:5001"),
            ServerTarget.Address("nas.example.net", null).baseUrls(),
        )
        assertEquals(listOf("https://nas.example.net:5001"), ServerTarget.Address("nas.example.net", 5001).baseUrls())
        assertEquals(listOf("https://nas.example.net"), ServerTarget.Address("nas.example.net", 443).baseUrls())
        assertEquals(listOf("https://[2001:db8::1]:5001"), ServerTarget.Address("2001:db8::1", 5001).baseUrls())
    }
}
