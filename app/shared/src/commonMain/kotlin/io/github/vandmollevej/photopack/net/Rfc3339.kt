package io.github.vandmollevej.photopack.net

private val rfc3339 = Regex(
    """^(\d{4})-(\d{2})-(\d{2})[Tt ](\d{2}):(\d{2}):(\d{2})(?:\.(\d{1,9}))?(?:([Zz])|([+-])(\d{2}):(\d{2}))$""",
)

/**
 * Reads a time the way the server writes it ("2025-01-01T12:00:00Z"; a fraction of a second and an offset such as
 * "+01:00" are understood too) and gives milliseconds since 1970-01-01T00:00:00Z. Null when the text is not such a time.
 */
internal fun parseRfc3339Millis(text: String): Long? {
    val g = rfc3339.matchEntire(text.trim())?.groupValues ?: return null
    val year = g[1].toInt()
    val month = g[2].toInt()
    val day = g[3].toInt()
    val hour = g[4].toInt()
    val minute = g[5].toInt()
    val second = g[6].toInt()
    if (month !in 1..12 || day !in 1..daysInMonth(year, month)) return null
    if (hour > 23 || minute > 59 || second > 60) return null // 60 is a leap second
    val millis = g[7].padEnd(3, '0').take(3).toInt()
    var offsetSeconds = 0L
    if (g[9].isNotEmpty()) {
        val offsetHour = g[10].toInt()
        val offsetMinute = g[11].toInt()
        if (offsetHour > 23 || offsetMinute > 59) return null
        offsetSeconds = (offsetHour * 60L + offsetMinute) * 60L * (if (g[9] == "-") -1L else 1L)
    }
    val seconds = ((daysFromCivil(year, month, day) * 24 + hour) * 60 + minute) * 60 + second - offsetSeconds
    return seconds * 1000 + millis
}

private fun daysInMonth(year: Int, month: Int): Int = when (month) {
    2 -> if (year % 4 == 0 && (year % 100 != 0 || year % 400 == 0)) 29 else 28
    4, 6, 9, 11 -> 30
    else -> 31
}

/** Days from 1970-01-01 to the given day of the proleptic Gregorian calendar (Howard Hinnant's algorithm). */
private fun daysFromCivil(year: Int, month: Int, day: Int): Long {
    val y = if (month <= 2) year - 1 else year
    val era = (if (y >= 0) y else y - 399) / 400
    val yearOfEra = y - era * 400
    val dayOfYear = (153 * (month + (if (month > 2) -3 else 9)) + 2) / 5 + day - 1
    val dayOfEra = yearOfEra * 365 + yearOfEra / 4 - yearOfEra / 100 + dayOfYear
    return era.toLong() * 146097 + dayOfEra - 719468
}
