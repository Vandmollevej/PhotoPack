package io.github.vandmollevej.photopack.theme

import androidx.compose.ui.graphics.toArgb
import kotlin.test.Test
import kotlin.test.assertEquals

class PhotoPackColorsTest {
    @Test
    fun paletteIsTheFourMailpackColours() {
        assertEquals(0xFFF9F2E6.toInt(), PhotoPackColors.Cream.toArgb())
        assertEquals(0xFF0255C9.toInt(), PhotoPackColors.RoyalBlue.toArgb())
        assertEquals(0xFF62200C.toInt(), PhotoPackColors.Brown.toArgb())
        assertEquals(0xFFE0D0C0.toInt(), PhotoPackColors.Edge.toArgb())
    }
}
