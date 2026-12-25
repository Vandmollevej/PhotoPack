package io.github.vandmollevej.photopack.domain

/**
 * How the photo overview shows the photos. An icon at the top steps through them (requirement R71):
 * squares, actual size (the original format), adapted (landscape photos turned upright so they can be shown
 * alike), and detail.
 */
enum class ViewMode {
    Squares,
    ActualSize,
    Adapted,
    Detail;

    /** The next view, starting over after the last one. */
    fun next(): ViewMode = entries[(ordinal + 1) % entries.size]
}
