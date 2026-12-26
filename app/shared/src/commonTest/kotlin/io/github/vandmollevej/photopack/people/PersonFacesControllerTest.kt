package io.github.vandmollevej.photopack.people

import io.github.vandmollevej.photopack.net.FacePage
import io.github.vandmollevej.photopack.net.FaceRef
import io.github.vandmollevej.photopack.net.NameResult
import io.github.vandmollevej.photopack.net.PeopleResult
import io.github.vandmollevej.photopack.net.Problem
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

@OptIn(ExperimentalCoroutinesApi::class)
class PersonFacesControllerTest {
    private fun face(id: String, confirmed: Boolean = false) = FaceRef(id, "photo-$id", confirmed)

    /** A made-up person with three faces, in two pages. A face that is taken out or ignored is gone from the next reading. */
    private fun source(faces: MutableList<FaceRef>) = FakeSource().also { s ->
        s.facesReply = { _, cursor ->
            if (cursor == null) {
                PeopleResult.Ok(FacePage(faces.take(2), if (faces.size > 2) "2" else null))
            } else {
                PeopleResult.Ok(FacePage(faces.drop(2), null))
            }
        }
    }

    @Test
    fun allPagesOfFacesAreRead() = runTest {
        val source = source(mutableListOf(face("f1", true), face("f2"), face("f3")))
        val controller = PersonFacesController(source, "a1", this)
        assertTrue(controller.state.value.loading)
        controller.start()
        runCurrent()
        assertFalse(controller.state.value.loading)
        assertEquals(listOf("f1", "f2", "f3"), controller.state.value.faces.map { it.id })
        assertTrue(controller.state.value.faces[0].confirmed)
        assertEquals(listOf("faces:a1:", "faces:a1:2"), source.calls)
    }

    @Test
    fun aWrongFaceIsTakenOutAndTheListIsReadAgain() = runTest {
        val faces = mutableListOf(face("f1"), face("f2"), face("f3"))
        val source = source(faces)
        source.answerReply = {
            faces.removeAll { it.id == "f2" }
            PeopleResult.Ok(Unit)
        }
        val controller = PersonFacesController(source, "a1", this)
        controller.start()
        runCurrent()
        controller.takeOut("f2")
        runCurrent()
        assertTrue("unassign:f2" in source.calls)
        assertEquals(listOf("f1", "f3"), controller.state.value.faces.map { it.id })
        assertFalse(controller.state.value.busy)
    }

    @Test
    fun aFaceThatIsNotAFaceIsIgnored() = runTest {
        val faces = mutableListOf(face("f1"), face("f2"))
        val source = source(faces)
        source.answerReply = {
            faces.removeAll { it.id == "f1" }
            PeopleResult.Ok(Unit)
        }
        val controller = PersonFacesController(source, "a1", this)
        controller.start()
        runCurrent()
        controller.notAFace("f1")
        runCurrent()
        assertTrue("ignore:f1" in source.calls)
        assertEquals(listOf("f2"), controller.state.value.faces.map { it.id })
    }

    @Test
    fun aNewNameIsSentAndTheAnswerSaysWhoThePersonIsNow() = runTest {
        val source = source(mutableListOf(face("f1")))
        source.nameReply = { _, _ -> PeopleResult.Ok(NameResult("p-other", "p-other")) }
        val controller = PersonFacesController(source, "a1", this)
        controller.start()
        runCurrent()
        assertNull(controller.state.value.renamed)
        controller.rename("  Anna  ")
        runCurrent()
        assertTrue("name:a1:Anna" in source.calls)
        assertEquals(NameResult("p-other", "p-other"), controller.state.value.renamed)
        assertFalse(controller.state.value.busy)
    }

    @Test
    fun aBlankNameIsNotSentAndAWrongNameIsSaid() = runTest {
        val source = source(mutableListOf(face("f1")))
        val controller = PersonFacesController(source, "a1", this)
        controller.start()
        runCurrent()
        controller.rename("   ")
        runCurrent()
        assertTrue(source.calls.none { it.startsWith("name:") })

        source.nameReply = { _, _ -> PeopleResult.Failed(Problem.Unexpected, "the name is not valid") }
        controller.rename("x")
        runCurrent()
        assertEquals("the name is not valid", controller.state.value.message)
        assertNull(controller.state.value.renamed)
        assertFalse(controller.state.value.busy)
    }

    @Test
    fun aFailureIsSaidAndTryingAgainReadsTheFacesAgain() = runTest {
        var down = true
        val source = FakeSource()
        source.facesReply = { _, _ ->
            if (down) PeopleResult.Failed(Problem.Unreachable) else PeopleResult.Ok(FacePage(listOf(face("f1")), null))
        }
        val controller = PersonFacesController(source, "a1", this)
        controller.start()
        runCurrent()
        assertEquals(Problem.Unreachable, controller.state.value.problem)
        down = false
        controller.retry()
        runCurrent()
        assertNull(controller.state.value.problem)
        assertEquals(listOf("f1"), controller.state.value.faces.map { it.id })
    }
}
