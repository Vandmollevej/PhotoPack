package io.github.vandmollevej.photopack.ui

import kotlin.test.Test
import kotlin.test.assertEquals

class SymbolsTest {
    // A symbol is built from its path when it is first used, and a path that cannot be read would stop the app at that
    // moment. So every symbol in the app is listed here and built.
    private val all = listOf(
        Symbols.Menu,
        Symbols.PhotoCamera,
        Symbols.PhotoLibrary,
        Symbols.PhotoAlbum,
        Symbols.Group,
        Symbols.Share,
        Symbols.FolderShared,
        Symbols.LocationOn,
        Symbols.Person,
        Symbols.Face,
        Symbols.Logout,
        Symbols.ArrowBack,
    )

    @Test
    fun everySymbolIsBuiltFromItsPathAt24Dp() {
        all.forEach { symbol ->
            assertEquals(24f, symbol.defaultWidth.value, symbol.name)
            assertEquals(24f, symbol.defaultHeight.value, symbol.name)
        }
    }

    @Test
    fun everySymbolHasItsOwnName() {
        assertEquals(all.size, all.map { it.name }.toSet().size)
    }
}
