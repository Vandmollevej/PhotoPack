package io.github.vandmollevej.photopack.domain

import kotlin.test.Test
import kotlin.test.assertEquals

class MenuActionsTest {
    private val opened = mutableListOf<Route>()
    private var loggedOut = 0
    private val actions = MenuActions(onOpen = { opened += it }, onLogOut = { loggedOut++ })

    @Test
    fun theMenuHasTheSixItemsInTheOrderOfRequirementR65() {
        assertEquals(
            listOf(
                MenuItem.Sharing,
                MenuItem.SharedItems,
                MenuItem.Geotags,
                MenuItem.People,
                MenuItem.FaceTraining,
                MenuItem.LogOut,
            ),
            MenuItem.entries.toList(),
        )
    }

    @Test
    fun everyScreenIsOpenedByExactlyOneItem() {
        val routes = MenuItem.entries.mapNotNull { it.route }
        assertEquals(routes.size, routes.toSet().size)
        assertEquals(Route.entries.toSet(), routes.toSet())
    }

    @Test
    fun choosingAnItemOpensItsOwnScreenAndNothingElse() {
        MenuItem.entries.filter { it != MenuItem.LogOut }.forEach { item ->
            opened.clear()
            actions.choose(item)
            assertEquals(listOf(item.route), opened.toList(), item.name)
        }
        assertEquals(0, loggedOut)
    }

    @Test
    fun logOutLogsOutAndOpensNoScreen() {
        actions.choose(MenuItem.LogOut)
        assertEquals(1, loggedOut)
        assertEquals(0, opened.size)
    }
}
