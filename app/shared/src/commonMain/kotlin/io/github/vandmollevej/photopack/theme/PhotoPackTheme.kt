package io.github.vandmollevej.photopack.theme

import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color

/** The only four colours of PhotoPack, measured in the Mailpack logo (see docs/DESIGN.md). Light theme only. */
object PhotoPackColors {
    val Cream = Color(0xFFF9F2E6)
    val RoyalBlue = Color(0xFF0255C9)
    val Brown = Color(0xFF62200C)
    val Edge = Color(0xFFE0D0C0)
}

private val scheme = lightColorScheme(
    primary = PhotoPackColors.RoyalBlue,
    onPrimary = PhotoPackColors.Cream,
    background = PhotoPackColors.Cream,
    onBackground = PhotoPackColors.Brown,
    surface = PhotoPackColors.Cream,
    onSurface = PhotoPackColors.Brown,
    outline = PhotoPackColors.Edge,
)

@Composable
fun PhotoPackTheme(content: @Composable () -> Unit) {
    MaterialTheme(colorScheme = scheme, content = content)
}
