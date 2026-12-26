package io.github.vandmollevej.photopack.ui

import androidx.compose.ui.graphics.vector.ImageVector

/**
 * The Material Symbols of People and Face training, besides those in [Symbols] (the person and the face of the menu). The
 * same rules as there: outlined, weight 400, not filled, 24 px, the path taken from Google's repository
 * (https://github.com/google/material-design-icons, Apache License 2.0).
 */
internal object PeopleSymbols {
    /** The question mark in front of a face that nobody has named yet (requirement R47). */
    val QuestionMark: ImageVector by lazy {
        materialSymbol(
            "question_mark",
            "M424-320q0-81 14.5-116.5T500-514q41-36 62.5-62.5T584-637q0-41-27.5-68T480-732q-51 0-77.5 31T365-638l-103-44q21-64 77-111t141-47q105 0 161.5 58.5T698-641q0 50-21.5 85.5T609-475q-49 47-59.5 71.5T539-320H424Zm56 240q-33 0-56.5-23.5T400-160q0-33 23.5-56.5T480-240q33 0 56.5 23.5T560-160q0 33-23.5 56.5T480-80Z",
        )
    }

    /** "No, it is not this person". */
    val Close: ImageVector by lazy {
        materialSymbol("close", "m256-200-56-56 224-224-224-224 56-56 224 224 224-224 56 56-224 224 224 224-56 56-224-224-224 224Z")
    }
}
