package io.github.vandmollevej.photopack.ui

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.PathParser
import androidx.compose.ui.unit.dp

/**
 * The icons of the app: Material Symbols (outlined, weight 400, not filled, 24 px), as the owner chose for every icon
 * (requirement R38). Each is drawn from the path of the symbol, embedded here, so nothing is fetched at run time and the
 * same picture appears on Android and iPhone. The names are Google's own.
 *
 * Material Symbols are made by Google and licensed under the Apache License 2.0
 * (https://github.com/google/material-design-icons, see docs/DESIGN.md). To add one, take the `path` of the file
 * `symbols/web/<name>/materialsymbolsoutlined/<name>_24px.svg` from that repository and pass it to [materialSymbol].
 */
internal object Symbols {
    val ArrowBack: ImageVector by lazy {
        materialSymbol("arrow_back", "m313-440 224 224-57 56-320-320 320-320 57 56-224 224h487v80H313Z")
    }
}

/**
 * One Material Symbol from the `d` of the `path` in its SVG file. The SVG files draw in a box that runs from -960 to 0 up
 * the page, so the group moves the path 960 down into the 0 to 960 box of the vector.
 */
internal fun materialSymbol(name: String, path: String): ImageVector = ImageVector.Builder(
    name = name,
    defaultWidth = 24.dp,
    defaultHeight = 24.dp,
    viewportWidth = 960f,
    viewportHeight = 960f,
)
    .addGroup(translationY = 960f)
    .addPath(PathParser().parsePathString(path).toNodes(), fill = SolidColor(Color.Black))
    .build()
