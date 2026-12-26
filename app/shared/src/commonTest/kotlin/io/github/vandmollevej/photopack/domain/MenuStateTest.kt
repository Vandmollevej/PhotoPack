package io.github.vandmollevej.photopack.domain

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

class MenuStateTest {
    private val opened = mutableListOf<Route>()
    private var loggedOut = 0
    private val actions = MenuActions(onOpen = { opened += it }, onLogOut = { loggedOut++ })

    @Test
    fun theBoxStartsClosed() {
        assertFalse(MenuState().isOpen)
    }

    @Test
    fun theBurgerButtonOpensTheBoxAndClosesItAgain() {
        val open = MenuState().toggled()
        assertTrue(open.isOpen)
        assertFalse(open.toggled().isOpen)
    }

    @Test
    fun aTouchOutsideTheBoxClosesItAndDoesNothingElse() {
        val closed = MenuState().toggled().dismissed()
        assertFalse(closed.isOpen)
        assertEquals(0, opened.size)
        assertEquals(0, loggedOut)
    }

    @Test
    fun aTouchOutsideAClosedBoxLeavesItClosed() {
        assertFalse(MenuState().dismissed().isOpen)
    }

    @Test
    fun choosingAnItemClosesTheBoxAndOpensItsOwnScreen() {
        MenuItem.entries.filter { it != MenuItem.LogOut }.forEach { item ->
            opened.clear()
            val after = MenuState().toggled().choose(item, actions)
            assertFalse(after.isOpen, item.name)
            assertEquals(listOf(item.route), opened.toList(), item.name)
        }
        assertEquals(0, loggedOut)
    }

    @Test
    fun choosingLogOutClosesTheBoxAndLogsOutOnly() {
        val after = MenuState().toggled().choose(MenuItem.LogOut, actions)
        assertFalse(after.isOpen)
        assertEquals(1, loggedOut)
        assertEquals(0, opened.size)
    }
}
