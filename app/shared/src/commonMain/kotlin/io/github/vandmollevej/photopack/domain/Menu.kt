package io.github.vandmollevej.photopack.domain

/**
 * The screens that the burger menu opens, one file each in `ui/` (requirement R65). The tabs (Photos, Albums, Delte) are
 * not routes: they are always there. A route is shown over the whole app, with a way back.
 */
enum class Route {
    Sharing,
    SharedItems,
    Geotags,
    People,
    FaceTraining,
}

/**
 * The six items of the burger menu, in the order the menu shows them (requirement R65): sharing and the overview of what
 * is shared, geotags, people and face training, and Log out. [route] is the screen that an item opens; Log out opens none.
 */
enum class MenuItem(val route: Route?) {
    Sharing(Route.Sharing),
    SharedItems(Route.SharedItems),
    Geotags(Route.Geotags),
    People(Route.People),
    FaceTraining(Route.FaceTraining),
    LogOut(null),
}

/** What choosing an item of the burger menu does: open the screen of the item through [onOpen], or log out through [onLogOut]. */
class MenuActions(private val onOpen: (Route) -> Unit, private val onLogOut: () -> Unit) {
    fun choose(item: MenuItem) {
        val route = item.route
        if (route == null) onLogOut() else onOpen(route)
    }
}

/**
 * Whether the box of the burger menu is open (requirement R65). The burger button opens it, a touch anywhere outside the
 * box closes it, and choosing an item closes it and does what the item does.
 */
data class MenuState(val isOpen: Boolean = false) {
    /** The burger button: opens a closed box and closes an open one. */
    fun toggled(): MenuState = copy(isOpen = !isOpen)

    /** A touch outside the box. A box that is already closed stays closed. */
    fun dismissed(): MenuState = copy(isOpen = false)

    /** An item was chosen in the box: [actions] does what the item does, and the box closes. */
    fun choose(item: MenuItem, actions: MenuActions): MenuState {
        actions.choose(item)
        return dismissed()
    }
}
