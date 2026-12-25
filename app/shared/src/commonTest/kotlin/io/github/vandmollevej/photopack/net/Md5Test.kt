package io.github.vandmollevej.photopack.net

import kotlin.test.Test
import kotlin.test.assertEquals

/** The test suite of RFC 1321, and a few more. */
class Md5Test {
    @Test
    fun theKnownAnswers() {
        val answers = mapOf(
            "" to "d41d8cd98f00b204e9800998ecf8427e",
            "a" to "0cc175b9c0f1b6a831c399e269772661",
            "abc" to "900150983cd24fb0d6963f7d28e17f72",
            "message digest" to "f96b697d7cb7938d525a2f31aaf161d0",
            "abcdefghijklmnopqrstuvwxyz" to "c3fcd3d76192e4007dfb496cca67e13b",
            "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789" to "d174ab98d277d9f5a5611c2c9f419d9f",
            "12345678901234567890123456789012345678901234567890123456789012345678901234567890" to
                "57edf4a22be3c955ac49da2e2107b67a",
            "The quick brown fox jumps over the lazy dog" to "9e107d9d372bb6826bd81d3542a419d6",
        )
        for ((text, md5) in answers) assertEquals(md5, Md5.hex(text), "MD5 of '$text'")
    }

    @Test
    fun messagesAroundTheBlockBoundary() {
        // 55, 56, 63, 64 and 65 bytes (where the padding changes shape), then two and sixteen blocks.
        val answers = mapOf(
            55 to "ef1772b6dff9a122358552954ad0df65",
            56 to "3b0c8ac703f828b04c6c197006d17218",
            63 to "b06521f39153d618550606be297466d5",
            64 to "014842d480b571495a4a0363793f7367",
            65 to "c743a45e0d2e6a95cb859adae0248435",
            119 to "8a7bd0732ed6a28ce75f6dabc90e1613",
            120 to "5f61c0ccad4cac44c75ff505e1f1e537",
            1000 to "cabe45dcc9ae5b66ba86600cca6b8ba8",
        )
        for ((length, md5) in answers) assertEquals(md5, Md5.hex("a".repeat(length)), "MD5 of $length times 'a'")
    }
}
