package io.github.vandmollevej.photopack.people

import io.github.vandmollevej.photopack.net.FaceModels
import io.github.vandmollevej.photopack.net.NameResult
import io.github.vandmollevej.photopack.net.PeopleResult
import io.github.vandmollevej.photopack.net.Problem
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

@OptIn(ExperimentalCoroutinesApi::class)
class TrainingControllerTest {
    private fun fakeWith(vararg items: io.github.vandmollevej.photopack.net.TrainingItem) = FakeSource().also { it.queue = items.toMutableList() }

    @Test
    fun theBiggestGroupIsAskedAboutFirstAndTheOthersWait() = runTest {
        val source = fakeWith(group("g1"), group("g2"), group("g3"))
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        val state = controller.state.value
        assertEquals(TrainingPhase.Asking, state.phase)
        assertEquals("g1", state.item?.personId)
        assertEquals(2, state.waiting)
        assertEquals(listOf("status", "training:5"), source.calls)
    }

    @Test
    fun namingAGroupSendsTheNameAndAsksAboutTheNext() = runTest {
        val source = fakeWith(group("g1"), group("g2"))
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        controller.name("  Anna  ")
        runCurrent()
        assertTrue("name:g1:Anna" in source.calls)
        assertEquals("g2", controller.state.value.item?.personId)
        assertFalse(controller.state.value.busy)
        assertEquals(0, controller.state.value.waiting)
    }

    @Test
    fun aBlankNameIsNotSent() = runTest {
        val source = fakeWith(group("g1"))
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        controller.name("   ")
        runCurrent()
        assertTrue(source.calls.none { it.startsWith("name:") })
        assertEquals("g1", controller.state.value.item?.personId)
    }

    @Test
    fun aDifferentNameThanTheSuggestedOnesSaysThatItIsNoneOfThem() = runTest {
        val source = fakeWith(group("g1", suggestions = listOf("p-bo" to "Bo", "p-cleo" to "Cleo")))
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        controller.name("Anna")
        runCurrent()
        assertEquals(
            listOf("name:g1:Anna", "reject:g1:p-bo", "reject:g1:p-cleo"),
            source.calls.filter { it.startsWith("name:") || it.startsWith("reject:") },
        )
    }

    @Test
    fun aNameThatJoinsASuggestedPersonDoesNotRejectThatPerson() = runTest {
        val source = fakeWith(group("g1", suggestions = listOf("p-bo" to "Bo", "p-cleo" to "Cleo")))
        // The name that was typed is the name of Bo, so the server joins the group with Bo.
        source.nameReply = { _, _ -> PeopleResult.Ok(NameResult("p-bo", "p-bo")) }
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        controller.name("bo")
        runCurrent()
        assertEquals(listOf("reject:g1:p-cleo"), source.calls.filter { it.startsWith("reject:") })
    }

    @Test
    fun acceptingASuggestionJoinsTheGroupWithThatPerson() = runTest {
        val source = fakeWith(group("g1", suggestions = listOf("p-bo" to "Bo")), group("g2"))
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        val suggestion = controller.state.value.item!!.suggestions.single()
        controller.accept(suggestion)
        runCurrent()
        assertTrue("merge:g1:p-bo" in source.calls)
        assertEquals("g2", controller.state.value.item?.personId)
    }

    @Test
    fun refusingASuggestionTakesItAwayAndRemembersTheNo() = runTest {
        val source = fakeWith(group("g1", suggestions = listOf("p-bo" to "Bo", "p-cleo" to "Cleo")))
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        controller.refuse(controller.state.value.item!!.suggestions.first())
        runCurrent()
        assertEquals(listOf("p-cleo"), controller.state.value.item?.suggestions?.map { it.personId })
        assertEquals("g1", controller.state.value.item?.personId)
        assertTrue("reject:g1:p-bo" in source.calls)
    }

    @Test
    fun skippingLeavesTheGroupAndAsksAboutTheNext() = runTest {
        val source = fakeWith(group("g1"), group("g2"))
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        controller.skip()
        runCurrent()
        assertTrue("skip:g1" in source.calls)
        assertEquals("g2", controller.state.value.item?.personId)
    }

    @Test
    fun sayingThatItIsNotAFaceIgnoresTheClearestFaceOfTheGroup() = runTest {
        val source = fakeWith(group("g1", faces = listOf("f-a", "f-b")), group("g2"))
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        controller.notAFace()
        runCurrent()
        assertTrue("ignore:f-a" in source.calls)
        assertEquals("g2", controller.state.value.item?.personId)
    }

    @Test
    fun aFaceThatIsNotTheSamePersonIsTakenOutAndTheGroupIsAskedAboutAgainWithoutIt() = runTest {
        val source = fakeWith(group("g1", faces = listOf("f-a", "f-b", "f-c")), group("g2"))
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        controller.takeOut("f-b")
        runCurrent()
        assertTrue("unassign:f-b" in source.calls)
        assertEquals("g1", controller.state.value.item?.personId)
        assertEquals(listOf("f-a", "f-c"), controller.state.value.item?.faceIds)
        assertEquals(2, controller.state.value.item?.faces)
        assertFalse(controller.state.value.busy)
    }

    @Test
    fun whenNothingIsLeftItSaysSo() = runTest {
        val source = fakeWith(group("g1"))
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        controller.skip()
        runCurrent()
        assertEquals(TrainingPhase.Finished, controller.state.value.phase)
        assertNull(controller.state.value.item)
    }

    @Test
    fun whatTheServerSaysIsWrongWithAnAnswerIsShown() = runTest {
        val source = fakeWith(group("g1"))
        source.nameReply = { _, _ -> PeopleResult.Failed(Problem.Unexpected, "the name is not valid") }
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        controller.name("Anna")
        runCurrent()
        assertEquals("the name is not valid", controller.state.value.message)
        assertEquals("g1", controller.state.value.item?.personId)
        assertFalse(controller.state.value.busy)
        // The next answer starts without the old message.
        source.nameReply = { id, _ -> PeopleResult.Ok(NameResult(id, null)) }
        controller.name("Anna")
        runCurrent()
        assertNull(controller.state.value.message)
    }

    @Test
    fun aServerThatCannotBeReachedKeepsTheGroupAndSaysWhy() = runTest {
        val source = fakeWith(group("g1"), group("g2"))
        source.answerReply = { PeopleResult.Failed(Problem.Unreachable) }
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        val before = source.calls.count { it.startsWith("training:") }
        controller.skip()
        runCurrent()
        assertEquals("g1", controller.state.value.item?.personId)
        assertEquals(Problem.Unreachable, controller.state.value.problem)
        assertFalse(controller.state.value.busy)
        assertEquals(before, source.calls.count { it.startsWith("training:") })
    }

    @Test
    fun aSecondTapWhileAnAnswerIsOnItsWayIsIgnored() = runTest {
        val source = fakeWith(group("g1", suggestions = listOf("p-bo" to "Bo")), group("g2"))
        source.gate = CompletableDeferred()
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        val suggestion = controller.state.value.item!!.suggestions.single()
        controller.accept(suggestion)
        runCurrent()
        assertTrue(controller.state.value.busy)
        controller.accept(suggestion)
        controller.skip()
        runCurrent()
        source.gate?.complete(Unit)
        runCurrent()
        assertEquals(1, source.calls.count { it.startsWith("merge:") })
        assertEquals(0, source.calls.count { it.startsWith("skip:") })
        assertEquals("g2", controller.state.value.item?.personId)
    }

    @Test
    fun offAndNotSetUpAreSaidAndNothingIsAsked() = runTest {
        val off = FakeSource().also { it.statusReply = { PeopleResult.Ok(statusOf(enabled = false)) } }
        val c1 = TrainingController(off, this)
        c1.start()
        runCurrent()
        assertEquals(TrainingPhase.Off, c1.state.value.phase)
        assertTrue(off.calls.none { it.startsWith("training:") })

        val none = FakeSource().also { it.statusReply = { PeopleResult.NotSetUp } }
        val c2 = TrainingController(none, this)
        c2.start()
        runCurrent()
        assertEquals(TrainingPhase.NotSetUp, c2.state.value.phase)
    }

    @Test
    fun whileTheModelsAreDownloadedNothingIsAskedAndTheQuestionsComeWhenTheyAreHere() = runTest {
        val source = fakeWith(group("g1"), group("g2"))
        var round = 0
        source.statusReply = {
            round++
            PeopleResult.Ok(
                if (round < 3) {
                    statusOf(state = "preparing", canSetUp = true, models = modelsOf("downloading", doneMb = round * 15))
                } else {
                    statusOf(state = "idle", faces = 4)
                },
            )
        }
        val controller = TrainingController(source, this, pollMillis = 10_000, downloadPollMillis = 2_000)
        controller.start()
        runCurrent()
        // Nothing has been read, so nothing is asked about: the download is shown.
        assertEquals(TrainingPhase.Preparing, controller.state.value.phase)
        assertEquals(15_000_000, controller.state.value.status?.models?.doneBytes)
        assertTrue(source.calls.none { it.startsWith("training:") })
        advanceTimeBy(2_001)
        runCurrent()
        assertEquals(30_000_000, controller.state.value.status?.models?.doneBytes)
        advanceTimeBy(2_001)
        runCurrent()
        assertEquals(TrainingPhase.Asking, controller.state.value.phase)
        assertEquals("g1", controller.state.value.item?.personId)
        controller.stop()
    }

    @Test
    fun aFailedDownloadCanBeTriedAgainByAnAdministrator() = runTest {
        val source = fakeWith(group("g1"))
        var models = modelsOf("failed", error = "the download address cannot be reached")
        source.statusReply = { PeopleResult.Ok(statusOf(state = if (models.state == "ready") "idle" else "preparing", canSetUp = true, models = models)) }
        source.retryModelsReply = {
            models = FaceModels.Ready
            PeopleResult.Ok(Unit)
        }
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        assertEquals(TrainingPhase.Preparing, controller.state.value.phase)
        assertEquals("failed", controller.state.value.status?.models?.state)

        controller.retryModels()
        controller.retryModels() // not sent twice
        runCurrent()
        assertEquals(1, source.calls.count { it == "retryModels" })
        assertEquals(TrainingPhase.Asking, controller.state.value.phase)
        assertFalse(controller.state.value.retrying)
        controller.stop()
    }

    @Test
    fun aFailureWhenTryingTheDownloadAgainIsSaidAndTheModelsStayShown() = runTest {
        val source = fakeWith(group("g1"))
        source.statusReply = { PeopleResult.Ok(statusOf(state = "preparing", canSetUp = true, models = modelsOf("failed"))) }
        source.retryModelsReply = { PeopleResult.Failed(Problem.Unreachable) }
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        controller.retryModels()
        runCurrent()
        assertEquals(TrainingPhase.Preparing, controller.state.value.phase)
        assertEquals(Problem.Unreachable, controller.state.value.problem)
        assertFalse(controller.state.value.retrying)
        controller.stop()
    }

    @Test
    fun aFailureIsSaidAndTryingAgainAsksAgain() = runTest {
        val source = fakeWith(group("g1"))
        var down = true
        source.trainingReply = { if (down) PeopleResult.Failed(Problem.ServerFailed) else PeopleResult.Ok(source.queue.toList()) }
        val controller = TrainingController(source, this)
        controller.start()
        runCurrent()
        assertEquals(TrainingPhase.Failed, controller.state.value.phase)
        assertEquals(Problem.ServerFailed, controller.state.value.problem)
        down = false
        controller.retry()
        runCurrent()
        assertEquals(TrainingPhase.Asking, controller.state.value.phase)
        assertEquals("g1", controller.state.value.item?.personId)
        assertNull(controller.state.value.problem)
    }
}
