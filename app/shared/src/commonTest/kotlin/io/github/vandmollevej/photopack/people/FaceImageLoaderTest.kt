package io.github.vandmollevej.photopack.people

import io.github.vandmollevej.photopack.net.Problem
import io.github.vandmollevej.photopack.net.ThumbnailResult
import kotlinx.coroutines.test.runTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull

class FaceImageLoaderTest {
    private fun loader(source: FakeSource, budget: Long = 1_000) = FaceImageLoader<String>(
        source = source,
        decode = { bytes -> bytes.decodeToString().takeIf { it != "garbage" } },
        weigh = { it.length },
        budgetBytes = budget,
    )

    @Test
    fun aPictureIsFetchedOnceAndThenKept() = runTest {
        val source = FakeSource()
        val l = loader(source)
        assertEquals("face-a", l.load("face-a"))
        assertEquals("face-a", l.load("face-a"))
        assertEquals(listOf("crop:face-a"), source.calls)
    }

    @Test
    fun aFaceWithoutAPictureIsRememberedAsSuch() = runTest {
        val source = FakeSource()
        source.cropReply = { ThumbnailResult.None }
        val l = loader(source)
        assertNull(l.load("gone"))
        assertNull(l.load("gone"))
        assertEquals(1, source.calls.size)
    }

    @Test
    fun aFailureIsNotRememberedSoTheNextTryAsksAgain() = runTest {
        val source = FakeSource()
        var down = true
        source.cropReply = { if (down) ThumbnailResult.Failed(Problem.Unreachable) else ThumbnailResult.Bytes("back".encodeToByteArray()) }
        val l = loader(source)
        assertNull(l.load("f1"))
        down = false
        assertEquals("back", l.load("f1"))
        assertEquals(2, source.calls.size)
    }

    @Test
    fun aPictureThatCannotBeDecodedGivesNothing() = runTest {
        val source = FakeSource()
        source.cropReply = { ThumbnailResult.Bytes("garbage".encodeToByteArray()) }
        assertNull(loader(source).load("f1"))
    }

    @Test
    fun theOneUsedLongestAgoGoesWhenTheBudgetIsFull() = runTest {
        val source = FakeSource()
        val l = loader(source, budget = 12) // "face-a" is six characters: two fit
        l.load("face-a")
        l.load("face-b")
        l.load("face-a") // used again, so face-b is the oldest now
        l.load("face-c") // over the budget: face-b goes
        source.calls.clear()
        l.load("face-a")
        l.load("face-c")
        assertEquals(emptyList(), source.calls)
        l.load("face-b")
        assertEquals(listOf("crop:face-b"), source.calls)
    }
}
