package io.github.vandmollevej.photopack.people

import io.github.vandmollevej.photopack.domain.MediaKind
import io.github.vandmollevej.photopack.domain.Photo
import io.github.vandmollevej.photopack.net.PeoplePage
import io.github.vandmollevej.photopack.net.PeopleResult
import io.github.vandmollevej.photopack.net.PhotoPage
import io.github.vandmollevej.photopack.net.Problem
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

@OptIn(ExperimentalCoroutinesApi::class)
class PeopleControllerTest {
    private fun photo(id: String) = Photo(id = id, takenAtEpochMillis = 1_000L, kind = MediaKind.Photo, width = 4, height = 3, isScreenshot = false)

    @Test
    fun theStatusAndAllPagesOfPeopleAreRead() = runTest {
        val source = FakeSource()
        source.statusReply = { PeopleResult.Ok(statusOf(faces = 9)) }
        source.peopleReply = { cursor ->
            if (cursor == null) {
                PeopleResult.Ok(PeoplePage(listOf(person("a", "Anna"), person("b", null)), "c1"))
            } else {
                PeopleResult.Ok(PeoplePage(listOf(person("c", "Cleo")), null))
            }
        }
        val controller = PeopleController(source, this)
        assertEquals(PeoplePhase.Loading, controller.state.value.phase)
        controller.start()
        runCurrent()
        val state = controller.state.value
        assertEquals(PeoplePhase.Ready, state.phase)
        assertEquals(listOf("a", "b", "c"), state.people.map { it.id })
        assertEquals(9, state.status?.faces)
        // The server is not asked again while nothing is being read.
        assertEquals(listOf("status", "people:", "people:c1"), source.calls)
        controller.stop()
    }

    @Test
    fun whenFaceRecognitionIsOffAnAdministratorCanSwitchItOn() = runTest {
        val source = FakeSource()
        var on = false
        source.statusReply = { PeopleResult.Ok(statusOf(enabled = on, canSetUp = true)) }
        source.switchOnReply = {
            on = true
            PeopleResult.Ok(Unit)
        }
        source.peopleReply = { PeopleResult.Ok(PeoplePage(listOf(person("a", "Anna")), null)) }
        val controller = PeopleController(source, this)
        controller.start()
        runCurrent()
        assertEquals(PeoplePhase.Off, controller.state.value.phase)
        assertTrue(controller.state.value.status?.canSetUp == true)
        assertTrue(controller.state.value.people.isEmpty())

        controller.switchOn()
        runCurrent()
        assertTrue("switchOn" in source.calls)
        assertEquals(PeoplePhase.Ready, controller.state.value.phase)
        assertFalse(controller.state.value.switchingOn)
        assertEquals(listOf("a"), controller.state.value.people.map { it.id })
        controller.stop()
    }

    @Test
    fun aServerWithoutFaceModelsSaysSo() = runTest {
        val source = FakeSource()
        source.statusReply = { PeopleResult.NotSetUp }
        val controller = PeopleController(source, this)
        controller.start()
        runCurrent()
        assertEquals(PeoplePhase.NotSetUp, controller.state.value.phase)
        controller.stop()
    }

    @Test
    fun aFailureIsSaidAndTryingAgainWorks() = runTest {
        val source = FakeSource()
        var down = true
        source.statusReply = { if (down) PeopleResult.Failed(Problem.Unreachable) else PeopleResult.Ok(statusOf()) }
        source.peopleReply = { PeopleResult.Ok(PeoplePage(listOf(person("a", "Anna")), null)) }
        val controller = PeopleController(source, this)
        controller.start()
        runCurrent()
        assertEquals(PeoplePhase.Failed, controller.state.value.phase)
        assertEquals(Problem.Unreachable, controller.state.value.problem)
        assertTrue(controller.state.value.people.isEmpty())

        down = false
        controller.retry()
        runCurrent()
        assertEquals(PeoplePhase.Ready, controller.state.value.phase)
        assertEquals(null, controller.state.value.problem)
        controller.stop()
    }

    @Test
    fun peopleThatCameBeforeAFailureStayOnTheScreen() = runTest {
        val source = FakeSource()
        source.peopleReply = { cursor ->
            if (cursor == null) PeopleResult.Ok(PeoplePage(listOf(person("a", "Anna")), "c1")) else PeopleResult.Failed(Problem.ServerFailed)
        }
        val controller = PeopleController(source, this)
        controller.start()
        runCurrent()
        // The first page was not kept by the failure of the second: the list is read as a whole, so nothing half-done is shown as whole.
        assertEquals(PeoplePhase.Failed, controller.state.value.phase)
        assertEquals(Problem.ServerFailed, controller.state.value.problem)
        controller.stop()
    }

    @Test
    fun whileThePhotosAreBeingReadThePeopleAreAskedForAgain() = runTest {
        val source = FakeSource()
        var round = 0
        source.statusReply = {
            round++
            PeopleResult.Ok(statusOf(state = if (round < 3) "working" else "idle", total = 100, done = round * 40, faces = round))
        }
        source.peopleReply = { PeopleResult.Ok(PeoplePage((1..round).map { person("p$it", "Person $it") }, null)) }
        val controller = PeopleController(source, this, pollMillis = 10_000)
        controller.start()
        runCurrent()
        assertEquals(1, controller.state.value.people.size)
        advanceTimeBy(10_001)
        runCurrent()
        assertEquals(2, controller.state.value.people.size)
        advanceTimeBy(10_001)
        runCurrent()
        assertEquals(3, controller.state.value.people.size)
        // The photos are done now: it stops asking.
        val asked = source.calls.size
        advanceTimeBy(60_000)
        runCurrent()
        assertEquals(asked, source.calls.size)
        controller.stop()
    }

    @Test
    fun whileTheModelsAreDownloadedTheProgressIsAskedForOftenAndStopsWhenTheyAreHere() = runTest {
        val source = FakeSource()
        var round = 0
        source.statusReply = {
            round++
            PeopleResult.Ok(
                if (round < 4) {
                    statusOf(state = "preparing", canSetUp = true, models = modelsOf("downloading", doneMb = round * 10))
                } else {
                    statusOf(state = "working", total = 100, done = 1, faces = 1)
                },
            )
        }
        val controller = PeopleController(source, this, pollMillis = 10_000, downloadPollMillis = 2_000)
        controller.start()
        runCurrent()
        assertEquals(PeoplePhase.Ready, controller.state.value.phase)
        assertEquals(10_000_000, controller.state.value.status?.models?.doneBytes)
        advanceTimeBy(2_001)
        runCurrent()
        assertEquals(20_000_000, controller.state.value.status?.models?.doneBytes)
        advanceTimeBy(2_001)
        runCurrent()
        assertEquals(30_000_000, controller.state.value.status?.models?.doneBytes)
        // The models are here: the photos are being read, and the server is asked at the slower pace.
        advanceTimeBy(2_001)
        runCurrent()
        assertEquals("working", controller.state.value.status?.state)
        val asked = source.calls.count { it == "status" }
        advanceTimeBy(5_000)
        runCurrent()
        assertEquals(asked, source.calls.count { it == "status" })
        advanceTimeBy(5_001)
        runCurrent()
        assertEquals(asked + 1, source.calls.count { it == "status" })
        controller.stop()
    }

    @Test
    fun aFailedDownloadIsAskedForNowAndThenAndAnAdministratorCanTryAgain() = runTest {
        val source = FakeSource()
        var models = modelsOf("failed", error = "the download address cannot be reached")
        source.statusReply = {
            PeopleResult.Ok(statusOf(state = if (models.state == "ready") "idle" else "preparing", canSetUp = true, models = models))
        }
        source.retryModelsReply = {
            models = modelsOf("downloading", doneMb = 1)
            PeopleResult.Ok(Unit)
        }
        val controller = PeopleController(source, this, pollMillis = 10_000, downloadPollMillis = 2_000)
        controller.start()
        runCurrent()
        assertEquals("failed", controller.state.value.status?.models?.state)
        assertEquals("the download address cannot be reached", controller.state.value.status?.models?.error)
        // A failure is not asked about every two seconds.
        val asked = source.calls.count { it == "status" }
        advanceTimeBy(2_001)
        runCurrent()
        assertEquals(asked, source.calls.count { it == "status" })

        controller.retryModels()
        runCurrent()
        assertTrue("retryModels" in source.calls)
        assertFalse(controller.state.value.switchingOn)
        assertEquals("downloading", controller.state.value.status?.models?.state)
        controller.stop()
    }

    @Test
    fun tryingTheDownloadAgainIsNotSentTwiceAtOnce() = runTest {
        val source = FakeSource()
        source.statusReply = { PeopleResult.Ok(statusOf(state = "preparing", canSetUp = true, models = modelsOf("failed"))) }
        val controller = PeopleController(source, this)
        controller.start()
        runCurrent()
        controller.retryModels()
        controller.retryModels()
        runCurrent()
        assertEquals(1, source.calls.count { it == "retryModels" })
        controller.stop()
    }

    @Test
    fun aFailureWhenTryingTheDownloadAgainIsSaid() = runTest {
        val source = FakeSource()
        source.statusReply = { PeopleResult.Ok(statusOf(state = "preparing", canSetUp = true, models = modelsOf("failed"))) }
        source.retryModelsReply = { PeopleResult.Failed(Problem.Unreachable) }
        val controller = PeopleController(source, this)
        controller.start()
        runCurrent()
        controller.retryModels()
        runCurrent()
        assertEquals(PeoplePhase.Failed, controller.state.value.phase)
        assertEquals(Problem.Unreachable, controller.state.value.problem)
        controller.stop()
    }

    @Test
    fun aServerThatKeepsHandingOutTheSameCursorEndsInAFailure() = runTest {
        val source = FakeSource()
        source.peopleReply = { PeopleResult.Ok(PeoplePage(listOf(person("a", "Anna")), "same")) }
        val controller = PeopleController(source, this)
        controller.start()
        runCurrent()
        assertEquals(PeoplePhase.Failed, controller.state.value.phase)
        controller.stop()
    }

    @Test
    fun thePhotosOfAPersonComeInPagesAndAFailureKeepsWhatCame() = runTest {
        val source = FakeSource()
        source.photosReply = { _, cursor ->
            when (cursor) {
                null -> PeopleResult.Ok(PhotoPage(listOf(photo("p1"), photo("p2")), "c1"))
                "c1" -> PeopleResult.Ok(PhotoPage(listOf(photo("p3")), "c2"))
                else -> PeopleResult.Failed(Problem.Unreachable)
            }
        }
        val controller = PersonPhotosController(source, "a", this)
        assertTrue(controller.state.value.loading)
        controller.start()
        runCurrent()
        val state = controller.state.value
        assertFalse(state.loading)
        assertEquals(Problem.Unreachable, state.problem)
        assertEquals(listOf("p1", "p2", "p3"), state.photos.map { it.id })
        assertEquals(listOf("photos:a:", "photos:a:c1", "photos:a:c2"), source.calls)

        // Tried again, it reads from the start and shows the new first page.
        source.photosReply = { _, _ -> PeopleResult.Ok(PhotoPage(listOf(photo("n1")), null)) }
        controller.retry()
        runCurrent()
        assertEquals(listOf("n1"), controller.state.value.photos.map { it.id })
        assertEquals(null, controller.state.value.problem)
        assertFalse(controller.state.value.loading)
    }
}
