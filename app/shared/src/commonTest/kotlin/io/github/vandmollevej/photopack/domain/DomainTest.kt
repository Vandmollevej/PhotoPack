package io.github.vandmollevej.photopack.domain

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

class DomainTest {
    @Test
    fun viewModeStepsThroughAllFourAndStartsOver() {
        var mode = ViewMode.Squares
        val seen = mutableListOf(mode)
        repeat(4) {
            mode = mode.next()
            seen += mode
        }
        assertEquals(
            listOf(ViewMode.Squares, ViewMode.ActualSize, ViewMode.Adapted, ViewMode.Detail, ViewMode.Squares),
            seen,
        )
    }

    @Test
    fun civilDateOfKnownMoments() {
        assertEquals(CivilDate(1970, 1, 1), civilFromEpochMillis(0L, 0))
        assertEquals(CivilDate(1969, 12, 31), civilFromEpochMillis(-86_400_000L, 0))
        assertEquals(CivilDate(2000, 2, 29), civilFromEpochMillis(951_782_400_000L, 0))
        assertEquals(CivilDate(2024, 12, 31), civilFromEpochMillis(1_735_689_599_000L, 0))
        // One hour ahead of UTC, the same moment is already New Year's Day.
        assertEquals(CivilDate(2025, 1, 1), civilFromEpochMillis(1_735_689_599_000L, 60))
    }

    @Test
    fun timelineGroupsNewestFirst() {
        val dec2025 = 1_766_620_800_000L // 2025-12-25T00:00:00Z
        val day = 86_400_000L
        val photos = listOf(
            Photo("a", dec2025),
            Photo("b", dec2025 + 3_600_000L),
            Photo("c", dec2025 - 2 * day),
            Photo("d", 951_782_400_000L),
        )
        val years = groupTimeline(photos, Zoom.Year)
        assertEquals(listOf("2025", "2000"), years.map { it.key })
        assertEquals(listOf("b", "a", "c"), years[0].photos.map { it.id })

        val days = groupTimeline(photos, Zoom.Day)
        assertEquals(listOf("2025-12-25", "2025-12-23", "2000-02-29"), days.map { it.key })
        assertEquals(listOf("b", "a"), days[0].photos.map { it.id })

        assertEquals(listOf("2025-12", "2000-02"), groupTimeline(photos, Zoom.Month).map { it.key })
    }

    @Test
    fun selectionTogglesAndSelectsRanges() {
        val ids = listOf("p0", "p1", "p2", "p3", "p4")
        var selection = Selection()
        assertFalse(selection.isSelecting)

        selection = selection.toggle("p1")
        assertTrue(selection.isSelecting)
        selection = selection.toggle("p1")
        assertFalse(selection.isSelecting)

        selection = selection.selectRange(ids, 3, 1)
        assertEquals(setOf("p1", "p2", "p3"), selection.ids)
        selection = selection.selectRange(ids, 4, 10)
        assertEquals(setOf("p1", "p2", "p3", "p4"), selection.ids)
        assertEquals(emptySet(), selection.clear().ids)
        assertEquals(Selection(), Selection().selectRange(emptyList(), 0, 5))
    }
}
