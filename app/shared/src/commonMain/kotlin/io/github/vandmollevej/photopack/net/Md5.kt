package io.github.vandmollevej.photopack.net

import kotlin.math.abs
import kotlin.math.sin

/**
 * MD5, only to check that the NAS that answers is the one a QuickConnect ID points to: DSM's answer to a ping carries
 * the MD5 of the server ID. It is not used for anything that needs to be secure.
 */
internal object Md5 {
    private val shifts = intArrayOf(
        7, 12, 17, 22, 7, 12, 17, 22, 7, 12, 17, 22, 7, 12, 17, 22,
        5, 9, 14, 20, 5, 9, 14, 20, 5, 9, 14, 20, 5, 9, 14, 20,
        4, 11, 16, 23, 4, 11, 16, 23, 4, 11, 16, 23, 4, 11, 16, 23,
        6, 10, 15, 21, 6, 10, 15, 21, 6, 10, 15, 21, 6, 10, 15, 21,
    )

    // floor(2^32 x abs(sin(i + 1)))
    private val constants = IntArray(64) { (abs(sin((it + 1).toDouble())) * 4294967296.0).toLong().toInt() }

    fun hex(text: String): String = hex(text.encodeToByteArray())

    fun hex(data: ByteArray): String =
        digest(data).joinToString("") { (it.toInt() and 0xff).toString(16).padStart(2, '0') }

    fun digest(message: ByteArray): ByteArray {
        var a0 = 0x67452301
        var b0 = 0xefcdab89L.toInt()
        var c0 = 0x98badcfeL.toInt()
        var d0 = 0x10325476

        val padding = ((56 - (message.size + 1) % 64) + 64) % 64
        val padded = ByteArray(message.size + 1 + padding + 8)
        message.copyInto(padded)
        padded[message.size] = 0x80.toByte()
        val bitLength = message.size.toLong() * 8
        for (i in 0 until 8) padded[padded.size - 8 + i] = (bitLength ushr (8 * i)).toByte()

        val words = IntArray(16)
        for (chunk in padded.indices step 64) {
            for (i in 0 until 16) {
                val j = chunk + i * 4
                words[i] = (padded[j].toInt() and 0xff) or
                    ((padded[j + 1].toInt() and 0xff) shl 8) or
                    ((padded[j + 2].toInt() and 0xff) shl 16) or
                    ((padded[j + 3].toInt() and 0xff) shl 24)
            }
            var a = a0
            var b = b0
            var c = c0
            var d = d0
            for (i in 0 until 64) {
                var f: Int
                val g: Int
                when {
                    i < 16 -> {
                        f = (b and c) or (b.inv() and d)
                        g = i
                    }
                    i < 32 -> {
                        f = (d and b) or (d.inv() and c)
                        g = (5 * i + 1) % 16
                    }
                    i < 48 -> {
                        f = b xor c xor d
                        g = (3 * i + 5) % 16
                    }
                    else -> {
                        f = c xor (b or d.inv())
                        g = (7 * i) % 16
                    }
                }
                f = f + a + constants[i] + words[g]
                a = d
                d = c
                c = b
                val shift = shifts[i]
                b = b + ((f shl shift) or (f ushr (32 - shift)))
            }
            a0 += a
            b0 += b
            c0 += c
            d0 += d
        }

        val out = ByteArray(16)
        intArrayOf(a0, b0, c0, d0).forEachIndexed { index, value ->
            for (i in 0 until 4) out[index * 4 + i] = (value ushr (8 * i)).toByte()
        }
        return out
    }
}
