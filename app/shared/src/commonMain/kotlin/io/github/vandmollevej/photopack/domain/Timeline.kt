package io.github.vandmollevej.photopack.domain

/** How coarse the timeline is: one section per year, month or day. */
enum class Zoom { Year, Month, Day }

/** One block of the timeline. [key] is "2026", "2026-12" or "2026-12-25". */
data class Section(val key: String, val photos: List<Photo>)

internal data class CivilDate(val year: Int, val month: Int, val day: Int)

/** The calendar date of a moment, seen from a time zone that is [utcOffsetMinutes] ahead of UTC. */
internal fun civilFromEpochMillis(epochMillis: Long, utcOffsetMinutes: Int): CivilDate {
    val local = epochMillis + utcOffsetMinutes * 60_000L
    val days = local.floorDiv(86_400_000L)
    // Days since 1970-01-01 to a civil date (Howard Hinnant's algorithm), valid for all dates.
    val z = days + 719_468L
    val era = z.floorDiv(146_097L)
    val dayOfEra = z - era * 146_097L
    val yearOfEra = (dayOfEra - dayOfEra / 1_460L + dayOfEra / 36_524L - dayOfEra / 146_096L) / 365L
    val dayOfYear = dayOfEra - (365L * yearOfEra + yearOfEra / 4L - yearOfEra / 100L)
    val monthPart = (5L * dayOfYear + 2L) / 153L
    val day = dayOfYear - (153L * monthPart + 2L) / 5L + 1L
    val month = if (monthPart < 10L) monthPart + 3L else monthPart - 9L
    val year = yearOfEra + era * 400L + if (month <= 2L) 1L else 0L
    return CivilDate(year.toInt(), month.toInt(), day.toInt())
}

/** Groups the photos newest first into sections for the chosen zoom. */
fun groupTimeline(photos: List<Photo>, zoom: Zoom, utcOffsetMinutes: Int = 0): List<Section> {
    val sections = LinkedHashMap<String, MutableList<Photo>>()
    for (photo in photos.sortedByDescending { it.takenAtEpochMillis }) {
        val date = civilFromEpochMillis(photo.takenAtEpochMillis, utcOffsetMinutes)
        val month = date.month.toString().padStart(2, '0')
        val day = date.day.toString().padStart(2, '0')
        val key = when (zoom) {
            Zoom.Year -> "${date.year}"
            Zoom.Month -> "${date.year}-$month"
            Zoom.Day -> "${date.year}-$month-$day"
        }
        sections.getOrPut(key) { mutableListOf() }.add(photo)
    }
    return sections.map { (key, items) -> Section(key, items) }
}
