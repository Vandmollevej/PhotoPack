package io.github.vandmollevej.photopack.net

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull

class Rfc3339Test {
    @Test
    fun theTimesTheServerWritesAreRead() {
        assertEquals(1_766_620_800_000L, parseRfc3339Millis("2025-12-25T00:00:00Z"))
        assertEquals(1_735_732_800_000L, parseRfc3339Millis("2025-01-01T12:00:00Z"))
        assertEquals(0L, parseRfc3339Millis("1970-01-01T00:00:00Z"))
        assertEquals(1_709_251_199_000L, parseRfc3339Millis("2024-02-29T23:59:59Z")) // a leap day
        assertEquals(946_684_799_000L, parseRfc3339Millis("1999-12-31T23:59:59Z"))
        assertEquals(4_107_542_400_000L, parseRfc3339Millis("2100-03-01T00:00:00Z")) // 2100 is not a leap year
        assertEquals(-14_182_940_000L, parseRfc3339Millis("1969-07-20T20:17:40Z")) // before 1970
    }

    @Test
    fun anOffsetAndAFractionAreUnderstood() {
        assertEquals(1_735_729_200_000L, parseRfc3339Millis("2025-01-01T12:00:00+01:00"))
        assertEquals(1_735_732_800_000L, parseRfc3339Millis("2025-01-01T07:00:00-05:00"))
        assertEquals(1_735_732_800_500L, parseRfc3339Millis("2025-01-01T12:00:00.5Z"))
        assertEquals(1_735_732_800_123L, parseRfc3339Millis("2025-01-01T12:00:00.123456789Z"))
        assertEquals(1_735_732_800_000L, parseRfc3339Millis(" 2025-01-01t12:00:00z "))
    }

    @Test
    fun whatIsNotATimeIsNull() {
        for (text in listOf("", "yesterday", "2025-01-01", "2025-01-01T12:00:00", "2025-13-01T00:00:00Z", "2025-02-29T00:00:00Z",
            "2025-04-31T00:00:00Z", "2025-01-01T24:00:00Z", "2025-01-01T12:60:00Z", "2025-01-01T12:00:61Z", "2025-01-01T12:00:00+24:00",
            "2025-01-01T12:00:00+0100", "20250101T120000Z")) {
            assertNull(parseRfc3339Millis(text), text)
        }
    }
}
