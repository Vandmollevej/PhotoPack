package io.github.vandmollevej.photopack.domain

/** The photos the user has marked. Holding a finger on a photo starts a selection (requirement R43). */
data class Selection(val ids: Set<String> = emptySet()) {
    val isSelecting: Boolean get() = ids.isNotEmpty()

    fun toggle(id: String): Selection = copy(ids = if (id in ids) ids - id else ids + id)

    /**
     * Marks every photo from [fromIndex] to [toIndex] (both included, in either order) of the ordered list.
     * It is what dragging a finger across thumbnails does, also across dates and folders (requirement R34).
     */
    fun selectRange(ordered: List<String>, fromIndex: Int, toIndex: Int): Selection {
        if (ordered.isEmpty()) return this
        val low = minOf(fromIndex, toIndex).coerceIn(0, ordered.lastIndex)
        val high = maxOf(fromIndex, toIndex).coerceIn(0, ordered.lastIndex)
        return copy(ids = ids + ordered.subList(low, high + 1))
    }

    fun clear(): Selection = Selection()
}
